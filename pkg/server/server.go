package server

import (
	"gitlab.feishuwg.com/feishu/feishudrop/pkg/rotate"
	"gitlab.feishuwg.com/feishu/feishudrop/pkg/types"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"crypto/md5"
	"encoding/hex"

	"net"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"
)

const (
	ChunkSize = 1024 * 1024 // 1MB chunks
)

var UploadDir = "./uploads"

var (
	transferManager *types.TransferManager
	mergeMutex      sync.Mutex // 防止重复合并的锁
)

type Server struct {
	Host      string
	Port      int
	TaskStore string
	UploadDir string
}

func NewServer(host string, port int, taskStore string, uploadDir string) *Server {
	return &Server{
		Host:      host,
		Port:      port,
		TaskStore: taskStore,
		UploadDir: uploadDir,
	}
}

// Start starts the file transfer server
func (s *Server) Start() error {
	if s.UploadDir != "" {
		UploadDir = s.UploadDir
	}

	// Create upload directory
	if err := os.MkdirAll(UploadDir, 0755); err != nil {
		return fmt.Errorf("failed to create upload directory: %w", err)
	}

	// 初始化 TransferManager，使用新的轮转功能
	transferManager = rotate.NewTransferManagerWithDefaultRotate(s.TaskStore)
	defer transferManager.Close()

	// 从文件中加载已有的任务记录
	if err := transferManager.LoadTasks(); err != nil {
		logrus.Warnf("Failed to load existing tasks: %v", err)
	} else {
		tasks := transferManager.GetAllTasks()
		logrus.Infof("Loaded %d existing tasks from %s", len(tasks), s.TaskStore)
	}

	// Setup Gin router
	router := gin.Default()

	// Enable CORS
	router.Use(cors.Default())

	// API routes
	api := router.Group("/api")
	{
		api.POST("/tasks", createTask)
		api.GET("/tasks", getTasks)
		api.GET("/tasks/:id", getTask)
		api.DELETE("/tasks/:id", deleteTask)
		api.POST("/tasks/:id/cancel", cancelTask)
		api.GET("/tasks/:id/chunks", getChunks)
		api.POST("/tasks/:id/chunks/:chunkIndex", uploadChunk)
		api.GET("/tasks/:id/download", downloadFile)
	}

	router.Static("/assets", "./web/assets")

	router.StaticFile("/", "./web/index.html")
	router.StaticFile("/vite.svg", "./web/vite.svg")

	// Any request that doesn't match an API route will be handled by the static file server.
	// This is the correct way to serve a Single Page Application (SPA) with Gin.

	addr := fmt.Sprintf("%s:%d", s.Host, s.Port)
	logrus.Infof("Starting server on %s", addr)
	return router.Run(addr)
}

// createTask creates a new transfer task
func createTask(c *gin.Context) {
	var task types.TransferTask
	if err := c.ShouldBindJSON(&task); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	// If client does not provide an ID, generate one on the server.
	if task.ID == "" {
		hash := md5.Sum([]byte(fmt.Sprintf("%s_%d_%d", task.FileName, task.FileSize, time.Now().Unix())))
		task.ID = hex.EncodeToString(hash[:])
	}

	// Set initial values
	task.StartTime = time.Now()
	task.Status = types.StatusPending
	task.Progress = 0
	task.Speed = 0

	// 记录客户端IP地址
	task.ClientIP = getClientIP(c)
	// 记录服务器IP地址
	task.ServerIP = getServerIP()
	logrus.Infof("Task %s created by client IP: %s, server IP: %s", task.ID, task.ClientIP, task.ServerIP)

	// Initialize chunks on the server side
	numChunks := int((task.FileSize + ChunkSize - 1) / ChunkSize)
	// 处理空文件的情况
	if numChunks == 0 && task.FileSize == 0 {
		numChunks = 1 // 空文件至少需要一个分块
	}
	task.Chunks = make([]types.Chunk, numChunks)
	for i := 0; i < numChunks; i++ {
		offset := int64(i) * ChunkSize
		chunkSize := ChunkSize
		if offset+int64(chunkSize) > task.FileSize {
			chunkSize = int(task.FileSize - offset)
		}
		// 修复：即使chunkSize为0，也要创建分块记录，确保索引连续性
		task.Chunks[i] = types.Chunk{
			Index:    i,
			Offset:   offset,
			Size:     int64(chunkSize),
			Uploaded: false,
		}
	}

	// Add task to manager
	transferManager.AddTask(&task)

	c.JSON(http.StatusOK, gin.H{
		"message": "Task created successfully",
		"task_id": task.ID,
	})
}

// getServerIP 获取本机IP地址
func getServerIP() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, addr := range addrs {
		if ipnet, ok := addr.(*net.IPNet); ok && !ipnet.IP.IsLoopback() && ipnet.IP.To4() != nil {
			return ipnet.IP.String()
		}
	}
	return ""
}

// getTasks returns all transfer tasks
func getTasks(c *gin.Context) {
	tasks := transferManager.GetAllTasks()
	c.JSON(http.StatusOK, gin.H{
		"tasks": tasks,
	})
}

// getTask returns a specific transfer task
func getTask(c *gin.Context) {
	id := c.Param("id")
	task, exists := transferManager.GetTask(id)
	if !exists {
		c.JSON(http.StatusNotFound, gin.H{"error": "Task not found"})
		return
	}
	c.JSON(http.StatusOK, task)
}

// deleteTask deletes a transfer task
func deleteTask(c *gin.Context) {
	id := c.Param("id")
	_, exists := transferManager.GetTask(id)
	if !exists {
		c.JSON(http.StatusNotFound, gin.H{"error": "Task not found"})
		return
	}

	// Delete the completed file if it exists
	// filePath := filepath.Join(UploadDir, task.FileName)
	// if _, err := os.Stat(filePath); err == nil {
	// 	if err := os.Remove(filePath); err != nil {
	// 		logrus.Errorf("Failed to delete file %s: %v", filePath, err)
	// 	}
	// }

	// Delete the chunk directory if it exists
	chunkDir := filepath.Join(UploadDir, id)
	if _, err := os.Stat(chunkDir); err == nil {
		if err := os.RemoveAll(chunkDir); err != nil {
			logrus.Errorf("Failed to delete chunk directory %s: %v", chunkDir, err)
		}
	}

	transferManager.RemoveTask(id)
	c.JSON(http.StatusOK, gin.H{"message": "Task deleted"})
}

// cancelTask cancels a transfer task
func cancelTask(c *gin.Context) {
	id := c.Param("id")
	transferManager.UpdateTaskStatus(id, types.StatusCancelled, UploadDir)
	// 删除分块目录（已由 UpdateTaskStatus 自动处理）
	c.JSON(http.StatusOK, gin.H{"message": "Task cancelled and chunks deleted"})
}

// getChunks returns the chunks for a transfer task
func getChunks(c *gin.Context) {
	id := c.Param("id")
	task, exists := transferManager.GetTask(id)
	if !exists {
		c.JSON(http.StatusNotFound, gin.H{"error": "Task not found"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"chunks": task.Chunks})
}

// uploadChunk handles chunk upload
func uploadChunk(c *gin.Context) {
	id := c.Param("id")
	chunkIndexStr := c.Param("chunkIndex")

	task, exists := transferManager.GetTask(id)
	if !exists {
		c.JSON(http.StatusNotFound, gin.H{"error": "Task not found"})
		return
	}

	chunkIndex, err := strconv.Atoi(chunkIndexStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid chunk index"})
		return
	}

	if chunkIndex >= len(task.Chunks) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Chunk index out of range"})
		return
	}

	// Get the uploaded file
	file, _, err := c.Request.FormFile("chunk")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "No chunk file provided"})
		return
	}
	defer file.Close()

	// Create temporary chunk file
	chunkDir := filepath.Join(UploadDir, id)
	if err := os.MkdirAll(chunkDir, 0755); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create chunk directory"})
		return
	}

	chunkPath := filepath.Join(chunkDir, fmt.Sprintf("chunk_%d", chunkIndex))
	chunkFile, err := os.Create(chunkPath)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create chunk file"})
		return
	}

	// Copy chunk data
	written, err := chunkFile.ReadFrom(file)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to write chunk"})
		return
	}

	// 确保空块文件被正确创建和保存
	if written == 0 {
		if err := chunkFile.Sync(); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to sync empty chunk"})
			return
		}
	}

	_ = chunkFile.Close()

	// Update task progress and check for completion atomically
	task.Mu.Lock()
	wasUploaded := task.Chunks[chunkIndex].Uploaded
	task.Chunks[chunkIndex].Uploaded = true
	task.Progress += written
	if !wasUploaded {
		logrus.Infof("Chunk %d uploaded for task %s", chunkIndex, id)
	}
	elapsed := time.Since(task.StartTime).Seconds()
	if elapsed > 0 {
		task.Speed = float64(task.Progress) / elapsed
	}
	allUploaded := true
	for _, chunk := range task.Chunks {
		if !chunk.Uploaded {
			allUploaded = false
			break
		}
	}
	task.Mu.Unlock()

	// 保存任务进度更新
	transferManager.UpdateTaskProgress(task.ID, task.Progress, task.Speed)

	if allUploaded {
		mergeMutex.Lock()
		defer mergeMutex.Unlock()
		task.Mu.RLock()
		allUploadedCheck := true
		for _, chunk := range task.Chunks {
			if !chunk.Uploaded {
				allUploadedCheck = false
				break
			}
		}
		task.Mu.RUnlock()
		if allUploadedCheck {
			if err := mergeChunks(task); err != nil {
				logrus.Errorf("Failed to merge chunks for task %s: %v", task.ID, err)
				transferManager.UpdateTaskStatus(task.ID, types.StatusFailed, UploadDir)
				c.JSON(http.StatusOK, gin.H{
					"error": err.Error(),
				})
			}
			logrus.Infof("File merged successfully for task %s", task.ID)
			transferManager.UpdateTaskStatus(task.ID, types.StatusCompleted, UploadDir)
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "Chunk uploaded successfully",
		"written": written,
	})
}

// getAvailableFileName returns a non-conflicting file name in uploadDir
func getAvailableFileName(uploadDir, baseName string) (string, error) {
	finalPath := filepath.Join(uploadDir, baseName)
	if _, err := os.Stat(finalPath); os.IsNotExist(err) {
		return baseName, nil
	}
	ext := filepath.Ext(baseName)
	name := strings.TrimSuffix(baseName, ext)
	for i := 1; ; i++ {
		candidate := fmt.Sprintf("%s(%d)%s", name, i, ext)
		candidatePath := filepath.Join(uploadDir, candidate)
		if _, err := os.Stat(candidatePath); os.IsNotExist(err) {
			return candidate, nil
		}
	}
}

// mergeChunks merges all chunks into the final file
func mergeChunks(task *types.TransferTask) error {
	actualName, err := getAvailableFileName(UploadDir, task.FileName)
	if err != nil {
		logrus.Errorf("Failed to get available filename: %v", err)
		return err
	}
	finalPath := filepath.Join(UploadDir, actualName)
	finalFile, err := os.Create(finalPath)
	if err != nil {
		logrus.Errorf("Failed to create final file: %v", err)
		return err
	}
	defer finalFile.Close()
	task.FileName = actualName
	chunkDir := filepath.Join(UploadDir, task.ID)
	if _, err := os.Stat(chunkDir); os.IsNotExist(err) {
		return fmt.Errorf("chunk directory does not exist: %s", chunkDir)
	}
	totalSize := int64(0)
	for i := range task.Chunks {
		chunkPath := filepath.Join(chunkDir, fmt.Sprintf("chunk_%d", i))
		if _, err := os.Stat(chunkPath); os.IsNotExist(err) {
			return fmt.Errorf("chunk file does not exist: %s", chunkPath)
		}
		chunkData, err := os.ReadFile(chunkPath)
		if err != nil {
			return err
		}
		totalSize += int64(len(chunkData))
		if _, err := finalFile.Write(chunkData); err != nil {
			return err
		}
	}
	if err := finalFile.Sync(); err != nil {
		return err
	}
	if task.FileHash != "" {
		if _, err := finalFile.Seek(0, 0); err != nil {
			return err
		}
		h := md5.New()
		if _, err := io.Copy(h, finalFile); err != nil {
			return err
		}
		finalHash := fmt.Sprintf("%x", h.Sum(nil))
		if finalHash != task.FileHash {
			logrus.Errorf("File hash mismatch after merge: want %s, got %s", task.FileHash, finalHash)
			os.Remove(finalPath)

			return fmt.Errorf("file hash mismatch after merge: want %s, got %s", task.FileHash, finalHash)
		}
	}
	return nil
}

func cleanupChunks(chunkPaths []string, chunkDir string) {
	// for _, chunkPath := range chunkPaths {
	// 	if _, err := os.Stat(chunkPath); err == nil {
	// 		_ = os.Remove(chunkPath)
	// 	}
	// }
	if _, err := os.Stat(chunkDir); err == nil {
		_ = os.Remove(chunkDir)
	}
}

// downloadFile serves the completed file for download
func downloadFile(c *gin.Context) {
	id := c.Param("id")
	task, exists := transferManager.GetTask(id)
	if !exists {
		c.JSON(http.StatusNotFound, gin.H{"error": "Task not found"})
		return
	}

	if task.Status != types.StatusCompleted {
		c.JSON(http.StatusBadRequest, gin.H{"error": "File not ready for download"})
		return
	}

	filePath := filepath.Join(UploadDir, task.FileName)
	c.File(filePath)
}

// getClientIP 获取客户端IP地址
func getClientIP(c *gin.Context) string {
	// 尝试从各种头部获取真实IP
	// 优先检查X-Real-IP（Nginx代理）
	if ip := c.GetHeader("X-Real-IP"); ip != "" {
		return ip
	}

	// 检查X-Forwarded-For（代理链）
	if ip := c.GetHeader("X-Forwarded-For"); ip != "" {
		// X-Forwarded-For可能包含多个IP，取第一个
		if commaIndex := strings.Index(ip, ","); commaIndex != -1 {
			return strings.TrimSpace(ip[:commaIndex])
		}
		return strings.TrimSpace(ip)
	}

	// 检查X-Forwarded（标准代理头部）
	if ip := c.GetHeader("X-Forwarded"); ip != "" {
		return ip
	}

	// 最后使用RemoteAddr
	return c.ClientIP()
}

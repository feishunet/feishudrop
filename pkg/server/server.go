package server

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"gitlab.feishuwg.com/feishu/feishudrop/pkg/rotate"
	"gitlab.feishuwg.com/feishu/feishudrop/pkg/types"

	"crypto/md5"
	"encoding/hex"

	"net"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"

	"github.com/sirupsen/logrus"
)

const (
	ChunkSize = 1024 * 1024 // 1MB chunks
)

var (
	mergeMutex sync.Mutex // 防止重复合并的锁
)

type Server struct {
	Host            string
	Port            int
	TaskStore       string
	UploadDir       string
	deleteManager   *DeleteManager // 新增：定时清理超时任务
	transferManager *types.TransferManager
	closed          bool
	mu              sync.RWMutex
	app             *fiber.App
}

func NewServer(host string, port int, taskStore string, uploadDir string) (s *Server, err error) {
	s = &Server{
		Host:      host,
		Port:      port,
		TaskStore: taskStore,
		UploadDir: uploadDir,
	}

	if s.UploadDir == "" {
		s.UploadDir = "./uploads"
	}

	// Create upload directory
	if err := os.MkdirAll(s.UploadDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create upload directory: %w", err)
	}

	// 初始化 TransferManager，使用新的轮转功能
	s.transferManager = rotate.NewTransferManagerWithDefaultRotate(s.TaskStore)

	// 从文件中加载已有的任务记录
	if err := s.transferManager.LoadTasks(); err != nil {
		logrus.Warnf("Failed to load existing tasks: %v", err)
	} else {
		tasks := s.transferManager.GetAllTasks()
		logrus.Infof("Loaded %d existing tasks from %s", len(tasks), s.TaskStore)
	}

	// 初始化 deleteManager，1小时超时，10分钟检查一次
	s.deleteManager = NewDeleteManager(s.transferManager, time.Hour, 10*time.Minute)

	return
}

// Start starts the file transfer server
func (s *Server) Start() error {
	// Setup Fiber app
	app := fiber.New()

	// Enable CORS
	app.Use(cors.New())

	{
		api := app.Group("/api")
		s.RegisterAPIRoutes(api)
	}

	// 静态资源
	app.Static("/assets", "./web/assets")
	app.Static("/vite.svg", "./web/vite.svg")
	app.Static("/", "./web/index.html")

	// 启动 deleteManager
	if s.deleteManager != nil {
		s.deleteManager.Start()
	}

	addr := fmt.Sprintf("%s:%d", s.Host, s.Port)
	logrus.Infof("Starting server on %s", addr)
	s.app = app
	return app.Listen(addr)
}

// RegisterAPIRoutes 抽离 API 路由注册
func (s *Server) RegisterAPIRoutes(api fiber.Router) {
	api.Post("/tasks", s.createTask)
	api.Get("/tasks", s.getTasks)
	api.Get("/tasks/:id", s.getTask)
	api.Delete("/tasks/:id", s.deleteTask)
	api.Post("/tasks/:id/cancel", s.cancelTask)
	api.Get("/tasks/:id/chunks", s.getChunks)
	api.Post("/tasks/:id/chunks/:chunkIndex", s.uploadChunk)
	api.Get("/tasks/:id/download", s.downloadFile)
}

// createTask creates a new transfer task
func (s *Server) createTask(c *fiber.Ctx) error {
	var task types.TransferTask
	if err := c.BodyParser(&task); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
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
	// 初始化活跃时间，防止新任务被误删
	task.LastActiveTime = time.Now()
	// 锁定任务的上传目录，防止运行时修改导致路径不一致
	task.UploadDir = s.UploadDir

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
	s.transferManager.AddTask(&task)

	return c.JSON(fiber.Map{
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
func (s *Server) getTasks(c *fiber.Ctx) error {
	tasks := s.transferManager.GetAllTasks()
	return c.JSON(fiber.Map{"tasks": tasks})
}

// getTask returns a specific transfer task
func (s *Server) getTask(c *fiber.Ctx) error {
	id := c.Params("id")
	task, exists := s.transferManager.GetTask(id)
	if !exists {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Task not found"})
	}
	// 刷新活跃时间
	task.Mu.Lock()
	task.LastActiveTime = time.Now()
	task.Mu.Unlock()
	return c.JSON(task)
}

// deleteTask deletes a transfer task
func (s *Server) deleteTask(c *fiber.Ctx) error {
	id := c.Params("id")
	task, exists := s.transferManager.GetTask(id)
	if !exists {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Task not found"})
	}

	// Delete the completed file if it exists
	// filePath := filepath.Join(task.UploadDir, task.FileName)
	// if _, err := os.Stat(filePath); err == nil {
	// 	if err := os.Remove(filePath); err != nil {
	// 		logrus.Errorf("Failed to delete file %s: %v", filePath, err)
	// 	}
	// }

	// Delete the chunk directory if it exists
	chunkDir := filepath.Join(task.UploadDir, id)
	if _, err := os.Stat(chunkDir); err == nil {
		if err := os.RemoveAll(chunkDir); err != nil {
			logrus.Errorf("Failed to delete chunk directory %s: %v", chunkDir, err)
		}
	}

	s.transferManager.RemoveTask(id)
	return c.JSON(fiber.Map{"message": "Task deleted"})
}

// cancelTask cancels a transfer task
func (s *Server) cancelTask(c *fiber.Ctx) error {
	id := c.Params("id")
	task, exists := s.transferManager.GetTask(id)
	if !exists {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Task not found"})
	}
	s.transferManager.UpdateTaskStatus(id, types.StatusCancelled, task.UploadDir)
	// 删除分块目录（已由 UpdateTaskStatus 自动处理）
	return c.JSON(fiber.Map{"message": "Task cancelled and chunks deleted"})
}

// getChunks returns the chunks for a transfer task
func (s *Server) getChunks(c *fiber.Ctx) error {
	id := c.Params("id")
	task, exists := s.transferManager.GetTask(id)
	if !exists {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Task not found"})
	}
	// 刷新活跃时间
	task.Mu.Lock()
	task.LastActiveTime = time.Now()
	task.Mu.Unlock()
	return c.JSON(fiber.Map{"chunks": task.Chunks})
}

// uploadChunk handles chunk upload
func (s *Server) uploadChunk(c *fiber.Ctx) error {
	id := c.Params("id")
	chunkIndexStr := c.Params("chunkIndex")
	task, exists := s.transferManager.GetTask(id)
	if !exists {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Task not found"})
	}
	chunkIndex, err := strconv.Atoi(chunkIndexStr)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid chunk index"})
	}
	if chunkIndex >= len(task.Chunks) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Chunk index out of range"})
	}
	fileHeader, err := c.FormFile("chunk")
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "No chunk file provided"})
	}
	file, err := fileHeader.Open()
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to open chunk file"})
	}
	defer file.Close()
	chunkDir := filepath.Join(task.UploadDir, id)
	if err := os.MkdirAll(chunkDir, 0755); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create chunk directory"})
	}
	chunkPath := filepath.Join(chunkDir, fmt.Sprintf("chunk_%d", chunkIndex))
	chunkFile, err := os.Create(chunkPath)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create chunk file"})
	}

	// Copy chunk data
	written, err := chunkFile.ReadFrom(file)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to write chunk"})
	}

	// 确保空块文件被正确创建和保存
	if written == 0 {
		if err := chunkFile.Sync(); err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to sync empty chunk"})
		}
	}

	_ = chunkFile.Close()

	// Update task progress and check for completion atomically
	task.Mu.Lock()
	wasUploaded := task.Chunks[chunkIndex].Uploaded
	task.Chunks[chunkIndex].Uploaded = true
	task.Progress += written
	// 刷新活跃时间
	task.LastActiveTime = time.Now()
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
	s.transferManager.UpdateTaskProgress(task.ID, task.Progress, task.Speed)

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
			if err := s.mergeChunks(task); err != nil {
				logrus.Errorf("Failed to merge chunks for task %s: %v", task.ID, err)
				s.transferManager.UpdateTaskStatus(task.ID, types.StatusFailed, task.UploadDir)
				return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to merge chunks"})
			}
			logrus.Infof("File merged successfully for task %s", task.ID)
			s.transferManager.UpdateTaskStatus(task.ID, types.StatusCompleted, task.UploadDir)
		}
	}
	return c.JSON(fiber.Map{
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
func (s *Server) mergeChunks(task *types.TransferTask) error {
	var finalPath string
	if task.RelativePath != "" {
		// 目录结构与客户端保持一致，直接还原到 uploads/relativePath
		finalPath = filepath.Join(task.UploadDir, task.RelativePath)
		if err := os.MkdirAll(filepath.Dir(finalPath), 0755); err != nil {
			logrus.Errorf("Failed to create directory for %s: %v", finalPath, err)
			return err
		}
	} else {
		actualName, err := getAvailableFileName(task.UploadDir, task.FileName)
		if err != nil {
			logrus.Errorf("Failed to get available filename: %v", err)
			return err
		}
		finalPath = filepath.Join(task.UploadDir, actualName)
		task.FileName = actualName
	}

	finalFile, err := os.Create(finalPath)
	if err != nil {
		logrus.Errorf("Failed to create final file: %v", err)
		return err
	}
	defer finalFile.Close()

	chunkDir := filepath.Join(task.UploadDir, task.ID)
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
func (s *Server) downloadFile(c *fiber.Ctx) error {
	id := c.Params("id")
	task, exists := s.transferManager.GetTask(id)
	if !exists {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Task not found"})
	}
	if task.Status != types.StatusCompleted {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "File not ready for download"})
	}
	filePath := filepath.Join(task.UploadDir, task.FileName)
	return c.SendFile(filePath)
}

// getClientIP 获取客户端IP地址
func getClientIP(c *fiber.Ctx) string {
	// 尝试从各种头部获取真实IP
	// 优先检查X-Real-IP（Nginx代理）
	if ip := c.GetRespHeader("X-Real-IP"); ip != "" {
		return ip
	}

	// 检查X-Forwarded-For（代理链）
	if ip := c.GetRespHeader("X-Forwarded-For"); ip != "" {
		// X-Forwarded-For可能包含多个IP，取第一个
		if commaIndex := strings.Index(ip, ","); commaIndex != -1 {
			return strings.TrimSpace(ip[:commaIndex])
		}
		return strings.TrimSpace(ip)
	}

	// 检查X-Forwarded（标准代理头部）
	if ip := c.GetRespHeader("X-Forwarded"); ip != "" {
		return ip
	}

	// 最后使用RemoteAddr
	return c.IP()
}

// 新增：优雅关闭 Server 资源
func (s *Server) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.closed {
		return // 避免重复关闭
	}
	s.closed = true
	if s.app != nil {
		s.app.Shutdown()
	}
	if s.deleteManager != nil {
		s.deleteManager.Stop()
	}
	if s.transferManager != nil {
		s.transferManager.Close()
	}
}

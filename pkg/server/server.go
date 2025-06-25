package server

import (
	"fmt"
	"gitlab.feishuwg.com/feishu/feishudrop/pkg/types"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"crypto/md5"
	"encoding/hex"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/sirupsen/logrus"
)

const (
	ChunkSize = 1024 * 1024 // 1MB chunks
)

var UploadDir = "./uploads"

var (
	transferManager *types.TransferManager
)

type Server struct {
	Host      string
	Port      int
	TaskStore string
	UploadDir string
}

func NewServer(host string, port int, taskStore string, uploadDir string) (s *Server, err error) {
	s = &Server{
		Host:      host,
		Port:      port,
		TaskStore: taskStore,
		UploadDir: uploadDir,
	}

	if s.UploadDir != "" {
		UploadDir = s.UploadDir
	}

	// Create upload directory
	if err := os.MkdirAll(UploadDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create upload directory: %w", err)
	}

	// 初始化 TransferManager
	transferManager = types.NewTransferManager(s.TaskStore)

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
	// API routes

	// 静态资源
	app.Static("/assets", "./web/assets")
	app.Static("/vite.svg", "./web/vite.svg")
	app.Static("/", "./web/index.html")

	addr := fmt.Sprintf("%s:%d", s.Host, s.Port)
	logrus.Infof("Starting server on %s", addr)
	return app.Listen(addr)
}

// RegisterAPIRoutes 抽离 API 路由注册
func (s *Server) RegisterAPIRoutes(api fiber.Router) {
	api.Post("/tasks", createTask)
	api.Get("/tasks", getTasks)
	api.Get("/tasks/:id", getTask)
	api.Delete("/tasks/:id", deleteTask)
	api.Post("/tasks/:id/cancel", cancelTask)
	api.Get("/tasks/:id/chunks", getChunks)
	api.Post("/tasks/:id/chunks/:chunkIndex", uploadChunk)
	api.Get("/tasks/:id/download", downloadFile)
}

// createTask creates a new transfer task
func createTask(c *fiber.Ctx) error {
	var task types.TransferTask
	if err := c.BodyParser(&task); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}

	if task.ID == "" {
		hash := md5.Sum([]byte(fmt.Sprintf("%s_%d_%d", task.FileName, task.FileSize, time.Now().Unix())))
		task.ID = hex.EncodeToString(hash[:])
	}

	task.StartTime = time.Now()
	task.Status = types.StatusPending
	task.Progress = 0
	task.Speed = 0

	numChunks := int((task.FileSize + ChunkSize - 1) / ChunkSize)
	task.Chunks = make([]types.Chunk, numChunks)
	for i := 0; i < numChunks; i++ {
		offset := int64(i) * ChunkSize
		chunkSize := int64(ChunkSize)
		if offset+chunkSize > task.FileSize {
			chunkSize = task.FileSize - offset
		}
		task.Chunks[i] = types.Chunk{
			Index:    i,
			Offset:   offset,
			Size:     chunkSize,
			Uploaded: false,
		}
	}

	transferManager.AddTask(&task)

	return c.JSON(fiber.Map{
		"message": "Task created successfully",
		"task_id": task.ID,
	})
}

// getTasks returns all transfer tasks
func getTasks(c *fiber.Ctx) error {
	tasks := transferManager.GetAllTasks()
	return c.JSON(fiber.Map{"tasks": tasks})
}

// getTask returns a specific transfer task
func getTask(c *fiber.Ctx) error {
	id := c.Params("id")
	task, exists := transferManager.GetTask(id)
	if !exists {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Task not found"})
	}
	return c.JSON(task)
}

// deleteTask deletes a transfer task
func deleteTask(c *fiber.Ctx) error {
	id := c.Params("id")
	task, exists := transferManager.GetTask(id)
	if !exists {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Task not found"})
	}

	// Delete the file if it exists
	filePath := filepath.Join(UploadDir, task.FileName)
	if _, err := os.Stat(filePath); err == nil {
		os.Remove(filePath)
	}

	transferManager.RemoveTask(id)
	return c.JSON(fiber.Map{"message": "Task deleted"})
}

// cancelTask cancels a transfer task
func cancelTask(c *fiber.Ctx) error {
	id := c.Params("id")
	transferManager.UpdateTaskStatus(id, types.StatusCancelled, UploadDir)
	// 删除分块目录（已由 UpdateTaskStatus 自动处理）
	return c.JSON(fiber.Map{"message": "Task cancelled and chunks deleted"})
}

// getChunks returns the chunks for a transfer task
func getChunks(c *fiber.Ctx) error {
	id := c.Params("id")
	task, exists := transferManager.GetTask(id)
	if !exists {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Task not found"})
	}
	return c.JSON(fiber.Map{"chunks": task.Chunks})
}

// uploadChunk handles chunk upload
func uploadChunk(c *fiber.Ctx) error {
	id := c.Params("id")
	chunkIndexStr := c.Params("chunkIndex")
	task, exists := transferManager.GetTask(id)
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
	chunkDir := filepath.Join(UploadDir, id)
	if err := os.MkdirAll(chunkDir, 0755); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create chunk directory"})
	}
	chunkPath := filepath.Join(chunkDir, fmt.Sprintf("chunk_%d", chunkIndex))
	chunkFile, err := os.Create(chunkPath)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create chunk file"})
	}
	defer chunkFile.Close()
	written, err := io.Copy(chunkFile, file)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to write chunk"})
	}
	task.Mu.Lock()
	task.Chunks[chunkIndex].Uploaded = true
	task.Progress += written
	elapsed := time.Since(task.StartTime).Seconds()
	if elapsed > 0 {
		task.Speed = float64(task.Progress) / elapsed
	}
	task.Mu.Unlock()
	allUploaded := true
	task.Mu.RLock()
	for _, chunk := range task.Chunks {
		if !chunk.Uploaded {
			allUploaded = false
			break
		}
	}
	task.Mu.RUnlock()
	if allUploaded {
		if err := mergeChunks(task); err != nil {
			transferManager.UpdateTaskStatus(id, types.StatusFailed, UploadDir)
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to merge chunks"})
		}
		transferManager.UpdateTaskStatus(id, types.StatusCompleted, UploadDir)
	} else {
		transferManager.UpdateTaskStatus(id, types.StatusUploading, UploadDir)
	}
	return c.JSON(fiber.Map{
		"message":      "Chunk uploaded successfully",
		"written":      written,
		"all_uploaded": allUploaded,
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
	// 先获取不冲突的文件名
	actualName, err := getAvailableFileName(UploadDir, task.FileName)
	if err != nil {
		return err
	}
	finalPath := filepath.Join(UploadDir, actualName)
	finalFile, err := os.Create(finalPath)
	if err != nil {
		return err
	}
	defer finalFile.Close()
	// 更新任务的 FileName 字段为实际保存的文件名
	task.FileName = actualName

	chunkDir := filepath.Join(UploadDir, task.ID)
	for i := range task.Chunks {
		chunkPath := filepath.Join(chunkDir, fmt.Sprintf("chunk_%d", i))
		chunkData, err := os.ReadFile(chunkPath)
		if err != nil {
			return err
		}

		if _, err := finalFile.Write(chunkData); err != nil {
			return err
		}

		// Clean up chunk file
		os.Remove(chunkPath)
	}

	// Clean up chunk directory
	os.RemoveAll(chunkDir)

	// 文件合并后，校验整体 hash
	if task.FileHash != "" {
		if err := finalFile.Sync(); err != nil {
			return err
		}
		finalFile.Seek(0, 0)
		h := md5.New()
		if _, err := io.Copy(h, finalFile); err != nil {
			return err
		}
		finalHash := fmt.Sprintf("%x", h.Sum(nil))
		if finalHash != task.FileHash {
			os.Remove(finalPath)
			return fmt.Errorf("file hash mismatch after merge: want %s, got %s", task.FileHash, finalHash)
		}
	}

	return nil
}

// downloadFile serves the completed file for download
func downloadFile(c *fiber.Ctx) error {
	id := c.Params("id")
	task, exists := transferManager.GetTask(id)
	if !exists {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Task not found"})
	}
	if task.Status != types.StatusCompleted {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "File not ready for download"})
	}
	filePath := filepath.Join(UploadDir, task.FileName)
	return c.SendFile(filePath)
}

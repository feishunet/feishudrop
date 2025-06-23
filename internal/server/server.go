package server

import (
	"feishudrop/internal/types"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/sirupsen/logrus"
)

const (
	ChunkSize = 1024 * 1024 // 1MB chunks
	UploadDir = "./uploads"
)

var (
	transferManager = types.NewTransferManager()
	upgrader        = websocket.Upgrader{
		CheckOrigin: func(r *http.Request) bool {
			return true // Allow all origins for development
		},
	}
)

// Start starts the file transfer server
func Start(host string, port int) error {
	// Create upload directory
	if err := os.MkdirAll(UploadDir, 0755); err != nil {
		return fmt.Errorf("failed to create upload directory: %w", err)
	}

	// Setup Gin router
	router := gin.Default()

	// Enable CORS
	router.Use(func(c *gin.Context) {
		c.Header("Access-Control-Allow-Origin", "*")
		c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		c.Header("Access-Control-Allow-Headers", "Content-Type, Authorization")

		if c.Request.Method == "OPTIONS" {
			c.AbortWithStatus(204)
			return
		}

		c.Next()
	})

	// API routes
	api := router.Group("/api")
	{
		api.POST("/tasks", createTask)
		api.GET("/tasks", getTasks)
		api.GET("/tasks/:id", getTask)
		api.DELETE("/tasks/:id", deleteTask)
		api.POST("/tasks/:id/pause", pauseTask)
		api.POST("/tasks/:id/resume", resumeTask)
		api.POST("/tasks/:id/cancel", cancelTask)
		api.POST("/tasks/:id/retry", retryTask)
		api.GET("/tasks/:id/chunks", getChunks)
		api.POST("/tasks/:id/chunks/:chunkIndex", uploadChunk)
		api.GET("/tasks/:id/download", downloadFile)
	}

	// WebSocket for real-time updates
	router.GET("/ws", handleWebSocket)

	// Static file serving for web UI
	router.Static("/static", "./web/static")
	router.LoadHTMLGlob("web/templates/*")
	router.GET("/", func(c *gin.Context) {
		c.HTML(http.StatusOK, "index.html", nil)
	})

	addr := fmt.Sprintf("%s:%d", host, port)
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

	// Set initial values
	task.StartTime = time.Now()
	task.Status = types.StatusPending
	task.Progress = 0
	task.Speed = 0

	// Add task to manager
	transferManager.AddTask(&task)

	c.JSON(http.StatusOK, gin.H{
		"message": "Task created successfully",
		"task_id": task.ID,
	})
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
	task, exists := transferManager.GetTask(id)
	if !exists {
		c.JSON(http.StatusNotFound, gin.H{"error": "Task not found"})
		return
	}

	// Delete the file if it exists
	filePath := filepath.Join(UploadDir, task.FileName)
	if _, err := os.Stat(filePath); err == nil {
		os.Remove(filePath)
	}

	transferManager.RemoveTask(id)
	c.JSON(http.StatusOK, gin.H{"message": "Task deleted"})
}

// pauseTask pauses a transfer task
func pauseTask(c *gin.Context) {
	id := c.Param("id")
	transferManager.UpdateTaskStatus(id, types.StatusPaused)
	c.JSON(http.StatusOK, gin.H{"message": "Task paused"})
}

// resumeTask resumes a transfer task
func resumeTask(c *gin.Context) {
	id := c.Param("id")
	transferManager.UpdateTaskStatus(id, types.StatusUploading)
	c.JSON(http.StatusOK, gin.H{"message": "Task resumed"})
}

// cancelTask cancels a transfer task
func cancelTask(c *gin.Context) {
	id := c.Param("id")
	transferManager.UpdateTaskStatus(id, types.StatusCancelled)
	c.JSON(http.StatusOK, gin.H{"message": "Task cancelled"})
}

// retryTask retries a failed transfer task
func retryTask(c *gin.Context) {
	id := c.Param("id")
	task, exists := transferManager.GetTask(id)
	if !exists {
		c.JSON(http.StatusNotFound, gin.H{"error": "Task not found"})
		return
	}

	// Reset task state
	task.Mu.Lock()
	task.Status = types.StatusPending
	task.Progress = 0
	task.Speed = 0
	task.Error = ""
	task.StartTime = time.Now()
	task.EndTime = time.Time{}

	// Reset chunks
	for i := range task.Chunks {
		task.Chunks[i].Uploaded = false
	}
	task.Mu.Unlock()

	c.JSON(http.StatusOK, gin.H{"message": "Task retry initiated"})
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
	defer chunkFile.Close()

	// Copy chunk data
	written, err := chunkFile.ReadFrom(file)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to write chunk"})
		return
	}

	// Update task progress
	task.Mu.Lock()
	task.Chunks[chunkIndex].Uploaded = true
	task.Progress += written

	// Calculate speed
	elapsed := time.Since(task.StartTime).Seconds()
	if elapsed > 0 {
		task.Speed = float64(task.Progress) / elapsed
	}
	task.Mu.Unlock()

	// Check if all chunks are uploaded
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
		// Merge chunks into final file
		if err := mergeChunks(task); err != nil {
			transferManager.UpdateTaskStatus(id, types.StatusFailed)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to merge chunks"})
			return
		}
		transferManager.UpdateTaskStatus(id, types.StatusCompleted)
	} else {
		transferManager.UpdateTaskStatus(id, types.StatusUploading)
	}

	c.JSON(http.StatusOK, gin.H{
		"message":      "Chunk uploaded successfully",
		"written":      written,
		"all_uploaded": allUploaded,
	})
}

// mergeChunks merges all chunks into the final file
func mergeChunks(task *types.TransferTask) error {
	finalPath := filepath.Join(UploadDir, task.FileName)
	finalFile, err := os.Create(finalPath)
	if err != nil {
		return err
	}
	defer finalFile.Close()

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
	return nil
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

// handleWebSocket handles WebSocket connections for real-time updates
func handleWebSocket(c *gin.Context) {
	conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		logrus.Errorf("WebSocket upgrade failed: %v", err)
		return
	}
	defer conn.Close()

	// Send initial task list
	tasks := transferManager.GetAllTasks()
	if err := conn.WriteJSON(gin.H{
		"type": "tasks_update",
		"data": tasks,
	}); err != nil {
		logrus.Errorf("Failed to send initial tasks: %v", err)
		return
	}

	// Keep connection alive and send periodic updates
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			tasks := transferManager.GetAllTasks()
			if err := conn.WriteJSON(gin.H{
				"type": "tasks_update",
				"data": tasks,
			}); err != nil {
				logrus.Errorf("Failed to send tasks update: %v", err)
				return
			}
		}
	}
}

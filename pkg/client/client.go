package client

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"gitlab.feishuwg.com/feishu/feishudrop/pkg/rotate"
	"gitlab.feishuwg.com/feishu/feishudrop/pkg/types"

	"github.com/sirupsen/logrus"
)

const (
	ChunkSize = 1024 * 1024 // 1MB chunks
)

// Client represents a file transfer client
type Client struct {
	httpClient    *http.Client
	taskStorePath string
	rotator       rotate.Rotator // 使用新的轮转接口
}

var (
	localTasks []*types.TransferTask
	storeMu    sync.Mutex
)

// LoadLocalTasks 加载本地任务
func (c *Client) LoadLocalTasks() {
	if c.rotator != nil {
		tasks, err := c.rotator.LoadTasks()
		if err == nil {
			localTasks = tasks
		}
	}
}

// SaveLocalTasks 保存本地任务
func (c *Client) SaveLocalTasks() {
	logrus.Infof("Saving %d local tasks to %s", len(localTasks), c.taskStorePath)
	if c.rotator != nil {
		if err := c.rotator.SaveTasks(localTasks); err != nil {
			logrus.Errorf("Failed to save tasks using rotator: %v", err)
		}
	}
}

// SaveLocalTasksAsync 异步保存本地任务
func (c *Client) SaveLocalTasksAsync() {
	go c.SaveLocalTasks()
}

// NewClient creates a new file transfer client
func NewClient(taskStorePath string) *Client {
	client := &Client{
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
		taskStorePath: taskStorePath,
	}

	// 初始化轮转管理器
	if taskStorePath != "" {
		client.rotator = rotate.NewDefaultRotator(taskStorePath)
	}

	return client
}

// NewClientWithRotate creates a new file transfer client with custom rotation settings
func NewClientWithRotate(taskStorePath string, maxSize, maxBackups, maxAge int, compress bool) *Client {
	client := &Client{
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
		taskStorePath: taskStorePath,
	}

	// 初始化自定义轮转管理器
	if taskStorePath != "" {
		config := &rotate.LumberjackRotateConfig{
			FilePath:      taskStorePath,
			MaxSize:       maxSize,
			MaxBackups:    maxBackups,
			MaxAge:        maxAge,
			Compress:      compress,
			RetentionDays: 90, // 保留90天的记录
		}
		client.rotator = rotate.NewLumberjackRotateManager(config)
	}

	return client
}

// Start starts the file transfer client
func Start(serverAddr, filePath, taskStorePath string) error {
	client := NewClient(taskStorePath)
	defer func() {
		if client.rotator != nil {
			client.rotator.Close()
		}
	}()

	client.LoadLocalTasks()
	defer func() {
		client.SaveLocalTasks() // 最后再保存一次，确保数据不丢失
	}()
	err := client.UploadFile(serverAddr, filePath)
	return err
}

// StartWithRotate starts the file transfer client with custom rotation settings
func StartWithRotate(serverAddr, filePath, taskStorePath string, maxSize, maxBackups, maxAge int, compress bool) error {
	client := NewClientWithRotate(taskStorePath, maxSize, maxBackups, maxAge, compress)
	defer func() {
		if client.rotator != nil {
			client.rotator.Close()
		}
	}()

	client.LoadLocalTasks()
	defer func() {
		client.SaveLocalTasks() // 最后再保存一次，确保数据不丢失
	}()
	err := client.UploadFile(serverAddr, filePath)
	return err
}

// UploadFile uploads a file to the server
func (c *Client) UploadFile(serverAddr, filePath string) error {
	relativePath := filepath.Base(filePath)
	return c.UploadFileWithRelativePath(serverAddr, filePath, relativePath)
}

// UploadFileWithRelativePath uploads a file to the server with a given relative path
func (c *Client) UploadFileWithRelativePath(serverAddr, filePath, relativePath string) error {
	// Check if file exists
	fileInfo, err := os.Stat(filePath)
	if err != nil {
		return fmt.Errorf("failed to stat file: %w", err)
	}

	fileName := filepath.Base(filePath)
	fileSize := fileInfo.Size()
	fileMTime := fileInfo.ModTime()

	// 计算文件整体 hash
	fileHash, err := calcFileMD5(filePath)
	if err != nil {
		return fmt.Errorf("failed to calc file hash: %w", err)
	}

	// Create transfer task
	taskID, err := c.createTransferTask(serverAddr, fileName, fileSize, fileHash, relativePath)
	if err != nil {
		return fmt.Errorf("failed to create transfer task: %w", err)
	}

	logrus.Infof("Created transfer task: %s", taskID)

	// 新建本地任务
	task := &types.TransferTask{
		ID:           taskID,
		FileName:     fileName,
		FileSize:     fileSize,
		Status:       types.StatusUploading,
		Progress:     0,
		Speed:        0,
		StartTime:    time.Now(),
		FileHash:     fileHash,
		ServerIP:     extractServerIP(serverAddr), // 记录服务器IP
		RelativePath: relativePath,                // 新增
	}
	// 分块信息
	numChunks := int((fileSize + ChunkSize - 1) / ChunkSize)
	// 处理空文件的情况
	if numChunks == 0 && fileSize == 0 {
		numChunks = 1 // 空文件至少需要一个分块
	}
	chunks := make([]types.Chunk, numChunks)
	for i := 0; i < numChunks; i++ {
		offset := int64(i) * ChunkSize
		chunkSize := ChunkSize
		if offset+int64(chunkSize) > fileSize {
			chunkSize = int(fileSize - offset)
		}
		// 修复：即使chunkSize为0，也要创建分块记录，确保索引连续性
		chunks[i] = types.Chunk{
			Index:    i,
			Offset:   offset,
			Size:     int64(chunkSize),
			Uploaded: false,
		}
	}
	task.Chunks = chunks
	localTasks = append(localTasks, task)

	// 使用协程并发上传分块
	var wg sync.WaitGroup
	numWorkers := 4 // 并发上传的协程数量
	jobs := make(chan int, numChunks)

	for i := 0; i < numWorkers; i++ {
		wg.Add(1)
		go c.chunkUploadWorker(serverAddr, task, &wg, jobs, fileMTime, filePath)
	}

	for i := 0; i < numChunks; i++ {
		jobs <- i
	}
	close(jobs)

	wg.Wait()

	// 检查所有分块是否上传成功
	allChunksUploaded := true
	for _, chunk := range task.Chunks {
		if !chunk.Uploaded {
			allChunksUploaded = false
			break
		}
	}

	if allChunksUploaded {
		task.Status = types.StatusCompleted
		task.EndTime = time.Now()
		logrus.Infof("All chunks uploaded successfully!")
	} else {
		task.Status = types.StatusFailed
		task.EndTime = time.Now()
		logrus.Errorf("Some chunks failed to upload")
	}

	// 保存任务记录
	c.SaveLocalTasks()

	// 清理过期的成功任务记录（保留最近30天）
	c.cleanupOldTasks()

	return nil
}

// UploadDirectory 递归上传目录下所有文件，保留相对路径
func (c *Client) UploadDirectory(serverAddr, dirPath string) error {
	return filepath.Walk(dirPath, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil // 跳过目录
		}
		relPath, err := filepath.Rel(dirPath, path)
		if err != nil {
			return err
		}
		return c.UploadFileWithRelativePath(serverAddr, path, relPath)
	})
}

// chunkUploadWorker 是一个并发上传分块的工作协程
func (c *Client) chunkUploadWorker(serverAddr string, task *types.TransferTask, wg *sync.WaitGroup, jobs <-chan int, fileMTime time.Time, filePath string) {
	defer wg.Done()

	file, err := os.Open(filePath)
	if err != nil {
		logrus.Errorf("Failed to open file for worker: %v", err)
		return
	}
	defer file.Close()

	for chunkIndex := range jobs {
		if task.Status == types.StatusPaused {
			return
		}
		storeMu.Lock()
		if task.Chunks[chunkIndex].Uploaded {
			storeMu.Unlock()
			continue
		}
		storeMu.Unlock()

		offset := task.Chunks[chunkIndex].Offset
		chunkSize := int(task.Chunks[chunkIndex].Size)

		if chunkSize <= 0 {
			const maxRetries = 3
			var uploadErr error
			for i := 0; i < maxRetries; i++ {
				uploadErr = c.uploadChunk(serverAddr, task.ID, chunkIndex, file, offset, chunkSize)
				if uploadErr == nil {
					break
				}
			}
			if uploadErr != nil {
				logrus.Errorf("Failed to upload empty chunk %d after %d retries: %v", chunkIndex, maxRetries, uploadErr)
				continue
			}
			storeMu.Lock()
			task.Chunks[chunkIndex].Uploaded = true
			storeMu.Unlock()
			continue
		}

		curInfo, err := file.Stat()
		if err != nil || curInfo.Size() != task.FileSize || !curInfo.ModTime().Equal(fileMTime) {
			task.Status = types.StatusFailed
			logrus.Errorf("File was modified during upload, aborting")
			return
		}

		const maxRetries = 3
		var uploadErr error
		for i := 0; i < maxRetries; i++ {
			uploadErr = c.uploadChunk(serverAddr, task.ID, chunkIndex, file, offset, chunkSize)
			if uploadErr == nil {
				break
			}
		}
		if uploadErr != nil {
			logrus.Errorf("Failed to upload chunk %d after %d retries: %v", chunkIndex, maxRetries, uploadErr)
			continue
		}
		storeMu.Lock()
		task.Chunks[chunkIndex].Uploaded = true
		task.Progress += int64(chunkSize)
		storeMu.Unlock()
		logrus.Infof("Chunk %d uploaded for task %s", chunkIndex, task.ID)
	}
}

// 计算文件整体 MD5
func calcFileMD5(filePath string) (string, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := md5.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// createTransferTask creates a new transfer task on the server
func (c *Client) createTransferTask(serverAddr, fileName string, fileSize int64, fileHash string, relativePath string) (string, error) {
	// Generate task ID based on file name and size
	hash := md5.Sum([]byte(fmt.Sprintf("%s_%d_%d", fileName, fileSize, time.Now().Unix())))
	taskID := hex.EncodeToString(hash[:])

	// Calculate chunks
	numChunks := int((fileSize + ChunkSize - 1) / ChunkSize)
	// 处理空文件的情况
	if numChunks == 0 && fileSize == 0 {
		numChunks = 1 // 空文件至少需要一个分块
	}
	chunks := make([]types.Chunk, numChunks)
	for i := 0; i < numChunks; i++ {
		offset := int64(i) * ChunkSize
		chunkSize := ChunkSize
		if offset+int64(chunkSize) > fileSize {
			chunkSize = int(fileSize - offset)
		}
		// 修复：即使chunkSize为0，也要创建分块记录，确保索引连续性
		chunks[i] = types.Chunk{
			Index:    i,
			Offset:   offset,
			Size:     int64(chunkSize),
			Uploaded: false,
		}
	}

	// Create task
	task := &types.TransferTask{
		ID:           taskID,
		FileName:     fileName,
		FileSize:     fileSize,
		Status:       types.StatusPending,
		Progress:     0,
		Speed:        0,
		StartTime:    time.Now(),
		Chunks:       chunks,
		FileHash:     fileHash,
		RelativePath: relativePath, // 新增
	}

	// Send task to server
	jsonData, err := json.Marshal(task)
	if err != nil {
		return "", err
	}

	resp, err := c.httpClient.Post(
		fmt.Sprintf("%s/api/tasks", serverAddr),
		"application/json",
		bytes.NewBuffer(jsonData),
	)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("server returned %d: %s", resp.StatusCode, string(body))
	}

	return taskID, nil
}

// uploadChunk uploads a single chunk to the server
func (c *Client) uploadChunk(serverAddr, taskID string, chunkIndex int, file *os.File, offset int64, chunkSize int) error {
	if _, err := file.Seek(offset, 0); err != nil {
		logrus.Errorf("Failed to seek to offset %d for chunk %d: %v", offset, chunkIndex, err)
		return err
	}
	chunkData := make([]byte, chunkSize)
	n, err := file.Read(chunkData)
	if err != nil && err != io.EOF {
		logrus.Errorf("Failed to read chunk %d data: %v", chunkIndex, err)
		return err
	}
	chunkData = chunkData[:n]
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	part, err := writer.CreateFormFile("chunk", fmt.Sprintf("chunk_%d", chunkIndex))
	if err != nil {
		logrus.Errorf("Failed to create form file for chunk %d: %v", chunkIndex, err)
		return err
	}
	if _, err := part.Write(chunkData); err != nil {
		logrus.Errorf("Failed to write chunk %d data to form: %v", chunkIndex, err)
		return err
	}
	writer.Close()
	url := fmt.Sprintf("%s/api/tasks/%s/chunks/%d", serverAddr, taskID, chunkIndex)
	req, err := http.NewRequest("POST", url, &buf)
	if err != nil {
		logrus.Errorf("Failed to create request for chunk %d: %v", chunkIndex, err)
		return err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	resp, err := c.httpClient.Do(req)
	if err != nil {
		logrus.Errorf("Failed to send chunk %d request: %v", chunkIndex, err)
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		logrus.Errorf("Server returned %d for chunk %d: %s", resp.StatusCode, chunkIndex, string(body))
		return fmt.Errorf("server returned %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

// getTaskStatus gets the status of a transfer task
func (c *Client) getTaskStatus(serverAddr, taskID string) (types.TransferStatus, error) {
	resp, err := c.httpClient.Get(fmt.Sprintf("%s/api/tasks/%s", serverAddr, taskID))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("server returned %d", resp.StatusCode)
	}

	var task types.TransferTask
	if err := json.NewDecoder(resp.Body).Decode(&task); err != nil {
		return "", err
	}

	return task.Status, nil
}

// PauseTask pauses a transfer task
func (c *Client) PauseTask(serverAddr, taskID string) error {
	return c.updateTaskStatus(serverAddr, taskID, "pause")
}

// ResumeTask resumes a transfer task
func (c *Client) ResumeTask(serverAddr, taskID string) error {
	return c.updateTaskStatus(serverAddr, taskID, "resume")
}

// CancelTask cancels a transfer task
func (c *Client) CancelTask(serverAddr, taskID string) error {
	return c.updateTaskStatus(serverAddr, taskID, "cancel")
}

// RetryTask retries a transfer task
func (c *Client) RetryTask(serverAddr, taskID string) error {
	return c.updateTaskStatus(serverAddr, taskID, "retry")
}

// updateTaskStatus updates the status of a transfer task
func (c *Client) updateTaskStatus(serverAddr, taskID, action string) error {
	resp, err := c.httpClient.Post(
		fmt.Sprintf("%s/api/tasks/%s/%s", serverAddr, taskID, action),
		"application/json",
		nil,
	)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("server returned %d: %s", resp.StatusCode, string(body))
	}

	return nil
}

// GetTasks gets all transfer tasks
func (c *Client) GetTasks(serverAddr string) ([]*types.TransferTask, error) {
	resp, err := c.httpClient.Get(fmt.Sprintf("%s/api/tasks", serverAddr))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("server returned %d", resp.StatusCode)
	}

	var result struct {
		Tasks []*types.TransferTask `json:"tasks"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}

	return result.Tasks, nil
}

// DeleteTask deletes a transfer task
func (c *Client) DeleteTask(serverAddr, taskID string) error {
	req, err := http.NewRequest("DELETE", fmt.Sprintf("%s/api/tasks/%s", serverAddr, taskID), nil)
	if err != nil {
		return err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("server returned %d: %s", resp.StatusCode, string(body))
	}

	return nil
}

// PauseLocalTask 暂停本地任务
func (c *Client) PauseLocalTask(taskID string) {
	for _, t := range localTasks {
		if t.ID == taskID {
			t.Status = types.StatusPaused
			logrus.Infof("Task %s paused locally", t.ID)
			break
		}
	}
}

// ResumeLocalTask 恢复本地任务并断点续传
func (c *Client) ResumeLocalTask(serverAddr string, taskID string) error {
	for _, t := range localTasks {
		if t.ID == taskID && t.Status == types.StatusPaused {
			t.Status = types.StatusUploading
			return c.ResumeUpload(serverAddr, t)
		}
	}
	return fmt.Errorf("task not found or not paused")
}

// ResumeUpload 断点续传
func (c *Client) ResumeUpload(serverAddr string, task *types.TransferTask) error {
	file, err := os.Open(task.FileName)
	if err != nil {
		return fmt.Errorf("failed to open file: %w", err)
	}
	defer file.Close()

	numChunks := len(task.Chunks)
	for i := 0; i < numChunks; i++ {
		// 检查本地状态
		if task.Status == types.StatusPaused {
			logrus.Infof("Task %s paused locally", task.ID)
			return nil
		}
		if task.Chunks[i].Uploaded {
			continue // 跳过已上传分块
		}
		offset := task.Chunks[i].Offset
		chunkSize := int(task.Chunks[i].Size)
		logrus.Infof("Resuming upload chunk %d/%d (offset: %d, size: %d)", i+1, numChunks, offset, chunkSize)
		if err := c.uploadChunk(serverAddr, task.ID, i, file, offset, chunkSize); err != nil {
			task.Status = types.StatusFailed
			return fmt.Errorf("failed to upload chunk %d: %w", i, err)
		}
		// 标记分块已上传
		task.Chunks[i].Uploaded = true
		task.Progress += int64(chunkSize)
	}
	task.Status = types.StatusCompleted
	logrus.Infof("Task %s upload completed!", task.ID)
	return nil
}

// cleanupOldTasks 清理过期的成功任务记录（保留最近30天）
func (c *Client) cleanupOldTasks() {
	now := time.Now()
	threshold := now.AddDate(0, 0, -30)

	var newTasks []*types.TransferTask
	for _, task := range localTasks {
		if task.Status == types.StatusCompleted && task.EndTime.Before(threshold) {
			continue
		}
		newTasks = append(newTasks, task)
	}

	localTasks = newTasks
}

// extractServerIP 从服务器地址中提取IP地址
func extractServerIP(serverAddr string) string {
	// 移除协议前缀
	if strings.HasPrefix(serverAddr, "http://") {
		serverAddr = strings.TrimPrefix(serverAddr, "http://")
	} else if strings.HasPrefix(serverAddr, "https://") {
		serverAddr = strings.TrimPrefix(serverAddr, "https://")
	}

	// 提取IP和端口
	if colonIndex := strings.Index(serverAddr, ":"); colonIndex != -1 {
		return serverAddr[:colonIndex]
	}

	return serverAddr
}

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
	"sync"
	"time"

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
}

// ClientManager 用于管理本地任务列表
var localTasks []*types.TransferTask

var storeMu sync.Mutex

// LoadLocalTasks 加载本地任务
func (c *Client) LoadLocalTasks() {
	tasks, err := LoadTasks(c.taskStorePath)
	if err == nil {
		localTasks = tasks
	}
}

// SaveLocalTasks 保存本地任务
func (c *Client) SaveLocalTasks() {
	_ = SaveTasks(localTasks, c.taskStorePath)
}

// NewClient creates a new file transfer client
func NewClient(taskStorePath string) *Client {
	return &Client{
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
		taskStorePath: taskStorePath,
	}
}

// Start starts the file transfer client
func Start(serverAddr, filePath, taskStorePath string) error {
	client := NewClient(taskStorePath)
	client.LoadLocalTasks()
	defer client.SaveLocalTasks()
	err := client.UploadFile(serverAddr, filePath)
	// 上传任务完成后，更新本地任务状态
	client.SaveLocalTasks()
	return err
}

// UploadFile uploads a file to the server
func (c *Client) UploadFile(serverAddr, filePath string) error {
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
	taskID, err := c.createTransferTask(serverAddr, fileName, fileSize, fileHash)
	if err != nil {
		return fmt.Errorf("failed to create transfer task: %w", err)
	}

	logrus.Infof("Created transfer task: %s", taskID)

	// 新建本地任务
	task := &types.TransferTask{
		ID:        taskID,
		FileName:  fileName,
		FileSize:  fileSize,
		Status:    types.StatusUploading,
		Progress:  0,
		Speed:     0,
		StartTime: time.Now(),
		FileHash:  fileHash,
	}
	// 分块信息
	numChunks := int((fileSize + ChunkSize - 1) / ChunkSize)
	chunks := make([]types.Chunk, numChunks)

	file, err := os.Open(filePath)
	if err != nil {
		return fmt.Errorf("failed to open file for hashing: %w", err)
	}
	defer file.Close()

	for i := 0; i < numChunks; i++ {
		offset := int64(i) * ChunkSize
		chunkSize := ChunkSize
		if offset+int64(chunkSize) > fileSize {
			chunkSize = int(fileSize - offset)
		}

		chunks[i] = types.Chunk{
			Index:    i,
			Offset:   offset,
			Size:     int64(chunkSize),
			Uploaded: false,
		}
	}
	task.Chunks = chunks
	localTasks = append(localTasks, task)
	c.SaveLocalTasks()

	// 使用协程并发上传分块
	var wg sync.WaitGroup
	numWorkers := 4 // 并发上传的协程数量
	jobs := make(chan int, numChunks)

	// Re-open file for concurrent reading
	fileForUpload, err := os.Open(filePath)
	if err != nil {
		return fmt.Errorf("failed to open file for upload: %w", err)
	}
	defer fileForUpload.Close()

	for i := 0; i < numWorkers; i++ {
		wg.Add(1)
		go c.chunkUploadWorker(serverAddr, task, &wg, jobs, fileMTime, fileForUpload)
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
		logrus.Infof("All chunks uploaded successfully!")
	} else {
		task.Status = types.StatusFailed
		logrus.Errorf("Some chunks failed to upload")
	}

	c.SaveLocalTasks()
	return nil
}

// chunkUploadWorker 是一个并发上传分块的工作协程
func (c *Client) chunkUploadWorker(serverAddr string, task *types.TransferTask, wg *sync.WaitGroup, jobs <-chan int, fileMTime time.Time, file *os.File) {
	defer wg.Done()

	for chunkIndex := range jobs {
		if task.Status == types.StatusPaused {
			logrus.Infof("Task %s paused, worker exiting.", task.ID)
			return
		}

		if task.Chunks[chunkIndex].Uploaded {
			continue // 跳过已上传分块
		}

		offset := task.Chunks[chunkIndex].Offset
		chunkSize := int(task.Chunks[chunkIndex].Size)
		logrus.Infof("Uploading chunk %d/%d (offset: %d, size: %d)", chunkIndex+1, len(task.Chunks), offset, chunkSize)

		// 检查文件是否被修改
		curInfo, err := file.Stat()
		if err != nil || curInfo.Size() != task.FileSize || !curInfo.ModTime().Equal(fileMTime) {
			task.Status = types.StatusFailed
			c.SaveLocalTasks()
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
			logrus.Warnf("Failed to upload chunk %d, retrying (%d/%d): %v", chunkIndex, i+1, maxRetries, uploadErr)
			time.Sleep(time.Second * time.Duration(i+1)) // Exponential backoff
		}

		if uploadErr != nil {
			logrus.Errorf("Failed to upload chunk %d after %d retries: %v", chunkIndex, maxRetries, uploadErr)
			continue
		}

		storeMu.Lock()
		task.Chunks[chunkIndex].Uploaded = true
		task.Progress += int64(chunkSize)
		c.SaveLocalTasks()
		storeMu.Unlock()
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
func (c *Client) createTransferTask(serverAddr, fileName string, fileSize int64, fileHash string) (string, error) {
	// Generate task ID based on file name and size
	hash := md5.Sum([]byte(fmt.Sprintf("%s_%d_%d", fileName, fileSize, time.Now().Unix())))
	taskID := hex.EncodeToString(hash[:])

	// Calculate chunks
	numChunks := int((fileSize + ChunkSize - 1) / ChunkSize)
	chunks := make([]types.Chunk, numChunks)
	for i := 0; i < numChunks; i++ {
		offset := int64(i) * ChunkSize
		chunkSize := ChunkSize
		if offset+int64(chunkSize) > fileSize {
			chunkSize = int(fileSize - offset)
		}
		chunks[i] = types.Chunk{
			Index:    i,
			Offset:   offset,
			Size:     int64(chunkSize),
			Uploaded: false,
		}
	}

	// Create task
	task := &types.TransferTask{
		ID:        taskID,
		FileName:  fileName,
		FileSize:  fileSize,
		Status:    types.StatusPending,
		Progress:  0,
		Speed:     0,
		StartTime: time.Now(),
		Chunks:    chunks,
		FileHash:  fileHash,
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
	// Seek to the correct position in the file
	if _, err := file.Seek(offset, 0); err != nil {
		return err
	}

	// Read chunk data
	chunkData := make([]byte, chunkSize)
	n, err := file.Read(chunkData)
	if err != nil && err != io.EOF {
		return err
	}
	chunkData = chunkData[:n]

	// Create multipart form
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)

	// Add chunk file
	part, err := writer.CreateFormFile("chunk", fmt.Sprintf("chunk_%d", chunkIndex))
	if err != nil {
		return err
	}
	if _, err := part.Write(chunkData); err != nil {
		return err
	}

	writer.Close()

	// Send chunk to server
	url := fmt.Sprintf("%s/api/tasks/%s/chunks/%d", serverAddr, taskID, chunkIndex)
	req, err := http.NewRequest("POST", url, &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())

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
			c.SaveLocalTasks()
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
			c.SaveLocalTasks()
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
			c.SaveLocalTasks()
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
			c.SaveLocalTasks()
			return fmt.Errorf("failed to upload chunk %d: %w", i, err)
		}
		// 标记分块已上传
		task.Chunks[i].Uploaded = true
		task.Progress += int64(chunkSize)
		c.SaveLocalTasks()
	}
	task.Status = types.StatusCompleted
	c.SaveLocalTasks()
	logrus.Infof("Task %s upload completed!", task.ID)
	return nil
}

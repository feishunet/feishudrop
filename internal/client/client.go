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
	"time"

	"feishudrop/internal/types"

	"github.com/sirupsen/logrus"
)

const (
	ChunkSize = 1024 * 1024 // 1MB chunks
)

// Client represents a file transfer client
type Client struct {
	serverAddr string
	httpClient *http.Client
}

// NewClient creates a new file transfer client
func NewClient(serverAddr string) *Client {
	return &Client{
		serverAddr: serverAddr,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

// Start starts the file transfer client
func Start(serverAddr, filePath string) error {
	client := NewClient(serverAddr)
	return client.UploadFile(filePath)
}

// UploadFile uploads a file to the server
func (c *Client) UploadFile(filePath string) error {
	// Check if file exists
	fileInfo, err := os.Stat(filePath)
	if err != nil {
		return fmt.Errorf("failed to stat file: %w", err)
	}

	fileName := filepath.Base(filePath)
	fileSize := fileInfo.Size()

	// Create transfer task
	taskID, err := c.createTransferTask(fileName, fileSize)
	if err != nil {
		return fmt.Errorf("failed to create transfer task: %w", err)
	}

	logrus.Infof("Created transfer task: %s", taskID)

	// Open file for reading
	file, err := os.Open(filePath)
	if err != nil {
		return fmt.Errorf("failed to open file: %w", err)
	}
	defer file.Close()

	// Calculate number of chunks
	numChunks := int((fileSize + ChunkSize - 1) / ChunkSize)
	logrus.Infof("File size: %d bytes, Chunks: %d", fileSize, numChunks)

	// Upload chunks
	for i := 0; i < numChunks; i++ {
		offset := int64(i) * ChunkSize
		chunkSize := ChunkSize
		if offset+int64(chunkSize) > fileSize {
			chunkSize = int(fileSize - offset)
		}

		logrus.Infof("Uploading chunk %d/%d (offset: %d, size: %d)", i+1, numChunks, offset, chunkSize)

		if err := c.uploadChunk(taskID, i, file, offset, chunkSize); err != nil {
			return fmt.Errorf("failed to upload chunk %d: %w", i, err)
		}

		// Check task status
		status, err := c.getTaskStatus(taskID)
		if err != nil {
			logrus.Warnf("Failed to get task status: %v", err)
		} else {
			logrus.Infof("Task status: %s", status)
			if status == types.StatusCompleted {
				logrus.Infof("File upload completed successfully!")
				return nil
			} else if status == types.StatusFailed || status == types.StatusCancelled {
				return fmt.Errorf("upload failed with status: %s", status)
			}
		}
	}

	logrus.Infof("All chunks uploaded successfully!")
	return nil
}

// createTransferTask creates a new transfer task on the server
func (c *Client) createTransferTask(fileName string, fileSize int64) (string, error) {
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
	}

	// Send task to server
	jsonData, err := json.Marshal(task)
	if err != nil {
		return "", err
	}

	resp, err := c.httpClient.Post(
		fmt.Sprintf("%s/api/tasks", c.serverAddr),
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
func (c *Client) uploadChunk(taskID string, chunkIndex int, file *os.File, offset int64, chunkSize int) error {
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
	url := fmt.Sprintf("%s/api/tasks/%s/chunks/%d", c.serverAddr, taskID, chunkIndex)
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
func (c *Client) getTaskStatus(taskID string) (types.TransferStatus, error) {
	resp, err := c.httpClient.Get(fmt.Sprintf("%s/api/tasks/%s", c.serverAddr, taskID))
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
func (c *Client) PauseTask(taskID string) error {
	return c.updateTaskStatus(taskID, "pause")
}

// ResumeTask resumes a transfer task
func (c *Client) ResumeTask(taskID string) error {
	return c.updateTaskStatus(taskID, "resume")
}

// CancelTask cancels a transfer task
func (c *Client) CancelTask(taskID string) error {
	return c.updateTaskStatus(taskID, "cancel")
}

// RetryTask retries a transfer task
func (c *Client) RetryTask(taskID string) error {
	return c.updateTaskStatus(taskID, "retry")
}

// updateTaskStatus updates the status of a transfer task
func (c *Client) updateTaskStatus(taskID, action string) error {
	resp, err := c.httpClient.Post(
		fmt.Sprintf("%s/api/tasks/%s/%s", c.serverAddr, taskID, action),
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
func (c *Client) GetTasks() ([]*types.TransferTask, error) {
	resp, err := c.httpClient.Get(fmt.Sprintf("%s/api/tasks", c.serverAddr))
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
func (c *Client) DeleteTask(taskID string) error {
	req, err := http.NewRequest("DELETE", fmt.Sprintf("%s/api/tasks/%s", c.serverAddr, taskID), nil)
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

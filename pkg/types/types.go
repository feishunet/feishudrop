package types

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// TransferStatus represents the status of a file transfer
type TransferStatus string

const (
	StatusPending   TransferStatus = "pending"
	StatusUploading TransferStatus = "uploading"
	StatusPaused    TransferStatus = "paused"
	StatusCompleted TransferStatus = "completed"
	StatusFailed    TransferStatus = "failed"
	StatusCancelled TransferStatus = "cancelled"
)

// TransferTask represents a file transfer task
type TransferTask struct {
	ID        string         `json:"id"`
	FileName  string         `json:"file_name"`
	FileSize  int64          `json:"file_size"`
	Status    TransferStatus `json:"status"`
	Progress  int64          `json:"progress"`
	Speed     float64        `json:"speed"` // bytes per second
	StartTime time.Time      `json:"start_time"`
	EndTime   time.Time      `json:"end_time,omitempty"`
	Error     string         `json:"error,omitempty"`
	Chunks    []Chunk        `json:"chunks"`
	FileHash  string         `json:"file_hash"`
	Mu        sync.RWMutex   `json:"-"`
}

// Chunk represents a file chunk
type Chunk struct {
	Index    int   `json:"index"`
	Offset   int64 `json:"offset"`
	Size     int64 `json:"size"`
	Uploaded bool  `json:"uploaded"`
}

// TransferManager manages all transfer tasks
type TransferManager struct {
	tasks     map[string]*TransferTask
	mu        sync.RWMutex
	storePath string
}

// NewTransferManager creates a new transfer manager with optional store path
func NewTransferManager(storePath string) *TransferManager {
	tm := &TransferManager{
		tasks:     make(map[string]*TransferTask),
		storePath: storePath,
	}
	if storePath != "" {
		_ = tm.LoadTasks()
	}
	return tm
}

// SaveTasks saves all tasks to the storePath as JSON
func (tm *TransferManager) SaveTasks() error {
	if tm.storePath == "" {
		return nil
	}
	tm.mu.RLock()
	defer tm.mu.RUnlock()
	f, err := os.Create(tm.storePath)
	if err != nil {
		return err
	}
	defer f.Close()
	tasks := make([]*TransferTask, 0, len(tm.tasks))
	for _, t := range tm.tasks {
		tasks = append(tasks, t)
	}
	return json.NewEncoder(f).Encode(tasks)
}

// LoadTasks loads all tasks from the storePath
func (tm *TransferManager) LoadTasks() error {
	if tm.storePath == "" {
		return nil
	}
	f, err := os.Open(tm.storePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()
	var tasks []*TransferTask
	if err := json.NewDecoder(f).Decode(&tasks); err != nil {
		return err
	}
	tm.mu.Lock()
	defer tm.mu.Unlock()
	tm.tasks = make(map[string]*TransferTask)
	for _, t := range tasks {
		tm.tasks[t.ID] = t
	}
	return nil
}

// AddTask adds a new transfer task
func (tm *TransferManager) AddTask(task *TransferTask) {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	tm.tasks[task.ID] = task
	_ = tm.SaveTasks()
}

// GetTask gets a transfer task by ID
func (tm *TransferManager) GetTask(id string) (*TransferTask, bool) {
	tm.mu.RLock()
	defer tm.mu.RUnlock()
	task, exists := tm.tasks[id]
	return task, exists
}

// GetAllTasks returns all transfer tasks
func (tm *TransferManager) GetAllTasks() []*TransferTask {
	tm.mu.RLock()
	defer tm.mu.RUnlock()
	tasks := make([]*TransferTask, 0, len(tm.tasks))
	for _, task := range tm.tasks {
		tasks = append(tasks, task)
	}
	return tasks
}

// RemoveTask removes a transfer task
func (tm *TransferManager) RemoveTask(id string) {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	delete(tm.tasks, id)
	_ = tm.SaveTasks()
}

// UpdateTaskStatus updates the status of a transfer task
func (tm *TransferManager) UpdateTaskStatus(id string, status TransferStatus, uploadDir ...string) {
	if task, exists := tm.GetTask(id); exists {
		task.Mu.Lock()
		defer task.Mu.Unlock()
		task.Status = status
		if status == StatusCompleted || status == StatusFailed || status == StatusCancelled {
			task.EndTime = time.Now()
			// 自动清理分块目录（仅当 uploadDir 提供时）
			if len(uploadDir) > 0 && uploadDir[0] != "" {
				chunkDir := filepath.Join(uploadDir[0], id)
				os.RemoveAll(chunkDir)
			}
		}
		_ = tm.SaveTasks()
	}
}

// UpdateTaskProgress updates the progress of a transfer task
func (tm *TransferManager) UpdateTaskProgress(id string, progress int64, speed float64) {
	if task, exists := tm.GetTask(id); exists {
		task.Mu.Lock()
		defer task.Mu.Unlock()
		task.Progress = progress
		task.Speed = speed
		_ = tm.SaveTasks()
	}
}

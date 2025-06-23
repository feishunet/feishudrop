package types

import (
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
	tasks map[string]*TransferTask
	mu    sync.RWMutex
}

// NewTransferManager creates a new transfer manager
func NewTransferManager() *TransferManager {
	return &TransferManager{
		tasks: make(map[string]*TransferTask),
	}
}

// AddTask adds a new transfer task
func (tm *TransferManager) AddTask(task *TransferTask) {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	tm.tasks[task.ID] = task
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
}

// UpdateTaskStatus updates the status of a transfer task
func (tm *TransferManager) UpdateTaskStatus(id string, status TransferStatus) {
	if task, exists := tm.GetTask(id); exists {
		task.Mu.Lock()
		defer task.Mu.Unlock()
		task.Status = status
		if status == StatusCompleted || status == StatusFailed || status == StatusCancelled {
			task.EndTime = time.Now()
		}
	}
}

// UpdateTaskProgress updates the progress of a transfer task
func (tm *TransferManager) UpdateTaskProgress(id string, progress int64, speed float64) {
	if task, exists := tm.GetTask(id); exists {
		task.Mu.Lock()
		defer task.Mu.Unlock()
		task.Progress = progress
		task.Speed = speed
	}
}

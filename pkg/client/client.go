package client

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"sort"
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

// SpeedRecord 速度记录用于滑动窗口计算
type SpeedRecord struct {
	Timestamp time.Time
	Bytes     int64
}

// ProgressInfo 进度信息结构体
type ProgressInfo struct {
	TaskID         string        `json:"task_id"`
	FileName       string        `json:"file_name"`
	FileSize       int64         `json:"file_size"`
	Progress       int64         `json:"progress"`
	Percentage     float64       `json:"percentage"`
	Speed          float64       `json:"speed"`         // bytes per second (instantaneous)
	AverageSpeed   float64       `json:"average_speed"` // bytes per second (overall average)
	ETA            time.Duration `json:"eta"`           // estimated time arrival
	ChunksTotal    int           `json:"chunks_total"`
	ChunksUploaded int           `json:"chunks_uploaded"`
	ElapsedTime    time.Duration `json:"elapsed_time"`
	SpeedHistory   []float64     `json:"speed_history"`  // last 10 speed measurements
	RemainingTime  time.Duration `json:"remaining_time"` // remaining time based on current speed
}

// ProgressCallback 进度回调函数类型
type ProgressCallback func(info ProgressInfo)

// TaskFilter 任务过滤器
type TaskFilter struct {
	Status    *types.TransferStatus `json:"status,omitempty"`     // 按状态过滤
	ServerIP  string                `json:"server_ip,omitempty"`  // 按服务器IP过滤
	StartTime *time.Time            `json:"start_time,omitempty"` // 开始时间过滤（之后）
	EndTime   *time.Time            `json:"end_time,omitempty"`   // 结束时间过滤（之前）
	FileName  string                `json:"file_name,omitempty"`  // 按文件名过滤（模糊匹配）
}

// TaskSortBy 任务排序方式
type TaskSortBy string

const (
	SortByStartTime TaskSortBy = "start_time" // 按开始时间排序
	SortByEndTime   TaskSortBy = "end_time"   // 按结束时间排序
	SortByFileSize  TaskSortBy = "file_size"  // 按文件大小排序
	SortByFileName  TaskSortBy = "file_name"  // 按文件名排序
	SortByProgress  TaskSortBy = "progress"   // 按进度排序
	SortByStatus    TaskSortBy = "status"     // 按状态排序
)

// TaskSortOrder 排序顺序
type TaskSortOrder string

const (
	SortAsc  TaskSortOrder = "asc"  // 升序
	SortDesc TaskSortOrder = "desc" // 降序
)

// TaskListOptions 获取任务列表的选项
type TaskListOptions struct {
	Filter    *TaskFilter   `json:"filter,omitempty"`     // 过滤条件
	SortBy    TaskSortBy    `json:"sort_by,omitempty"`    // 排序字段
	SortOrder TaskSortOrder `json:"sort_order,omitempty"` // 排序顺序
	Limit     int           `json:"limit,omitempty"`      // 限制返回数量
	Offset    int           `json:"offset,omitempty"`     // 偏移量
}

// TaskContext 任务上下文，包含任务级别的控制
type TaskContext struct {
	mu           sync.RWMutex
	pauseChannel chan struct{}
	cancelFunc   context.CancelFunc
	isPaused     bool
}

// Client represents a file transfer client
type Client struct {
	httpClient       *http.Client
	taskStorePath    string
	rotator          rotate.Rotator
	progressCallback ProgressCallback         // 进度回调
	progressMu       sync.RWMutex             // 保护进度回调的读写锁
	speedRecords     map[string][]SpeedRecord // 每个任务的速度记录
	speedMu          sync.RWMutex             // 保护速度记录的读写锁

	// 任务级别的暂停控制
	taskContexts   map[string]*TaskContext // 每个任务的上下文
	taskContextsMu sync.RWMutex            // 保护任务上下文映射的读写锁
}

var (
	localTasks []*types.TransferTask
	storeMu    sync.Mutex
)

// SetProgressCallback 设置进度回调函数
func (c *Client) SetProgressCallback(callback ProgressCallback) {
	c.progressMu.Lock()
	defer c.progressMu.Unlock()
	c.progressCallback = callback
}

// getProgressCallback 安全获取进度回调函数
func (c *Client) getProgressCallback() ProgressCallback {
	c.progressMu.RLock()
	defer c.progressMu.RUnlock()
	return c.progressCallback
}

// addSpeedRecord 添加速度记录
func (c *Client) addSpeedRecord(taskID string, progress int64) {
	c.speedMu.Lock()
	defer c.speedMu.Unlock()

	now := time.Now()
	record := SpeedRecord{
		Timestamp: now,
		Bytes:     progress,
	}

	records := c.speedRecords[taskID]
	records = append(records, record)

	// 保持最近30秒的记录用于速度计算
	cutoff := now.Add(-30 * time.Second)
	var filtered []SpeedRecord
	for _, r := range records {
		if r.Timestamp.After(cutoff) {
			filtered = append(filtered, r)
		}
	}

	c.speedRecords[taskID] = filtered
}

// calculateInstantaneousSpeed 计算瞬时速度（基于最近几个数据点）
func (c *Client) calculateInstantaneousSpeed(taskID string) float64 {
	c.speedMu.RLock()
	defer c.speedMu.RUnlock()

	records := c.speedRecords[taskID]
	if len(records) < 2 {
		return 0
	}

	// 使用最近5秒的数据计算瞬时速度
	now := time.Now()
	cutoff := now.Add(-5 * time.Second)

	var validRecords []SpeedRecord
	for _, r := range records {
		if r.Timestamp.After(cutoff) {
			validRecords = append(validRecords, r)
		}
	}

	if len(validRecords) < 2 {
		// 如果5秒内记录不足，使用最近2个记录
		if len(records) >= 2 {
			start := records[len(records)-2]
			end := records[len(records)-1]
			duration := end.Timestamp.Sub(start.Timestamp).Seconds()
			if duration > 0 {
				return float64(end.Bytes-start.Bytes) / duration
			}
		}
		return 0
	}

	// 使用线性回归计算速度趋势
	first := validRecords[0]
	last := validRecords[len(validRecords)-1]
	duration := last.Timestamp.Sub(first.Timestamp).Seconds()

	if duration > 0 {
		return float64(last.Bytes-first.Bytes) / duration
	}

	return 0
}

// calculateAverageSpeed 计算平均速度
func (c *Client) calculateAverageSpeed(taskID string, startTime time.Time, currentProgress int64) float64 {
	elapsed := time.Since(startTime).Seconds()
	if elapsed > 0 && currentProgress > 0 {
		return float64(currentProgress) / elapsed
	}
	return 0
}

// getSpeedHistory 获取速度历史（最近10次测量）
func (c *Client) getSpeedHistory(taskID string) []float64 {
	c.speedMu.RLock()
	defer c.speedMu.RUnlock()

	records := c.speedRecords[taskID]
	if len(records) < 2 {
		return []float64{}
	}

	var history []float64
	maxHistory := 10

	// 每3个记录计算一次速度，避免过于频繁
	step := len(records) / maxHistory
	if step < 3 {
		step = 3
	}

	for i := step; i < len(records); i += step {
		if len(history) >= maxHistory {
			break
		}

		start := records[i-step]
		end := records[i]
		duration := end.Timestamp.Sub(start.Timestamp).Seconds()

		if duration > 0 {
			speed := float64(end.Bytes-start.Bytes) / duration
			history = append(history, speed)
		}
	}

	return history
}

// cleanupSpeedRecords 清理指定任务的速度记录
func (c *Client) cleanupSpeedRecords(taskID string) {
	c.speedMu.Lock()
	defer c.speedMu.Unlock()
	delete(c.speedRecords, taskID)
}

// createTaskContext 为任务创建上下文和暂停控制
func (c *Client) createTaskContext(taskID string) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())

	taskCtx := &TaskContext{
		pauseChannel: make(chan struct{}),
		cancelFunc:   cancel,
		isPaused:     false,
	}

	c.taskContextsMu.Lock()
	c.taskContexts[taskID] = taskCtx
	c.taskContextsMu.Unlock()

	return ctx, cancel

}

// cleanupTaskContext 清理任务的上下文和暂停控制
func (c *Client) cleanupTaskContext(taskID string) {
	c.taskContextsMu.Lock()
	defer c.taskContextsMu.Unlock()

	if taskCtx, exists := c.taskContexts[taskID]; exists {
		taskCtx.mu.Lock()
		if taskCtx.pauseChannel != nil {
			close(taskCtx.pauseChannel)
		}
		taskCtx.cancelFunc()
		taskCtx.mu.Unlock()

		delete(c.taskContexts, taskID)
	}
}

// PauseUpload 暂停正在进行的上传任务（任务级别锁定）
func (c *Client) PauseUpload(taskID string) error {
	// 首先获取任务上下文
	c.taskContextsMu.RLock()
	taskCtx, exists := c.taskContexts[taskID]
	c.taskContextsMu.RUnlock()

	if !exists {
		return fmt.Errorf("task %s context not found", taskID)
	}

	// 使用任务级别的锁
	taskCtx.mu.Lock()
	defer taskCtx.mu.Unlock()

	if taskCtx.isPaused {
		return fmt.Errorf("task %s is already paused", taskID)
	}

	// 更新本地任务状态
	storeMu.Lock()
	var targetTask *types.TransferTask
	for _, task := range localTasks {
		if task.ID == taskID {
			if task.Status == types.StatusUploading {
				task.Status = types.StatusPaused
				targetTask = task
				task.LastActiveTime = time.Now()
				break
			}
		}
	}
	storeMu.Unlock()

	if targetTask == nil {
		return fmt.Errorf("task %s not found or not in uploading state", taskID)
	}

	taskCtx.isPaused = true
	taskCtx.cancelFunc() // 取消上下文，停止上传

	logrus.Infof("Task %s paused", taskID)
	return nil
}

// ResumeUploadByID 根据任务ID恢复上传（任务级别操作）
func (c *Client) ResumeUploadByID(serverAddr, taskID string) error {
	storeMu.Lock()
	var targetTask *types.TransferTask
	for _, task := range localTasks {
		if task.ID == taskID && task.Status == types.StatusPaused {
			task.Status = types.StatusUploading
			targetTask = task
			break
		}
	}
	storeMu.Unlock()

	if targetTask == nil {
		return fmt.Errorf("task %s not found or not paused", taskID)
	}

	// 重新创建任务上下文
	ctx, cancel := c.createTaskContext(taskID)
	defer cancel()

	return c.resumeTaskUpload(ctx, serverAddr, targetTask)
}

// checkTaskPaused 检查任务是否被暂停（任务级别检查）
func (c *Client) checkTaskPaused(taskID string) bool {
	c.taskContextsMu.RLock()
	taskCtx, exists := c.taskContexts[taskID]
	c.taskContextsMu.RUnlock()

	if !exists {
		return false
	}

	taskCtx.mu.RLock()
	defer taskCtx.mu.RUnlock()
	return taskCtx.isPaused
}

// reportProgress 报告进度信息
func (c *Client) reportProgress(task *types.TransferTask, startTime time.Time) {
	callback := c.getProgressCallback()
	if callback == nil {
		return
	}

	// 添加速度记录
	c.addSpeedRecord(task.ID, task.Progress)

	// 计算已上传的分块数量
	chunksUploaded := 0
	for _, chunk := range task.Chunks {
		if chunk.Uploaded {
			chunksUploaded++
		}
	}

	// 计算百分比
	var percentage float64
	if task.FileSize > 0 {
		percentage = float64(task.Progress) / float64(task.FileSize) * 100
	}

	// 计算传输速度
	elapsed := time.Since(startTime)
	instantSpeed := c.calculateInstantaneousSpeed(task.ID)
	averageSpeed := c.calculateAverageSpeed(task.ID, startTime, task.Progress)
	speedHistory := c.getSpeedHistory(task.ID)

	// 计算预计剩余时间 - 使用瞬时速度优先，平均速度作为备选
	var eta, remainingTime time.Duration
	if task.Progress > 0 && task.FileSize > task.Progress {
		remaining := task.FileSize - task.Progress

		// 优先使用瞬时速度
		if instantSpeed > 0 {
			remainingTime = time.Duration(float64(remaining)/instantSpeed) * time.Second
		} else if averageSpeed > 0 {
			remainingTime = time.Duration(float64(remaining)/averageSpeed) * time.Second
		}

		// ETA 使用平均速度计算（更稳定）
		if averageSpeed > 0 {
			eta = time.Duration(float64(remaining)/averageSpeed) * time.Second
		}
	}

	info := ProgressInfo{
		TaskID:         task.ID,
		FileName:       task.FileName,
		FileSize:       task.FileSize,
		Progress:       task.Progress,
		Percentage:     percentage,
		Speed:          instantSpeed,
		AverageSpeed:   averageSpeed,
		ETA:            eta,
		ChunksTotal:    len(task.Chunks),
		ChunksUploaded: chunksUploaded,
		ElapsedTime:    elapsed,
		SpeedHistory:   speedHistory,
		RemainingTime:  remainingTime,
	}

	// 异步调用回调函数，避免阻塞上传过程
	go callback(info)
}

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
		speedRecords:  make(map[string][]SpeedRecord),
		taskContexts:  make(map[string]*TaskContext),
	}

	// 初始化轮转管理器
	if taskStorePath != "" {
		client.rotator = rotate.NewDefaultRotator(taskStorePath)
	}
	// 加载本地任务，旧任务传输中状态切换为暂停
	client.LoadLocalTasks()
	for _, item := range localTasks {
		// if item.Status != types.StatusCompleted {
		// 	item.LastActiveTime = time.Now()
		// }
		if item.Status == types.StatusUploading {
			item.Status = types.StatusPaused
			item.LastActiveTime = time.Now()
		}
	}
	client.SaveLocalTasks()
	return client
}

// NewClientWithRotate creates a new file transfer client with custom rotation settings
func NewClientWithRotate(taskStorePath string, maxSize, maxBackups, maxAge int, compress bool) *Client {
	client := &Client{
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
		taskStorePath: taskStorePath,
		speedRecords:  make(map[string][]SpeedRecord),
		taskContexts:  make(map[string]*TaskContext),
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
	return c.UploadFileWithContext(context.Background(), serverAddr, filePath, relativePath)
}

// UploadFileWithContext uploads a file to the server with context support for cancellation
func (c *Client) UploadFileWithContext(ctx context.Context, serverAddr, filePath, relativePath string) error {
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
		ID:             taskID,
		FileName:       fileName,
		FilePath:       filePath,
		FileSize:       fileSize,
		Status:         types.StatusUploading,
		Progress:       0,
		Speed:          0,
		StartTime:      time.Now(),
		FileHash:       fileHash,
		ServerIP:       extractServerIP(serverAddr), // 记录服务器IP
		LastActiveTime: time.Now(),
		RelativePath:   relativePath, // 新增
	}

	// 记录开始时间用于进度追踪
	startTime := time.Now()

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

	// 初始进度报告
	c.reportProgress(task, startTime)

	// 使用协程并发上传分块，支持暂停检查
	var wg sync.WaitGroup
	numWorkers := 4 // 并发上传的协程数量
	jobs := make(chan int, numChunks)

	// 创建任务上下文
	taskCtx, cancel := c.createTaskContext(taskID)
	defer func() {
		cancel()
		c.cleanupTaskContext(taskID)
	}()

	for i := 0; i < numWorkers; i++ {
		wg.Add(1)
		go c.chunkUploadWorkerWithContext(taskCtx, serverAddr, task, &wg, jobs, fileMTime, filePath, startTime)
	}

	for i := 0; i < numChunks; i++ {
		select {
		case <-taskCtx.Done():
			// 任务被取消或暂停
			close(jobs)
			wg.Wait()
			return taskCtx.Err()
		case jobs <- i:
		}
	}
	close(jobs)

	wg.Wait()

	// 检查任务是否被暂停
	if c.checkTaskPaused(taskID) {
		c.reportProgress(task, startTime)
		c.SaveLocalTasks()
		return fmt.Errorf("task %s was paused", taskID)
	}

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

	// 最终进度报告
	c.reportProgress(task, startTime)

	// 清理速度记录
	c.cleanupSpeedRecords(task.ID)

	// 保存任务记录
	c.SaveLocalTasks()

	// 清理过期的成功任务记录（保留最近30天）
	c.cleanupOldTasks()

	return nil
}

// UploadDirectory 递归上传目录下所有文件，保留相对路径
func (c *Client) UploadDirectory(serverAddr, dirPath string) error {
	return c.UploadDirectoryWithContext(context.Background(), serverAddr, dirPath)
}

// UploadDirectoryWithContext 递归上传目录下所有文件，支持上下文取消
func (c *Client) UploadDirectoryWithContext(ctx context.Context, serverAddr, dirPath string) error {
	var filePaths []string

	// 收集所有文件路径
	err := filepath.Walk(dirPath, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() {
			filePaths = append(filePaths, path)
		}
		return nil
	})

	if err != nil {
		return err
	}

	// 使用信号量控制并发数
	const maxConcurrency = 3
	semaphore := make(chan struct{}, maxConcurrency)

	var wg sync.WaitGroup
	var uploadErrors []error
	var mu sync.Mutex

	for _, path := range filePaths {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		relPath, err := filepath.Rel(dirPath, path)
		if err != nil {
			return err
		}

		wg.Add(1)
		go func(filePath, relativePath string) {
			defer wg.Done()

			// 获取信号量
			semaphore <- struct{}{}
			defer func() { <-semaphore }()

			if uploadErr := c.UploadFileWithContext(ctx, serverAddr, filePath, relativePath); uploadErr != nil {
				mu.Lock()
				uploadErrors = append(uploadErrors, fmt.Errorf("failed to upload %s: %w", relativePath, uploadErr))
				mu.Unlock()
			}
		}(path, relPath)
	}

	// 等待所有上传完成
	wg.Wait()

	// 检查是否有上传错误
	mu.Lock()
	defer mu.Unlock()
	if len(uploadErrors) > 0 {
		return fmt.Errorf("directory upload completed with %d errors: %v", len(uploadErrors), uploadErrors[0])
	}

	return nil
}

// PauseDirectoryUpload 暂停目录上传中的所有任务
func (c *Client) PauseDirectoryUpload(dirPath string) error {
	var pausedTasks []string

	for _, task := range localTasks {
		if task.Status == types.StatusUploading && strings.Contains(task.FileName, dirPath) {
			if err := c.PauseUpload(task.ID); err == nil {
				pausedTasks = append(pausedTasks, task.ID)
			}
		}
	}

	if len(pausedTasks) > 0 {
		logrus.Infof("Paused %d tasks for directory %s: %v", len(pausedTasks), dirPath, pausedTasks)
		return nil
	}

	return fmt.Errorf("no active upload tasks found for directory %s", dirPath)
}

// ResumeDirectoryUpload 恢复目录上传中的所有暂停任务
func (c *Client) ResumeDirectoryUpload(serverAddr, dirPath string) error {
	var resumedTasks []string

	for _, task := range localTasks {
		if task.Status == types.StatusPaused && strings.Contains(task.FileName, dirPath) {
			if err := c.ResumeUploadByID(serverAddr, task.ID); err == nil {
				resumedTasks = append(resumedTasks, task.ID)
			}
		}
	}

	if len(resumedTasks) > 0 {
		logrus.Infof("Resumed %d tasks for directory %s: %v", len(resumedTasks), dirPath, resumedTasks)
		return nil
	}

	return fmt.Errorf("no paused upload tasks found for directory %s", dirPath)
}

// chunkUploadWorkerWithContext 是一个支持上下文的并发上传分块工作协程
func (c *Client) chunkUploadWorkerWithContext(ctx context.Context, serverAddr string, task *types.TransferTask, wg *sync.WaitGroup, jobs <-chan int, fileMTime time.Time, filePath string, startTime time.Time) {
	defer wg.Done()

	file, err := os.Open(filePath)
	if err != nil {
		logrus.Errorf("Failed to open file for worker: %v", err)
		return
	}
	defer file.Close()

	for chunkIndex := range jobs {
		select {
		case <-ctx.Done():
			// 上下文取消，退出工作器
			return
		default:
		}

		// 检查任务是否被暂停
		if c.checkTaskPaused(task.ID) {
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
				select {
				case <-ctx.Done():
					return
				default:
				}
				uploadErr = c.uploadChunk(serverAddr, task.ID, chunkIndex, file, offset, chunkSize, 0)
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

			// 报告进度
			c.reportProgress(task, startTime)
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
			select {
			case <-ctx.Done():
				return
			default:
			}
			uploadErr = c.uploadChunk(serverAddr, task.ID, chunkIndex, file, offset, chunkSize, 0)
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
		now := time.Now()
		task.LastActiveTime = now
		task.Progress += int64(chunkSize)
		storeMu.Unlock()

		// 每次成功上传分块后报告进度
		c.reportProgress(task, startTime)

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
func (c *Client) uploadChunk(serverAddr, taskID string, chunkIndex int, file *os.File, offset int64, chunkSize int, times int) error {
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
		//切片传输失败重试添加
		if times < 3 {
			return c.uploadChunk(serverAddr, taskID, chunkIndex, file, offset, chunkSize, times+1)
		}
		logrus.Errorf("Failed to send chunk %d request: %v", chunkIndex, err)
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		//切片传输失败重试添加
		if times < 3 && resp.StatusCode != 404 {
			return c.uploadChunk(serverAddr, taskID, chunkIndex, file, offset, chunkSize, times+1)
		}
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
	storeMu.Lock()
	var oldState types.TransferStatus
	var targetTask *types.TransferTask
	for _, task := range localTasks {
		if task.ID == taskID {
			if task.Status != types.StatusPaused && task.Status != types.StatusFailed {
				return fmt.Errorf("此任务无需重新传输")
			}
			oldState = task.Status
			task.Status = types.StatusUploading
			task.Speed = 0
			// task.LastActiveTime = time.Now()
			targetTask = task
			break
		}
	}
	if targetTask == nil {
		println(len(localTasks))
		return fmt.Errorf("task not found")
	}
	fileInfo, err := os.Stat(targetTask.FilePath)
	if err != nil {
		for _, tasks := range localTasks {
			if tasks.ID == taskID {
				tasks.Status = oldState
				break
			}
		}
		return err
	}
	storeMu.Unlock()
	numChunks := len(targetTask.Chunks)
	// 使用协程并发上传分块，支持暂停检查
	var wg sync.WaitGroup
	numWorkers := 4 // 并发上传的协程数量
	jobs := make(chan int, numChunks)
	// taskCtx := context.Background()
	taskCtx, cancel := c.createTaskContext(taskID)
	defer cancel()

	startTime := time.Now()
	for i := 0; i < numWorkers; i++ {
		wg.Add(1)
		go c.chunkUploadWorkerWithContext(taskCtx, serverAddr, targetTask, &wg, jobs, fileInfo.ModTime(), targetTask.FilePath, startTime)
	}

	for i := 0; i < numChunks; i++ {
		select {
		case <-taskCtx.Done():
			// 任务被取消或暂停
			close(jobs)
			wg.Wait()
			return taskCtx.Err()
		case jobs <- i:
		}
	}
	close(jobs)

	wg.Wait()

	// 检查任务是否被暂停
	if c.checkTaskPaused(taskID) {
		c.reportProgress(targetTask, startTime)
		c.SaveLocalTasks()
		return fmt.Errorf("task %s was paused", taskID)
	}

	// 检查所有分块是否上传成功
	allChunksUploaded := true
	for _, chunk := range targetTask.Chunks {
		if !chunk.Uploaded {
			allChunksUploaded = false
			break
		}
	}

	if allChunksUploaded {
		targetTask.Status = types.StatusCompleted
		targetTask.EndTime = time.Now()
		logrus.Infof("All chunks uploaded successfully!")
	} else {
		targetTask.Status = types.StatusFailed
		targetTask.EndTime = time.Now()
		logrus.Errorf("Some chunks failed to upload")
	}

	// 最终进度报告
	c.reportProgress(targetTask, startTime)

	// 清理速度记录
	c.cleanupSpeedRecords(targetTask.ID)

	// 保存任务记录
	c.SaveLocalTasks()

	// 清理过期的成功任务记录（保留最近30天）
	c.cleanupOldTasks()

	return nil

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
	for index, item := range localTasks {
		if item.ID == taskID {
			localTasks = append(localTasks[:index], localTasks[index+1:]...)

			// 保存任务记录
			c.SaveLocalTasks()

			// 清理过期的成功任务记录（保留最近30天）
			c.cleanupOldTasks()
			break
		}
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
	return c.resumeTaskUpload(context.Background(), serverAddr, task)
}

// resumeTaskUpload 实际的任务恢复上传逻辑
func (c *Client) resumeTaskUpload(ctx context.Context, serverAddr string, task *types.TransferTask) error {
	file, err := os.Open(task.FileName)
	if err != nil {
		return fmt.Errorf("failed to open file: %w", err)
	}
	defer file.Close()

	// 记录开始时间用于进度追踪
	startTime := time.Now()

	// 初始进度报告
	c.reportProgress(task, startTime)

	numChunks := len(task.Chunks)
	for i := 0; i < numChunks; i++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		// 检查本地状态
		if c.checkTaskPaused(task.ID) {
			logrus.Infof("Task %s paused locally", task.ID)
			return nil
		}
		if task.Chunks[i].Uploaded {
			continue // 跳过已上传分块
		}
		offset := task.Chunks[i].Offset
		chunkSize := int(task.Chunks[i].Size)
		logrus.Infof("Resuming upload chunk %d/%d (offset: %d, size: %d)", i+1, numChunks, offset, chunkSize)
		if err := c.uploadChunk(serverAddr, task.ID, i, file, offset, chunkSize, 0); err != nil {
			task.Status = types.StatusFailed
			c.reportProgress(task, startTime) // 报告错误状态
			return fmt.Errorf("failed to upload chunk %d: %w", i, err)
		}
		// 标记分块已上传
		task.Chunks[i].Uploaded = true
		task.Progress += int64(chunkSize)

		// 每次成功上传分块后报告进度
		c.reportProgress(task, startTime)
	}
	task.Status = types.StatusCompleted

	// 最终进度报告
	c.reportProgress(task, startTime)

	// 清理速度记录
	c.cleanupSpeedRecords(task.ID)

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

func (c *Client) checkTaskReLoad() {
	if len(localTasks) != 0 {
		return
	}
	c.LoadLocalTasks()
}

var LastGetTime time.Time
var LastGetList []types.TransferTask

// GetLocalTasks 获取本地任务列表
func (c *Client) GetLocalTasks(options *TaskListOptions) []*types.TransferTask {
	storeMu.Lock()
	defer storeMu.Unlock()
	c.checkTaskReLoad()
	// 复制任务列表避免并发问题
	tasks := make([]*types.TransferTask, len(localTasks))
	copy(tasks, localTasks)

	// 应用过滤器
	if options != nil && options.Filter != nil {
		tasks = c.filterTasks(tasks, options.Filter)
	}

	// 应用排序
	if options != nil && options.SortBy != "" {
		c.sortTasks(tasks, options.SortBy, options.SortOrder)
	}

	// 应用分页
	if options != nil && (options.Limit > 0 || options.Offset > 0) {
		tasks = c.paginateTasks(tasks, options.Offset, options.Limit)
	}
	if !LastGetTime.IsZero() {
		now := time.Now()
		for _, task := range tasks {
			for _, item := range LastGetList {
				if item.ID == task.ID {
					if task.Status == types.StatusUploading {
						add := task.Progress - item.Progress
						// println(fmt.Sprintf("old progress:%d,now process:%d", item.Progress, task.Progress))
						task.Speed = float64(add) / float64(now.Sub(LastGetTime).Milliseconds()) * 1000
						// println("task speed:", task.Speed)
					} else {
						task.Speed = 0
					}
				}
			}
		}
		LastGetTime = now
	} else {
		LastGetTime = time.Now()
	}
	var list []types.TransferTask
	for _, item := range tasks {
		list = append(list, *item)
	}
	LastGetList = list
	reverse(tasks)
	return tasks
}

// 倒序排列以将最新的放到最前
func reverse[T any](s []T) {
	for i, j := 0, len(s)-1; i < j; i, j = i+1, j-1 {
		s[i], s[j] = s[j], s[i]
	}
}

// GetLocalTasksCount 获取本地任务总数量
func (c *Client) GetLocalTasksCount(filter *TaskFilter) int {
	storeMu.Lock()
	defer storeMu.Unlock()
	c.checkTaskReLoad()
	if filter == nil {
		return len(localTasks)
	}

	tasks := make([]*types.TransferTask, len(localTasks))
	copy(tasks, localTasks)
	filtered := c.filterTasks(tasks, filter)
	return len(filtered)
}

// GetLocalTaskByID 根据ID获取本地任务
func (c *Client) GetLocalTaskByID(taskID string) *types.TransferTask {
	storeMu.Lock()
	defer storeMu.Unlock()

	for _, task := range localTasks {
		if task.ID == taskID {
			// 返回任务的副本，避免外部修改
			taskCopy := *task
			return &taskCopy
		}
	}
	return nil
}

// GetTasksWithServerSync 获取本地和服务器任务的合并列表
func (c *Client) GetTasksWithServerSync(serverAddr string, options *TaskListOptions) ([]*types.TransferTask, error) {
	// 获取本地任务
	localTasks := c.GetLocalTasks(options)

	// 获取服务器任务
	serverTasks, err := c.GetTasks(serverAddr)
	if err != nil {
		// 如果服务器连接失败，只返回本地任务
		logrus.Warnf("Failed to get server tasks: %v, returning local tasks only", err)
		return localTasks, nil
	}

	// 合并任务列表，避免重复
	taskMap := make(map[string]*types.TransferTask)

	// 先添加本地任务
	for _, task := range localTasks {
		taskMap[task.ID] = task
	}

	// 添加服务器任务，优先使用服务器的状态
	for _, task := range serverTasks {
		if existing, exists := taskMap[task.ID]; exists {
			// 如果本地任务存在，合并信息
			merged := c.mergeTaskInfo(existing, task)
			taskMap[task.ID] = merged
		} else {
			taskMap[task.ID] = task
		}
	}

	// 转换为切片
	result := make([]*types.TransferTask, 0, len(taskMap))
	for _, task := range taskMap {
		result = append(result, task)
	}

	// 重新应用排序和分页
	if options != nil && options.SortBy != "" {
		c.sortTasks(result, options.SortBy, options.SortOrder)
	}

	if options != nil && (options.Limit > 0 || options.Offset > 0) {
		result = c.paginateTasks(result, options.Offset, options.Limit)
	}

	return result, nil
}

// filterTasks 过滤任务列表
func (c *Client) filterTasks(tasks []*types.TransferTask, filter *TaskFilter) []*types.TransferTask {
	if filter == nil {
		return tasks
	}

	var filtered []*types.TransferTask
	for _, task := range tasks {
		if c.matchesFilter(task, filter) {
			filtered = append(filtered, task)
		}
	}
	return filtered
}

// matchesFilter 检查任务是否匹配过滤条件
func (c *Client) matchesFilter(task *types.TransferTask, filter *TaskFilter) bool {
	// 状态过滤
	if filter.Status != nil && task.Status != *filter.Status {
		return false
	}

	// 服务器IP过滤
	if filter.ServerIP != "" && task.ServerIP != filter.ServerIP {
		return false
	}

	// 开始时间过滤（任务开始时间在指定时间之后）
	if filter.StartTime != nil && task.StartTime.Before(*filter.StartTime) {
		return false
	}

	// 结束时间过滤（任务开始时间在指定时间之前）
	if filter.EndTime != nil && task.StartTime.After(*filter.EndTime) {
		return false
	}

	// 文件名过滤（模糊匹配）
	if filter.FileName != "" && !strings.Contains(strings.ToLower(task.FileName), strings.ToLower(filter.FileName)) {
		return false
	}

	return true
}

// sortTasks 对任务列表进行排序
func (c *Client) sortTasks(tasks []*types.TransferTask, sortBy TaskSortBy, order TaskSortOrder) {
	if sortBy == "" {
		sortBy = SortByStartTime // 默认按开始时间排序
	}
	if order == "" {
		order = SortDesc // 默认降序
	}

	sort.Slice(tasks, func(i, j int) bool {
		var less bool
		switch sortBy {
		case SortByStartTime:
			less = tasks[i].StartTime.Before(tasks[j].StartTime)
		case SortByEndTime:
			less = tasks[i].EndTime.Before(tasks[j].EndTime)
		case SortByFileSize:
			less = tasks[i].FileSize < tasks[j].FileSize
		case SortByFileName:
			less = strings.ToLower(tasks[i].FileName) < strings.ToLower(tasks[j].FileName)
		case SortByProgress:
			less = tasks[i].Progress < tasks[j].Progress
		case SortByStatus:
			less = string(tasks[i].Status) < string(tasks[j].Status)
		default:
			less = tasks[i].StartTime.Before(tasks[j].StartTime)
		}

		if order == SortDesc {
			return !less
		}
		return less
	})
}

// paginateTasks 对任务列表进行分页
func (c *Client) paginateTasks(tasks []*types.TransferTask, offset, limit int) []*types.TransferTask {
	if offset < 0 {
		offset = 0
	}

	if offset >= len(tasks) {
		return []*types.TransferTask{}
	}

	end := len(tasks)
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}

	return tasks[offset:end]
}

// mergeTaskInfo 合并本地和服务器任务信息
func (c *Client) mergeTaskInfo(local, server *types.TransferTask) *types.TransferTask {
	// 创建合并后的任务副本
	merged := *local

	// 服务器状态优先，除非本地状态更新
	if server.Status == types.StatusCompleted || server.Status == types.StatusFailed {
		merged.Status = server.Status
		merged.EndTime = server.EndTime
	}

	// 使用服务器的进度如果更新
	if server.Progress > local.Progress {
		merged.Progress = server.Progress
	}

	// 合并分块信息
	if len(server.Chunks) > 0 {
		merged.Chunks = server.Chunks
	}

	// 保留本地的客户端特有信息（如速度记录）
	merged.ClientIP = local.ClientIP

	return &merged
}

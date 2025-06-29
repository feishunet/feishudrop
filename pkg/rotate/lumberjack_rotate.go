package rotate

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"gitlab.feishuwg.com/feishu/feishudrop/pkg/types"

	"github.com/sirupsen/logrus"
	"gopkg.in/natefinch/lumberjack.v2"
)

// LumberjackRotateConfig 使用lumberjack的轮转配置
type LumberjackRotateConfig struct {
	// 文件路径
	FilePath string
	// 最大文件大小（MB）
	MaxSize int
	// 保留的备份文件数量
	MaxBackups int
	// 保留天数
	MaxAge int
	// 是否压缩备份文件
	Compress bool
	// 记录保留天数（0表示不按时间清理）
	RetentionDays int
}

// LumberjackRotateManager 使用lumberjack的轮转管理器
type LumberjackRotateManager struct {
	config *LumberjackRotateConfig
	mu     sync.RWMutex
	writer *lumberjack.Logger
}

// NewLumberjackRotateManager 创建新的lumberjack轮转管理器
func NewLumberjackRotateManager(config *LumberjackRotateConfig) *LumberjackRotateManager {
	if config.MaxSize <= 0 {
		config.MaxSize = 10 // 默认10MB
	}
	if config.MaxBackups <= 0 {
		config.MaxBackups = 5 // 默认保留5个备份
	}
	if config.MaxAge <= 0 {
		config.MaxAge = 30 // 默认保留30天
	}

	// 确保目录存在
	dir := filepath.Dir(config.FilePath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		logrus.Errorf("Failed to create directory %s: %v", dir, err)
	}

	writer := &lumberjack.Logger{
		Filename:   config.FilePath,
		MaxSize:    config.MaxSize,
		MaxBackups: config.MaxBackups,
		MaxAge:     config.MaxAge,
		Compress:   config.Compress,
	}

	return &LumberjackRotateManager{
		config: config,
		writer: writer,
	}
}

// LoadTasks 加载所有任务记录
func (rm *LumberjackRotateManager) LoadTasks() ([]*types.TransferTask, error) {
	rm.mu.RLock()
	defer rm.mu.RUnlock()

	var allTasks []*types.TransferTask

	// 加载当前文件
	if tasks, err := rm.loadTasksFromFile(rm.config.FilePath); err == nil {
		allTasks = append(allTasks, tasks...)
	}

	// 加载备份文件
	backupFiles := rm.getBackupFiles()
	for _, backupFile := range backupFiles {
		if tasks, err := rm.loadTasksFromFile(backupFile); err == nil {
			allTasks = append(allTasks, tasks...)
		}
	}

	// 按开始时间排序（最新的在前）
	sort.Slice(allTasks, func(i, j int) bool {
		return allTasks[i].StartTime.After(allTasks[j].StartTime)
	})

	return allTasks, nil
}

// loadTasksFromFile 从指定文件加载任务
func (rm *LumberjackRotateManager) loadTasksFromFile(filePath string) ([]*types.TransferTask, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var tasks []*types.TransferTask
	if err := json.Unmarshal(data, &tasks); err != nil {
		return nil, err
	}

	return tasks, nil
}

// SaveTasks 保存任务记录，自动处理轮转
func (rm *LumberjackRotateManager) SaveTasks(tasks []*types.TransferTask) error {
	rm.mu.Lock()
	defer rm.mu.Unlock()

	// 清理过期记录
	tasks = rm.cleanupExpiredTasks(tasks)

	// 序列化任务数据
	data, err := json.MarshalIndent(tasks, "", "  ")
	if err != nil {
		return err
	}

	// 直接写入文件，覆盖内容
	// 注意：lumberjack的Write方法是追加模式，不适合我们的用例
	// 我们需要直接使用os.WriteFile来覆盖文件内容
	err = os.WriteFile(rm.config.FilePath, data, 0644)
	if err != nil {
		return err
	}

	return nil
}

// cleanupExpiredTasks 清理过期的任务记录
func (rm *LumberjackRotateManager) cleanupExpiredTasks(tasks []*types.TransferTask) []*types.TransferTask {
	if rm.config.RetentionDays <= 0 {
		return tasks
	}

	cutoffTime := time.Now().AddDate(0, 0, -rm.config.RetentionDays)
	var filteredTasks []*types.TransferTask

	for _, task := range tasks {
		// 保留未完成的任务
		if task.Status != types.StatusCompleted && task.Status != types.StatusFailed && task.Status != types.StatusCancelled {
			filteredTasks = append(filteredTasks, task)
			continue
		}

		// 检查完成时间
		if task.EndTime.After(cutoffTime) {
			filteredTasks = append(filteredTasks, task)
		}
	}

	if len(filteredTasks) < len(tasks) {
		logrus.Infof("Cleaned up %d expired task records", len(tasks)-len(filteredTasks))
	}

	return filteredTasks
}

// getBackupFiles 获取备份文件列表
func (rm *LumberjackRotateManager) getBackupFiles() []string {
	dir := filepath.Dir(rm.config.FilePath)
	baseName := filepath.Base(rm.config.FilePath)
	ext := filepath.Ext(baseName)
	nameWithoutExt := strings.TrimSuffix(baseName, ext)

	var backupFiles []string

	// 查找备份文件
	for i := 1; i <= rm.config.MaxBackups; i++ {
		var backupFile string
		if rm.config.Compress {
			backupFile = filepath.Join(dir, fmt.Sprintf("%s.%d%s.gz", nameWithoutExt, i, ext))
		} else {
			backupFile = filepath.Join(dir, fmt.Sprintf("%s.%d%s", nameWithoutExt, i, ext))
		}

		if _, err := os.Stat(backupFile); err == nil {
			backupFiles = append(backupFiles, backupFile)
		}
	}

	return backupFiles
}

// GetStats 获取轮转统计信息
func (rm *LumberjackRotateManager) GetStats() map[string]interface{} {
	rm.mu.RLock()
	defer rm.mu.RUnlock()

	stats := make(map[string]interface{})

	// 统计当前文件
	if info, err := os.Stat(rm.config.FilePath); err == nil {
		stats["current_file_size"] = info.Size()
		stats["current_file_mod_time"] = info.ModTime()
	}

	// 统计备份文件
	backupFiles := rm.getBackupFiles()
	var totalBackupSize int64
	for _, backupFile := range backupFiles {
		if info, err := os.Stat(backupFile); err == nil {
			totalBackupSize += info.Size()
		}
	}

	stats["backup_files"] = backupFiles
	stats["total_backup_size"] = totalBackupSize
	stats["config"] = rm.config

	return stats
}

// Cleanup 手动清理过期记录
func (rm *LumberjackRotateManager) Cleanup() error {
	tasks, err := rm.LoadTasks()
	if err != nil {
		return err
	}

	cleanedTasks := rm.cleanupExpiredTasks(tasks)
	return rm.SaveTasks(cleanedTasks)
}

// Close 关闭轮转管理器
func (rm *LumberjackRotateManager) Close() error {
	return rm.writer.Close()
}

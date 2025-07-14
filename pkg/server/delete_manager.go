package server

import (
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/sirupsen/logrus"
	"gitlab.feishuwg.com/feishu/feishudrop/pkg/types"
)

// DeleteManager 定时清理超时未完成任务和chunk目录
type DeleteManager struct {
	tm        *types.TransferManager
	uploadDir string
	timeout   time.Duration
	interval  time.Duration
	stopCh    chan struct{}
	wg        sync.WaitGroup
}

func NewDeleteManager(tm *types.TransferManager, uploadDir string, timeout, interval time.Duration) *DeleteManager {
	return &DeleteManager{
		tm:        tm,
		uploadDir: uploadDir,
		timeout:   timeout,
		interval:  interval,
		stopCh:    make(chan struct{}),
	}
}

func (dm *DeleteManager) Start() {
	dm.wg.Add(1)
	go func() {
		defer dm.wg.Done()
		ticker := time.NewTicker(dm.interval)
		defer ticker.Stop()
		for {
			dm.cleanup()
			select {
			case <-dm.stopCh:
				return
			case <-ticker.C:
			}
		}
	}()
}

func (dm *DeleteManager) Stop() {
	close(dm.stopCh)
	dm.wg.Wait()
}

func (dm *DeleteManager) cleanup() {
	now := time.Now()
	tasks := dm.tm.GetAllTasks()
	for _, task := range tasks {
		task.Mu.Lock()
		lastActive := task.LastActiveTime
		status := task.Status
		id := task.ID
		task.Mu.Unlock()
		if status == types.StatusCompleted || status == types.StatusFailed || status == types.StatusCancelled {
			continue // 已结束任务不清理
		}
		if now.Sub(lastActive) > dm.timeout {
			logrus.Warnf("Task %s timeout, cleaning up chunk dir and removing task", id)
			chunkDir := filepath.Join(dm.uploadDir, id)
			if err := os.RemoveAll(chunkDir); err != nil {
				logrus.Errorf("Failed to remove chunk dir %s: %v", chunkDir, err)
			}
			dm.tm.RemoveTask(id)
		}
	}
}

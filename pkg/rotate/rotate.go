package rotate

import (
	"gitlab.feishuwg.com/feishu/feishudrop/pkg/types"
	"fmt"
)

// Rotator 定义文件轮转接口，实现 types.TaskStorage
type Rotator interface {
	types.TaskStorage
	GetStats() map[string]interface{}
	Cleanup() error
}

// NewRotator 工厂函数，根据配置创建合适的轮转管理器
func NewRotator(config interface{}) (Rotator, error) {
	switch cfg := config.(type) {
	case *LumberjackRotateConfig:
		return NewLumberjackRotateManager(cfg), nil
	default:
		return nil, fmt.Errorf("unsupported config type: %T", config)
	}
}

// NewDefaultRotator 创建默认的轮转管理器（使用lumberjack）
func NewDefaultRotator(filePath string) Rotator {
	config := &LumberjackRotateConfig{
		FilePath:      filePath,
		MaxSize:       10,   // 10MB
		MaxBackups:    5,    // 保留5个备份文件
		MaxAge:        30,   // 保留30天
		Compress:      true, // 压缩备份文件
		RetentionDays: 90,   // 保留90天的记录
	}
	return NewLumberjackRotateManager(config)
}

// NewTransferManagerWithRotate 创建带有轮转功能的TransferManager
func NewTransferManagerWithRotate(storePath string, maxSize, maxBackups, maxAge int, compress bool) *types.TransferManager {
	tm := types.NewTransferManager(storePath)
	if storePath != "" {
		config := &LumberjackRotateConfig{
			FilePath:      storePath,
			MaxSize:       maxSize,
			MaxBackups:    maxBackups,
			MaxAge:        maxAge,
			Compress:      compress,
			RetentionDays: 90, // 保留90天的记录
		}
		rotator := NewLumberjackRotateManager(config)
		tm.SetStorage(rotator)
	}
	return tm
}

// NewTransferManagerWithDefaultRotate 创建带有默认轮转配置的TransferManager
func NewTransferManagerWithDefaultRotate(storePath string) *types.TransferManager {
	tm := types.NewTransferManager(storePath)
	if storePath != "" {
		rotator := NewDefaultRotator(storePath)
		tm.SetStorage(rotator)
	}
	return tm
}

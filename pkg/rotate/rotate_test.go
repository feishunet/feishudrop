package rotate

import (
	"fmt"
	"os"
	"testing"
	"time"

	"gitlab.feishuwg.com/feishu/feishudrop/pkg/types"
)

func TestRotatorInterface(t *testing.T) {
	// 测试LumberjackRotateManager实现
	t.Run("LumberjackRotateManager", func(t *testing.T) {
		testRotatorImplementation(t, &LumberjackRotateConfig{
			FilePath:      "./test_lumberjack_tasks.json",
			MaxSize:       1, // 1MB
			MaxBackups:    2,
			MaxAge:        7,
			Compress:      false,
			RetentionDays: 30,
		})
	})

	// 测试默认轮转管理器
	t.Run("DefaultRotator", func(t *testing.T) {
		testDefaultRotator(t)
	})
}

func testDefaultRotator(t *testing.T) {
	// 创建默认轮转管理器
	rotator := NewDefaultRotator("./testdata/test_default_tasks.json")
	defer rotator.Close()

	// 清理测试文件
	os.Remove("./testdata/test_default_tasks.json")

	// 测试基本功能
	tasks := []*types.TransferTask{
		{
			ID:        "test-task-1",
			FileName:  "test1.txt",
			FileSize:  1024,
			Status:    types.StatusCompleted,
			Progress:  1024,
			Speed:     1024,
			StartTime: time.Now().Add(-time.Hour),
			EndTime:   time.Now(),
			Chunks:    []types.Chunk{},
			FileHash:  "test-hash-1",
		},
	}

	// 保存任务
	err := rotator.SaveTasks(tasks)
	if err != nil {
		t.Errorf("Failed to save tasks: %v", err)
	}

	// 加载任务
	loadedTasks, err := rotator.LoadTasks()
	if err != nil {
		t.Errorf("Failed to load tasks: %v", err)
	}

	if len(loadedTasks) != 1 {
		t.Errorf("Expected 1 task, got %d", len(loadedTasks))
	}
}

func testRotatorImplementation(t *testing.T, config interface{}) {
	// 创建轮转管理器
	// 强制使用 testdata 目录
	if cfg, ok := config.(*LumberjackRotateConfig); ok {
		cfg.FilePath = "./testdata/test_lumberjack_tasks.json"
	}
	rotator, err := NewRotator(config)
	if err != nil {
		t.Fatalf("Failed to create rotator: %v", err)
	}
	defer rotator.Close()

	// 清理测试文件
	cleanupTestFiles(t, config)

	// 测试1: 保存空任务列表
	t.Run("SaveEmptyTasks", func(t *testing.T) {
		emptyTasks := []*types.TransferTask{}
		err := rotator.SaveTasks(emptyTasks)
		if err != nil {
			t.Errorf("Failed to save empty tasks: %v", err)
		}
	})

	// 测试2: 保存任务
	t.Run("SaveTasks", func(t *testing.T) {
		tasks := []*types.TransferTask{
			{
				ID:        "test-task-1",
				FileName:  "test1.txt",
				FileSize:  1024,
				Status:    types.StatusCompleted,
				Progress:  1024,
				Speed:     1024,
				StartTime: time.Now().Add(-time.Hour),
				EndTime:   time.Now(),
				Chunks:    []types.Chunk{},
				FileHash:  "test-hash-1",
			},
			{
				ID:        "test-task-2",
				FileName:  "test2.txt",
				FileSize:  2048,
				Status:    types.StatusUploading,
				Progress:  1024,
				Speed:     512,
				StartTime: time.Now().Add(-30 * time.Minute),
				Chunks:    []types.Chunk{},
				FileHash:  "test-hash-2",
			},
		}

		err := rotator.SaveTasks(tasks)
		if err != nil {
			t.Errorf("Failed to save tasks: %v", err)
		}
	})

	// 测试3: 加载任务
	t.Run("LoadTasks", func(t *testing.T) {
		loadedTasks, err := rotator.LoadTasks()
		if err != nil {
			t.Errorf("Failed to load tasks: %v", err)
		}

		if len(loadedTasks) != 2 {
			t.Errorf("Expected 2 tasks, got %d", len(loadedTasks))
		}

		// 验证任务内容
		foundTask1 := false
		foundTask2 := false
		for _, task := range loadedTasks {
			if task.ID == "test-task-1" {
				foundTask1 = true
				if task.FileName != "test1.txt" {
					t.Errorf("Expected FileName 'test1.txt', got '%s'", task.FileName)
				}
			}
			if task.ID == "test-task-2" {
				foundTask2 = true
				if task.FileName != "test2.txt" {
					t.Errorf("Expected FileName 'test2.txt', got '%s'", task.FileName)
				}
			}
		}

		if !foundTask1 {
			t.Error("Task 'test-task-1' not found")
		}
		if !foundTask2 {
			t.Error("Task 'test-task-2' not found")
		}
	})

	// 测试4: 获取统计信息
	t.Run("GetStats", func(t *testing.T) {
		stats := rotator.GetStats()
		if stats == nil {
			t.Error("GetStats returned nil")
		}

		// 验证统计信息包含必要的字段
		if _, ok := stats["config"]; !ok {
			t.Error("Stats missing 'config' field")
		}
	})

	// 测试5: 清理过期记录
	t.Run("Cleanup", func(t *testing.T) {
		err := rotator.Cleanup()
		if err != nil {
			t.Errorf("Failed to cleanup: %v", err)
		}
	})
}

func cleanupTestFiles(t *testing.T, config interface{}) {
	// 根据配置类型清理测试文件
	switch cfg := config.(type) {
	case *LumberjackRotateConfig:
		os.Remove("./testdata/test_lumberjack_tasks.json")
		dir := "./testdata/"
		baseName := "test_lumberjack_tasks"
		for i := 1; i <= cfg.MaxBackups; i++ {
			backupFile := dir + baseName + "." + fmt.Sprintf("%d", i) + ".json"
			os.Remove(backupFile)
			if cfg.Compress {
				os.Remove(backupFile + ".gz")
			}
		}
	}
}

func TestNewRotator(t *testing.T) {
	tests := []struct {
		name    string
		config  interface{}
		wantErr bool
	}{
		{
			name: "LumberjackConfig",
			config: &LumberjackRotateConfig{
				FilePath: "./test.json",
			},
			wantErr: false,
		},
		{
			name:    "UnsupportedConfig",
			config:  "unsupported",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rotator, err := NewRotator(tt.config)
			if (err != nil) != tt.wantErr {
				t.Errorf("NewRotator() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr && rotator == nil {
				t.Error("NewRotator() returned nil rotator when no error expected")
			}
			if rotator != nil {
				rotator.Close()
			}
		})
	}
}

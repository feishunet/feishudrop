package rotate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gitlab.feishuwg.com/feishu/feishudrop/pkg/types"
)

func writeSampleTasksFile(path string) {
	tasks := []*types.TransferTask{
		{
			ID:        "test-task-1",
			FileName:  "sample1.txt",
			FileSize:  1048576,
			Status:    types.StatusCompleted,
			Progress:  1048576,
			Speed:     1048576,
			StartTime: time.Now().Add(-3 * time.Hour),
			EndTime:   time.Now().Add(-2 * time.Hour),
			Chunks:    []types.Chunk{{Index: 0, Offset: 0, Size: 1048576, Uploaded: true}},
			FileHash:  "d41d8cd98f00b204e9800998ecf8427e",
		},
		{
			ID:        "test-task-2",
			FileName:  "sample2.txt",
			FileSize:  2097152,
			Status:    types.StatusUploading,
			Progress:  524288,
			Speed:     524288,
			StartTime: time.Now().Add(-90 * time.Minute),
			Chunks: []types.Chunk{
				{Index: 0, Offset: 0, Size: 1048576, Uploaded: true},
				{Index: 1, Offset: 1048576, Size: 1048576, Uploaded: false},
			},
			FileHash: "e41d8cd98f00b204e9800998ecf8427f",
		},
		{
			ID:        "test-task-3",
			FileName:  "sample3.txt",
			FileSize:  512,
			Status:    types.StatusFailed,
			Progress:  256,
			Speed:     0,
			StartTime: time.Now().Add(-30 * time.Minute),
			EndTime:   time.Now().Add(-29 * time.Minute),
			Error:     "Network timeout",
			Chunks:    []types.Chunk{{Index: 0, Offset: 0, Size: 512, Uploaded: false}},
			FileHash:  "f41d8cd98f00b204e9800998ecf8427g",
		},
	}
	data, _ := json.MarshalIndent(tasks, "", "  ")
	_ = os.WriteFile(path, data, 0644)
}

func TestTestDataIntegration(t *testing.T) {
	t.Run("SampleTasks", func(t *testing.T) {
		projectRoot, err := os.Getwd()
		if err != nil {
			t.Fatalf("Failed to get working directory: %v", err)
		}
		testFile := filepath.Join(projectRoot, "testdata", "sample_tasks.json")
		writeSampleTasksFile(testFile)
		defer os.Remove(testFile)
		rotator := NewDefaultRotator(testFile)
		defer rotator.Close()
		tasks, err := rotator.LoadTasks()
		if err != nil {
			t.Fatalf("Failed to load tasks: %v", err)
		}
		if len(tasks) != 3 {
			t.Errorf("Expected 3 tasks, got %d", len(tasks))
		}
		expectedTasks := map[string]string{
			"test-task-1": "completed",
			"test-task-2": "uploading",
			"test-task-3": "failed",
		}
		for _, task := range tasks {
			if expectedStatus, exists := expectedTasks[task.ID]; exists {
				if string(task.Status) != expectedStatus {
					t.Errorf("Task %s expected status %s, got %s", task.ID, expectedStatus, task.Status)
				}
			} else {
				t.Errorf("Unexpected task ID: %s", task.ID)
			}
		}
	})

	t.Run("BackupTasks", func(t *testing.T) {
		projectRoot, err := os.Getwd()
		if err != nil {
			t.Fatalf("Failed to get working directory: %v", err)
		}
		testFile := filepath.Join(projectRoot, "testdata", "backup_tasks.json")
		backupFile := filepath.Join(projectRoot, "testdata", "backup_tasks.json.1")
		if _, err := os.Stat(backupFile); os.IsNotExist(err) {
			t.Skip("Backup file not found, skipping test")
		}
		config := &LumberjackRotateConfig{
			FilePath:      testFile,
			MaxSize:       1,
			MaxBackups:    3,
			MaxAge:        7,
			Compress:      false,
			RetentionDays: 30,
		}
		rotator := NewLumberjackRotateManager(config)
		defer rotator.Close()
		backupData, err := os.ReadFile(backupFile)
		if err != nil {
			t.Fatalf("Failed to read backup file: %v", err)
		}
		backupPath := testFile + ".1"
		if err := os.WriteFile(backupPath, backupData, 0644); err != nil {
			t.Fatalf("Failed to write backup file: %v", err)
		}
		defer os.Remove(backupPath)
		tasks, err := rotator.LoadTasks()
		if err != nil {
			t.Fatalf("Failed to load tasks: %v", err)
		}
		if len(tasks) != 2 {
			t.Errorf("Expected 2 tasks from backup, got %d", len(tasks))
		}
		expectedTasks := map[string]string{
			"backup-task-1": "completed",
			"backup-task-2": "completed",
		}
		for _, task := range tasks {
			if expectedStatus, exists := expectedTasks[task.ID]; exists {
				if string(task.Status) != expectedStatus {
					t.Errorf("Task %s expected status %s, got %s", task.ID, expectedStatus, task.Status)
				}
			} else {
				t.Errorf("Unexpected task ID: %s", task.ID)
			}
		}
	})
}

func TestClientCompatibility(t *testing.T) {
	// 测试客户端兼容性（不直接导入client包）

	t.Run("DefaultRotatorCreation", func(t *testing.T) {
		testFile := "./testdata/client_compat_test.json"
		defer os.Remove(testFile)

		// 测试默认轮转管理器创建
		rotator := NewDefaultRotator(testFile)
		defer rotator.Close()

		// 验证轮转管理器类型
		if rotator == nil {
			t.Error("Default rotator is nil")
		}

		// 测试保存和加载
		tasks := []*types.TransferTask{
			{
				ID:        "compat-test-1",
				FileName:  "compat1.txt",
				FileSize:  1024,
				Status:    types.StatusCompleted,
				Progress:  1024,
				Speed:     1024,
				StartTime: time.Now().Add(-time.Hour),
				EndTime:   time.Now(),
				Chunks:    []types.Chunk{},
				FileHash:  "compat-hash-1",
			},
		}

		// 保存任务
		if err := rotator.SaveTasks(tasks); err != nil {
			t.Errorf("Failed to save tasks: %v", err)
		}

		// 验证文件已创建
		if _, err := os.Stat(testFile); os.IsNotExist(err) {
			t.Fatalf("Task file was not created: %s", testFile)
		}

		// 加载任务
		loadedTasks, err := rotator.LoadTasks()
		if err != nil {
			t.Errorf("Failed to load tasks: %v", err)
		}

		if len(loadedTasks) != 1 {
			t.Errorf("Expected 1 task, got %d", len(loadedTasks))
		}
	})

	t.Run("CustomRotatorCreation", func(t *testing.T) {
		testFile := "./testdata/client_custom_compat_test.json"
		defer os.Remove(testFile)

		// 测试自定义轮转管理器创建
		config := &LumberjackRotateConfig{
			FilePath:      testFile,
			MaxSize:       2,    // 2MB
			MaxBackups:    5,    // 5个备份
			MaxAge:        14,   // 14天
			Compress:      true, // 压缩
			RetentionDays: 60,   // 保留60天
		}

		rotator := NewLumberjackRotateManager(config)
		defer rotator.Close()

		// 验证轮转管理器类型
		if rotator == nil {
			t.Error("Custom rotator is nil")
		}

		// 测试保存和加载
		tasks := []*types.TransferTask{
			{
				ID:        "custom-compat-test-1",
				FileName:  "custom_compat1.txt",
				FileSize:  2048,
				Status:    types.StatusUploading,
				Progress:  1024,
				Speed:     1024,
				StartTime: time.Now().Add(-30 * time.Minute),
				Chunks:    []types.Chunk{},
				FileHash:  "custom-compat-hash-1",
			},
		}

		// 保存任务
		if err := rotator.SaveTasks(tasks); err != nil {
			t.Errorf("Failed to save tasks: %v", err)
		}

		// 验证文件已创建
		if _, err := os.Stat(testFile); os.IsNotExist(err) {
			t.Fatalf("Task file was not created: %s", testFile)
		}

		// 加载任务
		loadedTasks, err := rotator.LoadTasks()
		if err != nil {
			t.Errorf("Failed to load tasks: %v", err)
		}

		if len(loadedTasks) != 1 {
			t.Errorf("Expected 1 task, got %d", len(loadedTasks))
		}
	})
}

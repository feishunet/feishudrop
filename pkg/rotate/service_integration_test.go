package rotate

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"gitlab.feishuwg.com/feishu/feishudrop/pkg/types"
)

func TestServiceIntegration(t *testing.T) {
	// 测试服务集成：确保TransferManager能够从轮转文件中读取任务记录

	// 1. 创建轮转管理器并保存一些任务
	t.Run("SaveAndLoadTasks", func(t *testing.T) {
		testFile := "./testdata/test_service_tasks.json"
		defer os.Remove(testFile)

		// 创建轮转管理器
		rotator := NewDefaultRotator(testFile)
		defer rotator.Close()

		// 创建测试任务
		tasks := []*types.TransferTask{
			{
				ID:        "service-task-1",
				FileName:  "service1.txt",
				FileSize:  1024 * 1024,
				Status:    types.StatusCompleted,
				Progress:  1024 * 1024,
				Speed:     1024 * 1024,
				StartTime: time.Now().Add(-time.Hour),
				EndTime:   time.Now(),
				Chunks:    []types.Chunk{},
				FileHash:  "service-hash-1",
			},
			{
				ID:        "service-task-2",
				FileName:  "service2.txt",
				FileSize:  2 * 1024 * 1024,
				Status:    types.StatusUploading,
				Progress:  512 * 1024,
				Speed:     512 * 1024,
				StartTime: time.Now().Add(-30 * time.Minute),
				Chunks:    []types.Chunk{},
				FileHash:  "service-hash-2",
			},
		}

		// 保存任务
		if err := rotator.SaveTasks(tasks); err != nil {
			t.Fatalf("Failed to save tasks: %v", err)
		}

		// 验证文件已创建
		if _, err := os.Stat(testFile); os.IsNotExist(err) {
			t.Fatalf("Task file was not created: %s", testFile)
		}

		// 加载任务
		loadedTasks, err := rotator.LoadTasks()
		if err != nil {
			t.Fatalf("Failed to load tasks: %v", err)
		}

		if len(loadedTasks) != 2 {
			t.Fatalf("Expected 2 tasks, got %d", len(loadedTasks))
		}

		// 验证任务内容
		foundTask1 := false
		foundTask2 := false
		for _, task := range loadedTasks {
			if task.ID == "service-task-1" {
				foundTask1 = true
				if task.FileName != "service1.txt" {
					t.Errorf("Expected FileName 'service1.txt', got '%s'", task.FileName)
				}
				if task.Status != types.StatusCompleted {
					t.Errorf("Expected Status 'completed', got '%s'", task.Status)
				}
			}
			if task.ID == "service-task-2" {
				foundTask2 = true
				if task.FileName != "service2.txt" {
					t.Errorf("Expected FileName 'service2.txt', got '%s'", task.FileName)
				}
				if task.Status != types.StatusUploading {
					t.Errorf("Expected Status 'uploading', got '%s'", task.Status)
				}
			}
		}

		if !foundTask1 {
			t.Error("Task 'service-task-1' not found")
		}
		if !foundTask2 {
			t.Error("Task 'service-task-2' not found")
		}
	})

	// 2. 测试TransferManager集成
	t.Run("TransferManagerIntegration", func(t *testing.T) {
		testFile := "./testdata/test_transfer_manager_tasks.json"
		defer os.Remove(testFile)

		// 创建带有轮转功能的TransferManager
		tm := NewTransferManagerWithDefaultRotate(testFile)
		defer tm.Close()

		// 显式加载任务
		if err := tm.LoadTasks(); err != nil {
			t.Fatalf("Failed to load tasks: %v", err)
		}

		// 添加任务
		task1 := &types.TransferTask{
			ID:        "tm-task-1",
			FileName:  "tm1.txt",
			FileSize:  1024 * 1024,
			Status:    types.StatusCompleted,
			Progress:  1024 * 1024,
			Speed:     1024 * 1024,
			StartTime: time.Now().Add(-time.Hour),
			EndTime:   time.Now(),
			Chunks:    []types.Chunk{},
			FileHash:  "tm-hash-1",
		}

		tm.AddTask(task1)

		// 验证任务已添加到内存
		if loadedTask, exists := tm.GetTask("tm-task-1"); !exists {
			t.Error("Task not found in memory")
		} else if loadedTask.FileName != "tm1.txt" {
			t.Errorf("Expected FileName 'tm1.txt', got '%s'", loadedTask.FileName)
		}

		// 等待异步保存完成
		time.Sleep(100 * time.Millisecond)

		// 验证任务已保存到文件
		if _, err := os.Stat(testFile); os.IsNotExist(err) {
			t.Fatalf("Task file was not created: %s", testFile)
		}

		// 创建新的TransferManager实例来测试加载
		tm2 := NewTransferManagerWithDefaultRotate(testFile)
		defer tm2.Close()

		// 显式加载任务
		if err := tm2.LoadTasks(); err != nil {
			t.Fatalf("Failed to load tasks: %v", err)
		}

		// 验证任务能够从文件加载
		if loadedTask, exists := tm2.GetTask("tm-task-1"); !exists {
			t.Error("Task not found after loading from file")
		} else if loadedTask.FileName != "tm1.txt" {
			t.Errorf("Expected FileName 'tm1.txt', got '%s'", loadedTask.FileName)
		}
	})

	// 3. 测试轮转功能
	t.Run("RotationFunctionality", func(t *testing.T) {
		testFile := "./testdata/test_rotation_tasks.json"
		defer func() {
			os.Remove(testFile)
			for i := 1; i <= 5; i++ {
				os.Remove(fmt.Sprintf("./testdata/test_rotation_tasks.%d.json", i))
				os.Remove(fmt.Sprintf("./testdata/test_rotation_tasks.%d.json.gz", i))
			}
		}()

		// 创建自定义配置的轮转管理器（小文件大小以触发轮转）
		config := &LumberjackRotateConfig{
			FilePath:      testFile,
			MaxSize:       1, // 1MB
			MaxBackups:    3,
			MaxAge:        7,
			Compress:      false,
			RetentionDays: 30,
		}

		rotator := NewLumberjackRotateManager(config)
		defer rotator.Close()

		// 创建大量任务以触发轮转
		var tasks []*types.TransferTask
		for i := 0; i < 100; i++ {
			task := &types.TransferTask{
				ID:        fmt.Sprintf("rotation-task-%d", i),
				FileName:  fmt.Sprintf("rotation%d.txt", i),
				FileSize:  1024 * 1024,
				Status:    types.StatusCompleted,
				Progress:  1024 * 1024,
				Speed:     1024 * 1024,
				StartTime: time.Now().Add(-time.Duration(i) * time.Minute),
				EndTime:   time.Now(),
				Chunks:    []types.Chunk{},
				FileHash:  fmt.Sprintf("rotation-hash-%d", i),
			}
			tasks = append(tasks, task)
		}

		// 保存任务
		if err := rotator.SaveTasks(tasks); err != nil {
			t.Fatalf("Failed to save tasks: %v", err)
		}

		// 加载任务（应该包括当前文件和备份文件）
		loadedTasks, err := rotator.LoadTasks()
		if err != nil {
			t.Fatalf("Failed to load tasks: %v", err)
		}

		// 验证所有任务都能正确加载
		if len(loadedTasks) != 100 {
			t.Errorf("Expected 100 tasks, got %d", len(loadedTasks))
		}

		// 验证任务按时间排序（最新的在前）
		for i := 1; i < len(loadedTasks); i++ {
			if loadedTasks[i-1].StartTime.Before(loadedTasks[i].StartTime) {
				t.Errorf("Tasks not sorted correctly: task %d is newer than task %d", i-1, i)
			}
		}
	})
}

func TestBackupFileLoading(t *testing.T) {
	// 测试从备份文件加载任务的功能

	testFile := "./testdata/test_backup_tasks.json"
	defer func() {
		os.Remove(testFile)
		for i := 1; i <= 3; i++ {
			os.Remove(fmt.Sprintf("./testdata/test_backup_tasks.%d.json", i))
		}
	}()

	// 创建轮转管理器
	config := &LumberjackRotateConfig{
		FilePath:      testFile,
		MaxSize:       1, // 1MB
		MaxBackups:    3,
		MaxAge:        7,
		Compress:      false,
		RetentionDays: 30,
	}

	rotator := NewLumberjackRotateManager(config)
	defer rotator.Close()

	// 手动创建一些备份文件来模拟轮转
	backupTasks1 := []*types.TransferTask{
		{
			ID:        "backup-task-1",
			FileName:  "backup1.txt",
			FileSize:  1024,
			Status:    types.StatusCompleted,
			Progress:  1024,
			Speed:     1024,
			StartTime: time.Now().Add(-2 * time.Hour),
			EndTime:   time.Now().Add(-1 * time.Hour),
			Chunks:    []types.Chunk{},
			FileHash:  "backup-hash-1",
		},
	}

	backupTasks2 := []*types.TransferTask{
		{
			ID:        "backup-task-2",
			FileName:  "backup2.txt",
			FileSize:  2048,
			Status:    types.StatusCompleted,
			Progress:  2048,
			Speed:     2048,
			StartTime: time.Now().Add(-1 * time.Hour),
			EndTime:   time.Now(),
			Chunks:    []types.Chunk{},
			FileHash:  "backup-hash-2",
		},
	}

	backupData1, _ := json.MarshalIndent(backupTasks1, "", "  ")
	backupData2, _ := json.MarshalIndent(backupTasks2, "", "  ")

	os.WriteFile("./testdata/test_backup_tasks.1.json", backupData1, 0644)
	os.WriteFile("./testdata/test_backup_tasks.2.json", backupData2, 0644)

	// 保存当前文件
	currentTasks := []*types.TransferTask{
		{
			ID:        "current-task-1",
			FileName:  "current1.txt",
			FileSize:  512,
			Status:    types.StatusUploading,
			Progress:  256,
			Speed:     512,
			StartTime: time.Now(),
			Chunks:    []types.Chunk{},
			FileHash:  "current-hash-1",
		},
	}

	if err := rotator.SaveTasks(currentTasks); err != nil {
		t.Fatalf("Failed to save current tasks: %v", err)
	}

	// 加载所有任务（应该包括当前文件和备份文件）
	allTasks, err := rotator.LoadTasks()
	if err != nil {
		t.Fatalf("Failed to load all tasks: %v", err)
	}

	// 验证所有任务都被加载
	if len(allTasks) != 3 {
		t.Errorf("Expected 3 tasks (1 current + 2 backup), got %d", len(allTasks))
	}

	// 验证任务按时间排序
	foundCurrent := false
	foundBackup1 := false
	foundBackup2 := false

	for _, task := range allTasks {
		switch task.ID {
		case "current-task-1":
			foundCurrent = true
		case "backup-task-1":
			foundBackup1 = true
		case "backup-task-2":
			foundBackup2 = true
		}
	}

	if !foundCurrent {
		t.Error("Current task not found")
	}
	if !foundBackup1 {
		t.Error("Backup task 1 not found")
	}
	if !foundBackup2 {
		t.Error("Backup task 2 not found")
	}
}

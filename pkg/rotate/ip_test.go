package rotate

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"gitlab.feishuwg.com/feishu/feishudrop/pkg/types"
)

func TestIPRecording(t *testing.T) {
	// 测试IP记录功能
	t.Run("IPFieldsInTask", func(t *testing.T) {
		task := &types.TransferTask{
			ID:        "test-ip-task",
			FileName:  "test.txt",
			FileSize:  1024,
			Status:    types.StatusCompleted,
			StartTime: time.Now(),
			ClientIP:  "192.168.1.100",
			ServerIP:  "10.0.0.1",
		}

		// 测试JSON序列化
		data, err := json.MarshalIndent(task, "", "  ")
		if err != nil {
			t.Fatalf("Failed to marshal task: %v", err)
		}

		// 验证JSON包含IP字段
		jsonStr := string(data)
		if !contains(jsonStr, "client_ip") {
			t.Error("JSON does not contain client_ip field")
		}
		if !contains(jsonStr, "server_ip") {
			t.Error("JSON does not contain server_ip field")
		}
		if !contains(jsonStr, "192.168.1.100") {
			t.Error("JSON does not contain client IP value")
		}
		if !contains(jsonStr, "10.0.0.1") {
			t.Error("JSON does not contain server IP value")
		}

		t.Logf("Task JSON: %s", jsonStr)
	})

	t.Run("IPFieldsInRotator", func(t *testing.T) {
		testFile := "./testdata/test_ip_recording.json"
		defer func() {
			os.Remove(testFile)
		}()

		// 创建带IP信息的任务
		tasks := []*types.TransferTask{
			{
				ID:        "server-task-1",
				FileName:  "server.txt",
				FileSize:  1024,
				Status:    types.StatusCompleted,
				StartTime: time.Now().Add(-time.Hour),
				EndTime:   time.Now(),
				ClientIP:  "192.168.1.100",
				ServerIP:  "10.0.0.1",
			},
			{
				ID:        "client-task-1",
				FileName:  "client.txt",
				FileSize:  2048,
				Status:    types.StatusUploading,
				StartTime: time.Now().Add(-30 * time.Minute),
				ClientIP:  "192.168.1.100",
				ServerIP:  "10.0.0.1",
			},
		}

		// 保存任务
		rotator := NewDefaultRotator(testFile)
		defer rotator.Close()

		if err := rotator.SaveTasks(tasks); err != nil {
			t.Fatalf("Failed to save tasks: %v", err)
		}

		// 加载任务
		loadedTasks, err := rotator.LoadTasks()
		if err != nil {
			t.Fatalf("Failed to load tasks: %v", err)
		}

		if len(loadedTasks) != 2 {
			t.Fatalf("Expected 2 tasks, got %d", len(loadedTasks))
		}

		// 验证IP信息
		for i, task := range loadedTasks {
			if task.ClientIP == "" {
				t.Errorf("Task %d has empty ClientIP", i)
			}
			if task.ServerIP == "" {
				t.Errorf("Task %d has empty ServerIP", i)
			}
			if task.ClientIP != "192.168.1.100" {
				t.Errorf("Task %d ClientIP mismatch: expected 192.168.1.100, got %s", i, task.ClientIP)
			}
			if task.ServerIP != "10.0.0.1" {
				t.Errorf("Task %d ServerIP mismatch: expected 10.0.0.1, got %s", i, task.ServerIP)
			}
		}
	})
}

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(s) > len(substr) && (s[:len(substr)] == substr || s[len(s)-len(substr):] == substr || containsSubstring(s, substr)))
}

func containsSubstring(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

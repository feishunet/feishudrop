package client

import (
	"fmt"
	"testing"
	"time"

	"gitlab.feishuwg.com/feishu/feishudrop/pkg/types"
)

func TestProgressTracking(t *testing.T) {
	client := NewClient("")

	var progressInfo ProgressInfo
	progressReceived := false

	// 设置进度回调
	client.SetProgressCallback(func(info ProgressInfo) {
		progressInfo = info
		progressReceived = true
	})

	// 模拟一个传输任务
	task := &types.TransferTask{
		ID:       "test-task-123",
		FileName: "test.txt",
		FileSize: 1024 * 1024 * 10, // 10MB
		Progress: 1024 * 1024 * 5,  // 5MB已传输
		Chunks: []types.Chunk{
			{Index: 0, Size: 1024 * 1024, Uploaded: true},
			{Index: 1, Size: 1024 * 1024, Uploaded: true},
			{Index: 2, Size: 1024 * 1024, Uploaded: true},
			{Index: 3, Size: 1024 * 1024, Uploaded: true},
			{Index: 4, Size: 1024 * 1024, Uploaded: true},
			{Index: 5, Size: 1024 * 1024, Uploaded: false},
			{Index: 6, Size: 1024 * 1024, Uploaded: false},
			{Index: 7, Size: 1024 * 1024, Uploaded: false},
			{Index: 8, Size: 1024 * 1024, Uploaded: false},
			{Index: 9, Size: 1024 * 1024, Uploaded: false},
		},
	}

	startTime := time.Now().Add(-30 * time.Second) // 30秒前开始

	// 触发进度报告
	client.reportProgress(task, startTime)

	// 等待一下确保回调被调用
	time.Sleep(100 * time.Millisecond)

	// 验证进度信息
	if !progressReceived {
		t.Fatal("Progress callback was not called")
	}

	if progressInfo.TaskID != task.ID {
		t.Errorf("Expected TaskID %s, got %s", task.ID, progressInfo.TaskID)
	}

	if progressInfo.FileName != task.FileName {
		t.Errorf("Expected FileName %s, got %s", task.FileName, progressInfo.FileName)
	}

	expectedPercentage := 50.0 // 5MB out of 10MB
	if progressInfo.Percentage != expectedPercentage {
		t.Errorf("Expected Percentage %.1f, got %.1f", expectedPercentage, progressInfo.Percentage)
	}

	if progressInfo.ChunksUploaded != 5 {
		t.Errorf("Expected ChunksUploaded 5, got %d", progressInfo.ChunksUploaded)
	}

	if progressInfo.ChunksTotal != 10 {
		t.Errorf("Expected ChunksTotal 10, got %d", progressInfo.ChunksTotal)
	}

	// 验证平均速度计算（应该大于0）
	if progressInfo.AverageSpeed <= 0 {
		t.Errorf("Expected positive average speed, got %f", progressInfo.AverageSpeed)
	}

	// 验证ETA计算（应该大于0）
	if progressInfo.ETA <= 0 {
		t.Errorf("Expected positive ETA, got %v", progressInfo.ETA)
	}

	t.Logf("Progress info: %.1f%% complete, Instant: %.2f MB/s, Average: %.2f MB/s, ETA: %v",
		progressInfo.Percentage,
		progressInfo.Speed/(1024*1024),
		progressInfo.AverageSpeed/(1024*1024),
		progressInfo.ETA)
}

func TestSpeedCalculation(t *testing.T) {
	client := NewClient("")
	taskID := "test-task"

	// 模拟上传进度
	startTime := time.Now()
	
	// 模拟 1MB/s 的上传速度
	var progress int64
	interval := 100 * time.Millisecond
	chunkSize := int64(100 * 1024) // 100KB per interval = 1MB/s

	for i := 0; i < 10; i++ {
		progress += chunkSize
		client.addSpeedRecord(taskID, progress)
		
		if i > 2 { // 等待有足够数据点
			instantSpeed := client.calculateInstantaneousSpeed(taskID)
			averageSpeed := client.calculateAverageSpeed(taskID, startTime, progress)
			
			t.Logf("Progress: %d bytes, Instant Speed: %.2f KB/s, Average Speed: %.2f KB/s", 
				progress, instantSpeed/1024, averageSpeed/1024)
			
			// 验证速度在合理范围内（考虑时间精度）
			if instantSpeed > 0 && (instantSpeed < 500*1024 || instantSpeed > 2*1024*1024) {
				t.Errorf("Instant speed %f is out of expected range", instantSpeed)
			}
		}
		
		time.Sleep(interval)
	}

	// 测试速度历史
	history := client.getSpeedHistory(taskID)
	if len(history) == 0 {
		t.Error("Speed history should not be empty")
	}

	// 清理
	client.cleanupSpeedRecords(taskID)
	
	// 验证清理后记录为空
	records := client.speedRecords[taskID]
	if len(records) != 0 {
		t.Error("Speed records should be empty after cleanup")
	}
}

func TestProgressInfoWithSpeedHistory(t *testing.T) {
	client := NewClient("")
	taskID := "test-progress-task"

	// 创建模拟任务
	task := &types.TransferTask{
		ID:       taskID,
		FileName: "test.txt",
		FileSize: 10 * 1024 * 1024, // 10MB
		Progress: 0,
		Status:   types.StatusUploading,
		Chunks: []types.Chunk{
			{Index: 0, Offset: 0, Size: 1024 * 1024, Uploaded: false},
			{Index: 1, Offset: 1024 * 1024, Size: 1024 * 1024, Uploaded: false},
		},
	}

	startTime := time.Now()
	
	// 设置进度回调
	var receivedInfo ProgressInfo
	client.SetProgressCallback(func(info ProgressInfo) {
		receivedInfo = info
		fmt.Printf("Progress: %.2f%%, Speed: %.2f KB/s, Avg Speed: %.2f KB/s, ETA: %v\n",
			info.Percentage, info.Speed/1024, info.AverageSpeed/1024, info.ETA)
	})

	// 模拟逐步上传
	for i := 0; i < 5; i++ {
		task.Progress += 2 * 1024 * 1024 // 2MB each step
		if i > 0 {
			task.Chunks[0].Uploaded = true
		}
		if i > 2 {
			task.Chunks[1].Uploaded = true
		}
		
		client.reportProgress(task, startTime)
		time.Sleep(200 * time.Millisecond) // 等待异步回调
	}

	// 验证最终进度信息
	if receivedInfo.TaskID != taskID {
		t.Errorf("Expected task ID %s, got %s", taskID, receivedInfo.TaskID)
	}
	
	if receivedInfo.Percentage != 100.0 {
		t.Errorf("Expected 100%% progress, got %.2f%%", receivedInfo.Percentage)
	}
	
	if len(receivedInfo.SpeedHistory) == 0 {
		t.Error("Speed history should not be empty")
	}
	
	if receivedInfo.AverageSpeed <= 0 {
		t.Error("Average speed should be greater than 0")
	}
}

func TestSpeedRecordFiltering(t *testing.T) {
	client := NewClient("")
	taskID := "test-filter-task"

	// 添加大量历史记录
	baseTime := time.Now().Add(-1 * time.Minute)
	for i := 0; i < 100; i++ {
		client.speedRecords[taskID] = append(client.speedRecords[taskID], SpeedRecord{
			Timestamp: baseTime.Add(time.Duration(i) * time.Second),
			Bytes:     int64(i * 1024),
		})
	}

	// 添加一个当前记录，这应该触发过滤
	client.addSpeedRecord(taskID, 1024*1024)

	// 验证只保留了最近30秒的记录
	records := client.speedRecords[taskID]
	cutoff := time.Now().Add(-30 * time.Second)
	
	for _, record := range records {
		if record.Timestamp.Before(cutoff) {
			t.Error("Found record older than 30 seconds after filtering")
		}
	}
	
	// 应该少于100条记录
	if len(records) >= 100 {
		t.Errorf("Expected fewer than 100 records after filtering, got %d", len(records))
	}
}

func TestGetLocalTasks(t *testing.T) {
	client := NewClient("")
	
	// 清空现有任务
	storeMu.Lock()
	localTasks = []*types.TransferTask{}
	storeMu.Unlock()
	
	// 创建测试任务
	task1 := &types.TransferTask{
		ID:       "task1",
		FileName: "file1.txt",
		FileSize: 1024,
		Status:   types.StatusCompleted,
		Progress: 1024,
		StartTime: time.Now().Add(-2 * time.Hour),
		EndTime:   time.Now().Add(-1 * time.Hour),
		ServerIP: "192.168.1.1",
	}
	
	task2 := &types.TransferTask{
		ID:       "task2", 
		FileName: "file2.txt",
		FileSize: 2048,
		Status:   types.StatusUploading,
		Progress: 1024,
		StartTime: time.Now().Add(-1 * time.Hour),
		ServerIP: "192.168.1.2",
	}
	
	task3 := &types.TransferTask{
		ID:       "task3",
		FileName: "test_file.dat",
		FileSize: 512,
		Status:   types.StatusFailed,
		Progress: 256,
		StartTime: time.Now().Add(-30 * time.Minute),
		ServerIP: "192.168.1.1",
	}
	
	// 添加任务到本地列表
	storeMu.Lock()
	localTasks = append(localTasks, task1, task2, task3)
	storeMu.Unlock()
	
	// 测试无过滤获取所有任务
	tasks := client.GetLocalTasks(nil)
	if len(tasks) != 3 {
		t.Errorf("Expected 3 tasks, got %d", len(tasks))
	}
	
	// 测试状态过滤
	completedStatus := types.StatusCompleted
	options := &TaskListOptions{
		Filter: &TaskFilter{
			Status: &completedStatus,
		},
	}
	completedTasks := client.GetLocalTasks(options)
	if len(completedTasks) != 1 || completedTasks[0].ID != "task1" {
		t.Errorf("Expected 1 completed task with ID 'task1', got %d tasks", len(completedTasks))
	}
	
	// 测试服务器IP过滤
	options = &TaskListOptions{
		Filter: &TaskFilter{
			ServerIP: "192.168.1.1",
		},
	}
	serverTasks := client.GetLocalTasks(options)
	if len(serverTasks) != 2 {
		t.Errorf("Expected 2 tasks from server 192.168.1.1, got %d", len(serverTasks))
	}
	
	// 测试文件名过滤
	options = &TaskListOptions{
		Filter: &TaskFilter{
			FileName: "test",
		},
	}
	testTasks := client.GetLocalTasks(options)
	if len(testTasks) != 1 || testTasks[0].ID != "task3" {
		t.Errorf("Expected 1 task with 'test' in filename, got %d tasks", len(testTasks))
	}
}

func TestTaskSorting(t *testing.T) {
	client := NewClient("")
	
	// 清空现有任务
	storeMu.Lock()
	localTasks = []*types.TransferTask{}
	storeMu.Unlock()
	
	now := time.Now()
	task1 := &types.TransferTask{
		ID:       "task1",
		FileName: "zzz.txt",
		FileSize: 100,
		StartTime: now.Add(-3 * time.Hour),
	}
	
	task2 := &types.TransferTask{
		ID:       "task2",
		FileName: "aaa.txt", 
		FileSize: 300,
		StartTime: now.Add(-1 * time.Hour),
	}
	
	task3 := &types.TransferTask{
		ID:       "task3",
		FileName: "mmm.txt",
		FileSize: 200,
		StartTime: now.Add(-2 * time.Hour),
	}
	
	storeMu.Lock()
	localTasks = append(localTasks, task1, task2, task3)
	storeMu.Unlock()
	
	// 测试按文件名升序排序
	options := &TaskListOptions{
		SortBy:    SortByFileName,
		SortOrder: SortAsc,
	}
	tasks := client.GetLocalTasks(options)
	if len(tasks) != 3 {
		t.Fatalf("Expected 3 tasks, got %d", len(tasks))
	}
	if tasks[0].FileName != "aaa.txt" || tasks[1].FileName != "mmm.txt" || tasks[2].FileName != "zzz.txt" {
		t.Errorf("Tasks not sorted by filename correctly: %s, %s, %s", 
			tasks[0].FileName, tasks[1].FileName, tasks[2].FileName)
	}
	
	// 测试按文件大小降序排序
	options = &TaskListOptions{
		SortBy:    SortByFileSize,
		SortOrder: SortDesc,
	}
	tasks = client.GetLocalTasks(options)
	if tasks[0].FileSize != 300 || tasks[1].FileSize != 200 || tasks[2].FileSize != 100 {
		t.Errorf("Tasks not sorted by file size correctly: %d, %d, %d",
			tasks[0].FileSize, tasks[1].FileSize, tasks[2].FileSize)
	}
	
	// 测试按开始时间默认排序（降序）
	options = &TaskListOptions{
		SortBy: SortByStartTime,
	}
	tasks = client.GetLocalTasks(options)
	if tasks[0].ID != "task2" || tasks[1].ID != "task3" || tasks[2].ID != "task1" {
		t.Errorf("Tasks not sorted by start time correctly: %s, %s, %s",
			tasks[0].ID, tasks[1].ID, tasks[2].ID)
	}
}

func TestTaskPagination(t *testing.T) {
	client := NewClient("")
	
	// 清空现有任务
	storeMu.Lock()
	localTasks = []*types.TransferTask{}
	storeMu.Unlock()
	
	// 创建5个测试任务
	for i := 0; i < 5; i++ {
		task := &types.TransferTask{
			ID:       fmt.Sprintf("task%d", i),
			FileName: fmt.Sprintf("file%d.txt", i),
			FileSize: int64(i * 100),
			StartTime: time.Now().Add(-time.Duration(i) * time.Hour),
		}
		storeMu.Lock()
		localTasks = append(localTasks, task)
		storeMu.Unlock()
	}
	
	// 测试分页：获取前2个
	options := &TaskListOptions{
		SortBy:    SortByFileName,
		SortOrder: SortAsc,
		Limit:     2,
		Offset:    0,
	}
	tasks := client.GetLocalTasks(options)
	if len(tasks) != 2 {
		t.Errorf("Expected 2 tasks in first page, got %d", len(tasks))
	}
	if tasks[0].FileName != "file0.txt" || tasks[1].FileName != "file1.txt" {
		t.Errorf("First page incorrect: %s, %s", tasks[0].FileName, tasks[1].FileName)
	}
	
	// 测试分页：获取第二页
	options.Offset = 2
	tasks = client.GetLocalTasks(options)
	if len(tasks) != 2 {
		t.Errorf("Expected 2 tasks in second page, got %d", len(tasks))
	}
	if tasks[0].FileName != "file2.txt" || tasks[1].FileName != "file3.txt" {
		t.Errorf("Second page incorrect: %s, %s", tasks[0].FileName, tasks[1].FileName)
	}
	
	// 测试分页：获取最后一页
	options.Offset = 4
	tasks = client.GetLocalTasks(options)
	if len(tasks) != 1 {
		t.Errorf("Expected 1 task in last page, got %d", len(tasks))
	}
	if tasks[0].FileName != "file4.txt" {
		t.Errorf("Last page incorrect: %s", tasks[0].FileName)
	}
}

func TestGetLocalTaskByID(t *testing.T) {
	client := NewClient("")
	
	// 清空现有任务
	storeMu.Lock()
	localTasks = []*types.TransferTask{}
	storeMu.Unlock()
	
	task := &types.TransferTask{
		ID:       "test-task-123",
		FileName: "test.txt",
		FileSize: 1024,
		Status:   types.StatusCompleted,
	}
	
	storeMu.Lock()
	localTasks = append(localTasks, task)
	storeMu.Unlock()
	
	// 测试根据ID获取任务
	found := client.GetLocalTaskByID("test-task-123")
	if found == nil {
		t.Fatal("Task not found by ID")
	}
	if found.ID != "test-task-123" || found.FileName != "test.txt" {
		t.Errorf("Retrieved task incorrect: ID=%s, FileName=%s", found.ID, found.FileName)
	}
	
	// 测试获取不存在的任务
	notFound := client.GetLocalTaskByID("non-existent")
	if notFound != nil {
		t.Error("Expected nil for non-existent task")
	}
}

func TestGetLocalTasksCount(t *testing.T) {
	client := NewClient("")
	
	// 清空现有任务
	storeMu.Lock()
	localTasks = []*types.TransferTask{}
	storeMu.Unlock()
	
	// 测试空列表
	count := client.GetLocalTasksCount(nil)
	if count != 0 {
		t.Errorf("Expected 0 tasks, got %d", count)
	}
	
	// 添加测试任务
	task1 := &types.TransferTask{ID: "1", Status: types.StatusCompleted}
	task2 := &types.TransferTask{ID: "2", Status: types.StatusUploading}
	task3 := &types.TransferTask{ID: "3", Status: types.StatusCompleted}
	
	storeMu.Lock()
	localTasks = append(localTasks, task1, task2, task3)
	storeMu.Unlock()
	
	// 测试获取总数
	count = client.GetLocalTasksCount(nil)
	if count != 3 {
		t.Errorf("Expected 3 tasks, got %d", count)
	}
	
	// 测试带过滤器的计数
	completedStatus := types.StatusCompleted
	filter := &TaskFilter{Status: &completedStatus}
	count = client.GetLocalTasksCount(filter)
	if count != 2 {
		t.Errorf("Expected 2 completed tasks, got %d", count)
	}
}

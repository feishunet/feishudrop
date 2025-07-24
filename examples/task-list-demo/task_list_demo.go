package main

import (
	"fmt"

	"gitlab.feishuwg.com/feishu/feishudrop/pkg/client"
	"gitlab.feishuwg.com/feishu/feishudrop/pkg/types"
)

func main() {
	// 创建客户端实例
	c := client.NewClient("client_tasks.json")

	fmt.Println("=== 任务列表管理功能演示 ===\n")

	// 1. 获取所有本地任务
	fmt.Println("1. 获取所有本地任务:")
	allTasks := c.GetLocalTasks(nil)
	printTasks(allTasks)

	// 2. 获取任务总数
	fmt.Printf("2. 本地任务总数: %d\n\n", c.GetLocalTasksCount(nil))

	// 3. 按状态过滤任务
	fmt.Println("3. 获取已完成的任务:")
	completedStatus := types.StatusCompleted
	completedOptions := &client.TaskListOptions{
		Filter: &client.TaskFilter{
			Status: &completedStatus,
		},
	}
	completedTasks := c.GetLocalTasks(completedOptions)
	printTasks(completedTasks)

	// 4. 按文件名模糊匹配过滤
	fmt.Println("4. 搜索包含 'test' 的文件:")
	searchOptions := &client.TaskListOptions{
		Filter: &client.TaskFilter{
			FileName: "test",
		},
	}
	searchTasks := c.GetLocalTasks(searchOptions)
	printTasks(searchTasks)

	// 5. 按开始时间排序（最近的优先）
	fmt.Println("5. 按开始时间排序（最近的优先）:")
	sortedOptions := &client.TaskListOptions{
		SortBy:    client.SortByStartTime,
		SortOrder: client.SortDesc,
	}
	sortedTasks := c.GetLocalTasks(sortedOptions)
	printTasks(sortedTasks)

	// 6. 分页获取任务（每页两个）
	fmt.Println("6. 分页获取任务 - 第一页（前2个）:")
	paginatedOptions := &client.TaskListOptions{
		SortBy:    client.SortByFileName,
		SortOrder: client.SortAsc,
		Limit:     2,
		Offset:    0,
	}
	firstPage := c.GetLocalTasks(paginatedOptions)
	printTasks(firstPage)

	fmt.Println("7. 分页获取任务 - 第二页（第3-4个）:")
	paginatedOptions.Offset = 2
	secondPage := c.GetLocalTasks(paginatedOptions)
	printTasks(secondPage)

	// 8. 根据ID获取特定任务
	fmt.Println("8. 根据ID获取特定任务:")
	if len(allTasks) > 0 {
		taskID := allTasks[0].ID
		specificTask := c.GetLocalTaskByID(taskID)
		if specificTask != nil {
			fmt.Printf("找到任务: ID=%s, 文件名=%s, 状态=%s\n", 
				specificTask.ID, specificTask.FileName, specificTask.Status)
		}
	} else {
		fmt.Println("没有找到任务")
	}

	// 9. 复合过滤示例
	fmt.Println("\n9. 复合过滤示例 - 获取特定服务器的已完成任务，按文件大小排序:")
	if len(allTasks) > 0 {
		complexOptions := &client.TaskListOptions{
			Filter: &client.TaskFilter{
				Status:   &completedStatus,
				ServerIP: allTasks[0].ServerIP, // 使用第一个任务的服务器IP
			},
			SortBy:    client.SortByFileSize,
			SortOrder: client.SortDesc,
		}
		complexResults := c.GetLocalTasks(complexOptions)
		printTasks(complexResults)
	}

	// 10. 演示不存在任务ID的情况
	fmt.Println("\n10. 查找不存在的任务:")
	nonExistent := c.GetLocalTaskByID("non-existent-id")
	if nonExistent == nil {
		fmt.Println("任务不存在（正确行为）")
	}
}

func printTasks(tasks []*types.TransferTask) {
	if len(tasks) == 0 {
		fmt.Println("  没有找到任务\n")
		return
	}

	for i, task := range tasks {
		progress := "N/A"
		if task.FileSize > 0 {
			progress = fmt.Sprintf("%.1f%%", float64(task.Progress)/float64(task.FileSize)*100)
		}

		fmt.Printf("  %d. ID: %s\n", i+1, task.ID)
		fmt.Printf("     文件名: %s\n", task.FileName)
		fmt.Printf("     大小: %s\n", formatBytes(task.FileSize))
		fmt.Printf("     状态: %s\n", task.Status)
		fmt.Printf("     进度: %s\n", progress)
		fmt.Printf("     开始时间: %s\n", task.StartTime.Format("2006-01-02 15:04:05"))
		if task.ServerIP != "" {
			fmt.Printf("     服务器: %s\n", task.ServerIP)
		}
		fmt.Println()
	}
}

func formatBytes(bytes int64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	div, exp := int64(unit), 0
	for n := bytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(bytes)/float64(div), "KMGTPE"[exp])
}
# 客户端本地任务获取方式说明

## 概述

Feishudrop 客户端提供了完整的本地任务管理功能，包括任务存储、检索、过滤、排序和分页等功能。本文档详细说明如何使用客户端本地任务接口。

## 核心接口

客户端提供以下核心接口来管理本地任务：

- `GetLocalTasks()` - 获取本地任务列表
- `GetLocalTaskByID()` - 根据ID获取单个任务
- `GetLocalTasksCount()` - 获取任务总数
- `GetTasksWithServerSync()` - 获取本地和服务器同步的任务列表

## 本地任务获取接口

### 1. 获取本地任务列表

**方法**: `client.GetLocalTasks(options *TaskListOptions)`

**功能**: 获取本地存储的任务列表，支持过滤、排序和分页

**参数说明**:
```go
type TaskListOptions struct {
    Filter    *TaskFilter   // 过滤条件
    SortBy    TaskSortBy    // 排序字段
    SortOrder TaskSortOrder // 排序顺序
    Limit     int           // 限制返回数量
    Offset    int           // 偏移量
}

type TaskFilter struct {
    Status    *types.TransferStatus // 按状态过滤
    ServerIP  string                // 按服务器IP过滤
    StartTime *time.Time            // 开始时间过滤（之后）
    EndTime   *time.Time            // 结束时间过滤（之前）
    FileName  string                // 按文件名过滤（模糊匹配）
}
```

**使用示例**:
```go
// 获取所有本地任务
allTasks := client.GetLocalTasks(nil)

// 获取已完成的任务
completedStatus := types.StatusCompleted
options := &client.TaskListOptions{
    Filter: &client.TaskFilter{
        Status: &completedStatus,
    },
}
completedTasks := client.GetLocalTasks(options)

// 按文件大小降序排列，获取前10个任务
options = &client.TaskListOptions{
    SortBy:    client.SortByFileSize,
    SortOrder: client.SortDesc,
    Limit:     10,
}
topTasks := client.GetLocalTasks(options)
```

### 2. 根据ID获取单个任务

**方法**: `client.GetLocalTaskByID(taskID string)`

**功能**: 根据任务ID获取单个本地任务

**使用示例**:
```go
task := client.GetLocalTaskByID("abc123...")
if task != nil {
    fmt.Printf("任务: %s, 状态: %s\n", task.FileName, task.Status)
} else {
    fmt.Println("任务不存在")
}
```

### 3. 获取任务总数

**方法**: `client.GetLocalTasksCount(filter *TaskFilter)`

**功能**: 获取本地任务总数量，支持过滤条件

**使用示例**:
```go
// 获取所有任务数量
totalCount := client.GetLocalTasksCount(nil)

// 获取已完成任务数量
completedStatus := types.StatusCompleted
completedCount := client.GetLocalTasksCount(&client.TaskFilter{
    Status: &completedStatus,
})
```

### 4. 获取本地和服务器同步的任务列表

**方法**: `client.GetTasksWithServerSync(serverAddr string, options *TaskListOptions)`

**功能**: 获取本地和服务器任务的合并列表，自动处理任务状态同步

**使用示例**:
```go
syncedTasks, err := client.GetTasksWithServerSync("http://localhost:8080", nil)
if err != nil {
    // 如果服务器连接失败，会自动返回本地任务
    fmt.Printf("服务器连接失败: %v\n", err)
}
```

## 排序选项

支持的排序字段：
- `SortByStartTime` - 按开始时间排序
- `SortByEndTime` - 按结束时间排序
- `SortByFileSize` - 按文件大小排序
- `SortByFileName` - 按文件名排序
- `SortByProgress` - 按进度排序
- `SortByStatus` - 按状态排序

排序顺序：
- `SortAsc` - 升序
- `SortDesc` - 降序（默认）

## 本地任务存储

客户端本地任务存储在 JSON 文件中，支持以下特性：

### 任务持久化
- 任务信息自动保存到 `client_tasks.json` 文件
- 支持轮转备份，防止数据丢失
- 自动清理过期任务（默认保留30天）

### 任务加载
```go
// 创建客户端时会自动加载本地任务
client := client.NewClient("client_tasks.json")
client.LoadLocalTasks() // 显式加载本地任务

// 保存任务到本地
client.SaveLocalTasks()       // 同步保存
client.SaveLocalTasksAsync()  // 异步保存
```

## 完整使用示例

```go
package main

import (
    "fmt"
    "time"
    "gitlab.feishuwg.com/feishu/feishudrop/pkg/client"
    "gitlab.feishuwg.com/feishu/feishudrop/pkg/types"
)

func main() {
    // 创建客户端
    c := client.NewClient("client_tasks.json")
    
    // 加载本地任务
    c.LoadLocalTasks()
    
    // 1. 获取所有本地任务
    allTasks := c.GetLocalTasks(nil)
    fmt.Printf("本地任务总数: %d\n", len(allTasks))
    
    // 2. 获取任务总数（支持过滤）
    totalCount := c.GetLocalTasksCount(nil)
    fmt.Printf("任务总数: %d\n", totalCount)
    
    // 3. 按状态过滤任务
    completedStatus := types.StatusCompleted
    options := &client.TaskListOptions{
        Filter: &client.TaskFilter{
            Status: &completedStatus,
        },
    }
    completedTasks := c.GetLocalTasks(options)
    fmt.Printf("已完成任务数: %d\n", len(completedTasks))
    
    // 4. 按文件名搜索
    searchOptions := &client.TaskListOptions{
        Filter: &client.TaskFilter{
            FileName: "test",
        },
    }
    searchTasks := c.GetLocalTasks(searchOptions)
    fmt.Printf("包含'test'的任务数: %d\n", len(searchTasks))
    
    // 5. 按文件大小排序
    sortedOptions := &client.TaskListOptions{
        SortBy:    client.SortByFileSize,
        SortOrder: client.SortDesc,
        Limit:     5,
    }
    sortedTasks := c.GetLocalTasks(sortedOptions)
    fmt.Printf("文件最大的5个任务:\n")
    for _, task := range sortedTasks {
        fmt.Printf("  %s (%d bytes)\n", task.FileName, task.FileSize)
    }
    
    // 6. 分页获取任务
    paginatedOptions := &client.TaskListOptions{
        Limit:  10,
        Offset: 0,
    }
    firstPage := c.GetLocalTasks(paginatedOptions)
    fmt.Printf("第一页任务数: %d\n", len(firstPage))
    
    // 获取第二页
    paginatedOptions.Offset = 10
    secondPage := c.GetLocalTasks(paginatedOptions)
    fmt.Printf("第二页任务数: %d\n", len(secondPage))
    
    // 7. 根据ID获取特定任务
    if len(allTasks) > 0 {
        taskID := allTasks[0].ID
        specificTask := c.GetLocalTaskByID(taskID)
        if specificTask != nil {
            fmt.Printf("任务详情: %s (状态: %s)\n", specificTask.FileName, specificTask.Status)
        }
    }
    
    // 8. 时间范围过滤
    yesterday := time.Now().AddDate(0, 0, -1)
    recentOptions := &client.TaskListOptions{
        Filter: &client.TaskFilter{
            StartTime: &yesterday,
        },
        SortBy:    client.SortByStartTime,
        SortOrder: client.SortDesc,
    }
    recentTasks := c.GetLocalTasks(recentOptions)
    fmt.Printf("最近24小时任务数: %d\n", len(recentTasks))
    
    // 9. 复合查询示例
    serverIP := "192.168.1.100"
    complexOptions := &client.TaskListOptions{
        Filter: &client.TaskFilter{
            ServerIP:  serverIP,
            StartTime: &yesterday,
            FileName:  ".txt",
        },
        SortBy:    client.SortByProgress,
        SortOrder: client.SortDesc,
        Limit:     20,
    }
    complexResults := c.GetLocalTasks(complexOptions)
    fmt.Printf("复合查询结果数: %d\n", len(complexResults))
    
    // 10. 与服务器同步
    syncedTasks, err := c.GetTasksWithServerSync("http://localhost:8080", nil)
    if err != nil {
        fmt.Printf("服务器同步失败: %v\n", err)
    } else {
        fmt.Printf("同步后任务总数: %d\n", len(syncedTasks))
    }
}
```

## 任务状态说明

- `pending`: 任务创建，等待上传
- `uploading`: 正在上传中
- `completed`: 上传完成
- `failed`: 上传失败
- `cancelled`: 任务已取消
- `paused`: 任务已暂停

## 注意事项

1. **线程安全**: 所有本地任务操作都是线程安全的，使用了内部锁机制
2. **任务持久化**: 任务会自动保存到本地文件，重启后可恢复
3. **内存管理**: 获取任务列表时会返回任务副本，避免外部修改
4. **过期清理**: 系统会自动清理30天前的已完成任务
5. **轮转备份**: 支持任务文件轮转，防止文件过大
6. **服务器同步**: `GetTasksWithServerSync` 可以合并本地和服务器任务状态

## 相关文件位置

- **客户端接口实现**: `pkg/client/client.go:976-1206`
- **任务类型定义**: `pkg/types/types.go`
- **使用示例**: `examples/task-list-demo/task_list_demo.go`
- **测试文件**: `pkg/client/progress_test.go`
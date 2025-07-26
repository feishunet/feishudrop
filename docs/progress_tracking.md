# 客户端进度追踪功能使用说明

## 功能概述

Feishudrop 客户端现在支持实时进度追踪功能，可以显示文件上传的详细进度信息，包括：

- 传输百分比
- 实时传输速度 (MB/s)
- 预计剩余时间 (ETA)
- 分块上传进度 (已上传/总分块数)
- 已用时间

## 基本使用

### 1. 命令行使用

```bash
# 启用进度显示（默认启用）
go run main.go client --file /path/to/file.txt --progress

# 禁用进度显示
go run main.go client --file /path/to/file.txt --progress=false

# 上传目录并显示进度
go run main.go client --file /path/to/directory --progress
```

### 2. 编程接口使用

```go
package main

import (
    "fmt"
    "time"
    "gitlab.feishuwg.com/feishu/feishudrop/pkg/client"
)

func main() {
    // 创建客户端
    c := client.NewClient("./tasks.json")
    
    // 设置自定义进度回调
    c.SetProgressCallback(func(info client.ProgressInfo) {
        if info.Percentage >= 100.0 {
            fmt.Printf("✅ %s 上传完成! 用时: %v\n", 
                info.FileName, 
                info.ElapsedTime.Round(time.Second))
        } else {
            fmt.Printf("📤 %s: %.1f%% (%.2f MB/s) ETA: %v\n",
                info.FileName,
                info.Percentage,
                info.Speed/(1024*1024),
                info.ETA.Round(time.Second))
        }
    })
    
    // 上传文件
    if err := c.UploadFile("http://localhost:8080", "/path/to/file.txt"); err != nil {
        panic(err)
    }
}
```

## ProgressInfo 结构体

```go
type ProgressInfo struct {
    TaskID        string        // 任务ID
    FileName      string        // 文件名
    FileSize      int64         // 文件总大小（字节）
    Progress      int64         // 已上传字节数
    Percentage    float64       // 完成百分比 (0-100)
    Speed         float64       // 传输速度（字节/秒）
    ETA           time.Duration // 预计剩余时间
    ChunksTotal   int           // 总分块数
    ChunksUploaded int          // 已上传分块数
    ElapsedTime   time.Duration // 已用时间
}
```

## 高级用法

### 自定义进度条显示

```go
c.SetProgressCallback(func(info client.ProgressInfo) {
    // 创建可视化进度条
    barWidth := 50
    filled := int(info.Percentage * float64(barWidth) / 100)
    
    bar := ""
    for i := 0; i < barWidth; i++ {
        if i < filled {
            bar += "█"
        } else {
            bar += "░"
        }
    }
    
    fmt.Printf("\r[%s] %.1f%% (%.2f MB/s) ETA: %v", 
        bar, 
        info.Percentage, 
        info.Speed/(1024*1024),
        info.ETA.Round(time.Second))
        
    if info.Percentage >= 100.0 {
        fmt.Println() // 换行
    }
})
```

### 进度日志记录

```go
import "log"

c.SetProgressCallback(func(info client.ProgressInfo) {
    log.Printf("Task %s: %.1f%% complete, %d/%d chunks, %.2f MB/s",
        info.TaskID[:8],
        info.Percentage,
        info.ChunksUploaded,
        info.ChunksTotal,
        info.Speed/(1024*1024))
})
```

### 进度数据收集

```go
var progressHistory []client.ProgressInfo

c.SetProgressCallback(func(info client.ProgressInfo) {
    // 收集进度数据用于分析
    progressHistory = append(progressHistory, info)
    
    // 每10%进度打印一次
    if int(info.Percentage)%10 == 0 {
        fmt.Printf("进度里程碑: %.0f%% 完成\n", info.Percentage)
    }
})
```

## 注意事项

1. **线程安全**: 进度回调在独立的 goroutine 中执行，不会阻塞上传过程
2. **回调频率**: 每个分块上传完成后会触发一次进度回调
3. **空文件处理**: 对于空文件，也会正确报告进度信息
4. **断点续传**: 断点续传时也会正确计算和报告进度
5. **并发上传**: 支持多文件并发上传时的独立进度追踪

## 示例输出

```
📤 [a1b2c3d4] largefile.zip
[████████████████████████████████████████████████████████████████] 100.0% (15.23 MB/s) ETA: 0s - 500/500 chunks
✅ [a1b2c3d4] largefile.zip: 完成! 用时: 1m30s (平均速度: 12.45 MB/s)
```

## 故障排除

- 如果进度显示异常，检查终端是否支持 ANSI 转义序列
- 在 Windows 系统上，建议使用支持 UTF-8 的终端
- 如果回调函数执行时间过长，可能影响上传性能
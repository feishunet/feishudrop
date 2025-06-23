# Feishudrop
feishu p2p file transfer


## Features
- [x] 断点续传
- [x] 实时传输速率统计
- [x] 上传任务列表
- [x] 上传暂停（本地控制）
- [x] 上传恢复（本地控制）
- [x] 上传删除
- [x] 上传取消
- [x] 上传重试（本地控制）
- [x] 上传记录

## 代码调用示例

```go
import "gitlab.feishuwg.com/feishu/feishudrop"

func main() {
    cfg := feishudrop.ManagerConfig{
        ClientTaskStorePath: "./client_tasks.json",
        ServerTaskStorePath: "./server_tasks.json",
        ServerUploadDir:     "./uploads",
        ServerHost:          "0.0.0.0",
        ServerPort:          8080,
    }
    manager := feishudrop.NewManager(cfg)

    // 启动服务端（可选，若只做客户端可不启动）
    go manager.Server.Start()

    // 客户端上传文件
    err := manager.Client.UploadFile("http://localhost:8080", "/path/to/file.txt")
    if err != nil {
        panic(err)
    }

    // 断点续传/任务管理示例：
    // 1. 暂停任务
    manager.Client.PauseLocalTask("your-task-id")

    // 2. 恢复任务并断点续传
    err = manager.Client.ResumeLocalTask("http://localhost:8080", "your-task-id")
    if err != nil {
        panic(err)
    }

    // 3. 查看本地任务列表
    // localTasks 是包内全局变量，可直接遍历
    // 你也可以在 Client 结构体中封装任务列表管理方法
    // 例如：
    // tasks := manager.Client.GetLocalTasks()
    // for _, t := range tasks {
    //     fmt.Println(t.ID, t.FileName, t.Status)
    // }

    // 4. 删除本地任务（示例）
    // 假设你实现了 DeleteLocalTask 方法
    // manager.Client.DeleteLocalTask("your-task-id")

    // 5. 重试任务（断点续传失败后可重试）
    err = manager.Client.ResumeLocalTask("http://localhost:8080", "your-task-id")
    if err != nil {
        panic(err)
    }

    // 6. 查询服务端所有任务（需实现 GetTasks 方法）
    // tasks, err := manager.Client.GetTasks("http://localhost:8080")
    // if err == nil {
    //     for _, t := range tasks {
    //         fmt.Println(t.ID, t.FileName, t.Status)
    //     }
    // }

    // 7. 删除服务端任务（需实现 DeleteTask 方法）
    // err = manager.Client.DeleteTask("http://localhost:8080", "your-task-id")
    // if err != nil {
    //     panic(err)
    // }

    // 8. 暂停、恢复、重试、取消任务示例：
    // 本地任务（仅影响本地状态，不通知服务端）
    manager.Client.PauseLocalTask("your-task-id")         // 暂停本地任务
    err = manager.Client.ResumeLocalTask("http://localhost:8080", "your-task-id") // 恢复本地任务并断点续传
    // manager.Client.CancelLocalTask("your-task-id")      // 取消本地任务（如实现）
    // manager.Client.RetryLocalTask("your-task-id")       // 重试本地任务（如实现）

    // 服务端任务仅支持查询和删除：
    err = manager.Client.CancelTask("http://localhost:8080", "your-task-id")  // 取消/删除服务端任务
    if err != nil {
        panic(err)
    }
}
```

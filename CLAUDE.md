# CLAUDE.md

此文件为 Claude Code (claude.ai/code) 在此代码库中工作时提供指导。

## 项目概述

Feishudrop 是一个用 Go 构建的 P2P 文件传输工具，支持分块文件传输的断点续传功能。它提供 CLI 命令和 Web 界面进行文件传输，具有实时进度跟踪、暂停/恢复功能和任务管理特性。

## 开发命令

### 构建和运行
```bash
# 构建项目
go build -o feishudrop main.go

# 运行服务器 (默认: localhost:8080)
go run main.go server

# 使用自定义主机和端口运行服务器
go run main.go server --host 0.0.0.0 --port 9000

# 使用进度追踪上传文件
go run main.go client --file /path/to/file.txt --progress

# 不显示进度信息上传文件  
go run main.go client --file /path/to/file.txt --progress=false
```

### 测试
```bash
# 运行所有测试
go test ./...

# 运行特定包的测试
go test ./pkg/rotate/

# 运行详细输出的测试
go test -v ./...

# 运行集成测试
go test -v ./pkg/rotate/ -run Integration
```

## 架构概述

### 核心组件

1. **CLI 层** (`cmd/`):
   - `root.go`: Cobra CLI 设置，包含服务器和客户端命令
   - `server.go`: 服务器命令实现
   - `client.go`: 客户端命令实现
   - `mobile/fsvpn.go`: 移动端/macOS 特定功能

2. **包结构** (`pkg/`):
   - `feishudrop/manager.go`: 统一管理器，协调客户端和服务器
   - `client/client.go`: 用于文件上传的 HTTP 客户端，支持分块和续传
   - `server/server.go`: 基于 Fiber 的 HTTP 服务器，提供文件上传 API
   - `types/types.go`: 核心数据结构和传输管理
   - `rotate/`: 任务持久化，具有轮转和清理功能

3. **Web 界面** (`web/`):
   - 基于 Vite 构建的前端，支持拖拽上传和实时进度显示
   - WebSocket 连接用于实时传输更新

### 关键架构模式

**分块传输协议**: 文件被分割成 1MB 的块进行可恢复传输。每个块独立上传并在任务状态中跟踪。

**任务管理系统**: 
- `TransferManager` 提供线程安全的任务编排
- `TaskStorage` 接口允许可插拔的持久化后端
- 任务通过 JSON 文件在服务器重启间持久化

**客户端-服务器分离**: 
- 客户端处理本地任务状态和分块上传逻辑
- 服务器管理全局任务状态和文件重组
- 两者使用相同的 `TransferTask` 数据结构

**轮转和清理**:
- `rotate/` 包提供任务文件轮转（类似日志轮转）
- 自动清理未完成的块和过期任务
- `DeleteManager` 处理定时清理操作

**进度追踪系统**: 
- 客户端支持实时进度回调机制
- `ProgressInfo` 结构体提供详细的传输统计信息
- 支持显示传输速度、ETA、分块进度等指标
- 可通过 `SetProgressCallback` 自定义进度显示方式

### 文件存储

- 上传文件: `./uploads/` 目录
- 任务持久化: `client_tasks.json` 和 `server_tasks.json`
- 传输期间临时块存储在 `./uploads/{task-id}/`

### API 端点

- `POST /api/tasks` - 创建传输任务
- `GET /api/tasks` - 列出所有任务
- `POST /api/tasks/:id/chunks/:index` - 上传文件块
- `GET /ws` - WebSocket 实时更新
- 任务控制: `/api/tasks/:id/pause|resume|cancel`

### 传输状态

任务状态流转: `pending` → `uploading` → `completed|failed|cancelled`
每个块独立跟踪其上传状态，实现精确的恢复功能。
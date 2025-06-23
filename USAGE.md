# Feishudrop 使用说明

## 功能特性

- ✅ 断点续传
- ✅ 实时传输速率统计
- ✅ 上传任务列表
- ✅ 上传暂停
- ✅ 上传恢复
- ✅ 上传删除
- ✅ 上传取消
- ✅ 上传重试
- ✅ 上传记录

## 快速开始

### 1. 启动服务器

```bash
# 使用默认配置启动服务器
go run main.go server

# 指定端口启动服务器
go run main.go server --port 9000

# 指定主机和端口启动服务器
go run main.go server --host 0.0.0.0 --port 9000
```

### 2. 上传文件

```bash
# 使用命令行客户端上传文件
go run main.go client --file /path/to/your/file.txt

# 指定服务器地址上传文件
go run main.go client --server http://localhost:8080 --file /path/to/your/file.txt
```

### 3. 使用Web界面

启动服务器后，在浏览器中访问 `http://localhost:8080` 即可使用Web界面：

- 拖拽文件到上传区域或点击选择文件
- 实时查看传输进度和速度
- 暂停、恢复、重试、删除传输任务
- 下载已完成的文件

## API接口

### 任务管理

- `POST /api/tasks` - 创建传输任务
- `GET /api/tasks` - 获取所有任务
- `GET /api/tasks/:id` - 获取特定任务
- `DELETE /api/tasks/:id` - 删除任务

### 任务控制

- `POST /api/tasks/:id/pause` - 暂停任务
- `POST /api/tasks/:id/resume` - 恢复任务
- `POST /api/tasks/:id/cancel` - 取消任务
- `POST /api/tasks/:id/retry` - 重试任务

### 文件操作

- `GET /api/tasks/:id/chunks` - 获取任务的分块信息
- `POST /api/tasks/:id/chunks/:chunkIndex` - 上传文件分块
- `GET /api/tasks/:id/download` - 下载完成的文件

### 实时更新

- `GET /ws` - WebSocket连接，用于实时获取任务状态更新

## 技术特性

### 断点续传

- 文件被分割成1MB大小的块
- 每个块独立上传，支持断点续传
- 服务器端临时存储块，完成后合并

### 实时统计

- 通过WebSocket实时推送传输状态
- 显示传输进度、速度和剩余时间
- 支持多任务并发传输

### 任务管理

- 完整的任务生命周期管理
- 支持暂停、恢复、取消、重试操作
- 任务历史记录和清理功能

## 配置说明

### 服务器配置

- `--host`: 服务器监听地址 (默认: 0.0.0.0)
- `--port`: 服务器监听端口 (默认: 8080)

### 客户端配置

- `--server`: 服务器地址 (默认: http://localhost:8080)
- `--file`: 要上传的文件路径 (必需)

## 文件存储

上传的文件默认存储在 `./uploads` 目录中，可以通过修改 `internal/server/server.go` 中的 `UploadDir` 常量来更改。

## 注意事项

1. 确保服务器有足够的磁盘空间存储上传的文件
2. 大文件传输时建议使用有线网络连接
3. 服务器重启后，未完成的任务需要重新上传
4. Web界面支持现代浏览器，建议使用Chrome、Firefox或Safari

## 故障排除

### 常见问题

1. **端口被占用**: 使用 `--port` 参数指定其他端口
2. **权限问题**: 确保程序有读写当前目录的权限
3. **网络问题**: 检查防火墙设置，确保端口可访问
4. **文件上传失败**: 检查磁盘空间是否充足

### 日志查看

程序使用logrus进行日志记录，可以通过环境变量设置日志级别：

```bash
export LOG_LEVEL=debug
go run main.go server
``` 
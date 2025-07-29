# Feishudrop Server API 文档

Feishudrop 是一个支持分块文件传输的 P2P 文件传输工具。本文档详细描述了服务器端的 REST API 接口，确保开发者能够准确使用这些API进行文件上传。

## 基础信息

- **Base URL**: `http://{host}:{port}/api`
- **默认端口**: `8080`
- **Content-Type**: `application/json` (除文件上传外)
- **分块大小**: `1MB (1024 * 1024 bytes)`
- **文件哈希**: MD5 (32位十六进制字符串)
- **时间格式**: RFC3339 (例: `2023-01-01T10:00:00Z`)

## 数据结构

### TransferTask (传输任务)

```json
{
  "id": "string",                    // 任务ID (MD5哈希)
  "file_name": "string",             // 文件名
  "file_size": 0,                    // 文件大小(字节)
  "status": "string",                // 任务状态
  "progress": 0,                     // 已传输字节数
  "speed": 0.0,                      // 传输速度(字节/秒)
  "start_time": "2023-01-01T00:00:00Z", // 开始时间
  "end_time": "2023-01-01T00:00:00Z",   // 结束时间(可选)
  "error": "string",                 // 错误信息(可选)
  "chunks": [],                      // 分块信息数组
  "file_hash": "string",             // 文件MD5哈希(可选)
  "client_ip": "string",             // 客户端IP地址
  "server_ip": "string",             // 服务器IP地址
  "file_path": "string",             // 本地文件路径
  "last_active_time": "2023-01-01T00:00:00Z", // 最后活跃时间
  "relative_path": "string",         // 相对路径(可选)
  "upload_dir": "string"             // 上传目录
}
```

### Chunk (文件分块)

```json
{
  "index": 0,        // 分块索引
  "offset": 0,       // 文件偏移量
  "size": 1048576,   // 分块大小
  "uploaded": false  // 是否已上传
}
```

### TransferStatus (传输状态)

- `pending`: 等待中
- `uploading`: 上传中
- `paused`: 已暂停
- `completed`: 已完成
- `failed`: 失败
- `cancelled`: 已取消

## API 端点

### 1. 创建传输任务

**POST** `/api/tasks`

创建一个新的文件传输任务。

#### 请求体

```json
{
  "file_name": "example.txt",          // 必填: 文件名
  "file_size": 1048576,                // 必填: 文件大小(字节)
  "file_hash": "5d41402abc4b2a76b9719d911017c592", // 可选但强烈推荐: 文件MD5哈希
  "relative_path": "folder/example.txt" // 可选: 保持目录结构的相对路径
}
```

**字段说明**:
- `file_name`: 文件名，必填
- `file_size`: 文件大小（字节），必填，用于计算分块数量
- `file_hash`: 文件MD5哈希值，可选但强烈推荐，用于验证文件完整性
- `relative_path`: 相对路径，可选，用于保持目录结构

#### 响应

**成功 (200)**:
```json
{
  "message": "Task created successfully",
  "task_id": "5d41402abc4b2a76b9719d911017c592"
}
```

**错误 (400)**:
```json
{
  "error": "Invalid request body"
}
```

#### 说明
- 如果未提供 `id`，服务器会自动生成一个基于文件名、大小和时间戳的MD5哈希
- 文件会被自动分割成1MB的分块，最后一个分块可能小于1MB
- 任务初始状态为 `pending`
- 自动记录客户端和服务器IP地址
- **重要**: 如果提供了 `file_hash`，上传完成后会进行MD5校验，校验失败任务状态变为 `failed`
- 空文件（file_size=0）也会创建一个分块用于处理

---

### 2. 获取所有任务

**GET** `/api/tasks`

获取所有传输任务的列表。

#### 响应

**成功 (200)**:
```json
{
  "tasks": [
    {
      "id": "5d41402abc4b2a76b9719d911017c592",
      "file_name": "example.txt",
      "file_size": 1048576,
      "status": "completed",
      "progress": 1048576,
      "speed": 2097152.0,
      "start_time": "2023-01-01T10:00:00Z",
      "end_time": "2023-01-01T10:00:30Z",
      "chunks": [...],
      "client_ip": "192.168.1.100",
      "server_ip": "192.168.1.1"
    }
  ]
}
```

---

### 3. 获取单个任务

**GET** `/api/tasks/{id}`

根据任务ID获取特定任务的详细信息。

#### 路径参数
- `id`: 任务ID

#### 响应

**成功 (200)**:
```json
{
  "id": "5d41402abc4b2a76b9719d911017c592",
  "file_name": "example.txt",
  "file_size": 1048576,
  "status": "uploading",
  "progress": 524288,
  "speed": 1048576.0,
  "start_time": "2023-01-01T10:00:00Z",
  "chunks": [
    {
      "index": 0,
      "offset": 0,
      "size": 1048576,
      "uploaded": true
    }
  ],
  "last_active_time": "2023-01-01T10:00:15Z"
}
```

**错误 (404)**:
```json
{
  "error": "Task not found"
}
```

#### 说明
- 访问任务时会自动更新 `last_active_time`

---

### 4. 删除任务

**DELETE** `/api/tasks/{id}`

删除指定的传输任务及其相关文件。

#### 路径参数
- `id`: 任务ID

#### 响应

**成功 (200)**:
```json
{
  "message": "Task deleted"
}
```

**错误 (404)**:
```json
{
  "error": "Task not found"
}
```

#### 说明
- 会删除任务的分块目录
- 不会删除已完成的最终文件
- 会从任务管理器中移除任务记录

---

### 5. 取消任务

**POST** `/api/tasks/{id}/cancel`

取消正在进行的传输任务。

#### 路径参数
- `id`: 任务ID

#### 响应

**成功 (200)**:
```json
{
  "message": "Task cancelled and chunks deleted"
}
```

**错误 (404)**:
```json
{
  "error": "Task not found"
}
```

#### 说明
- 将任务状态设置为 `cancelled`
- 自动清理分块目录
- 设置任务结束时间

---

### 6. 获取任务分块信息

**GET** `/api/tasks/{id}/chunks`

获取指定任务的所有分块信息。

#### 路径参数
- `id`: 任务ID

#### 响应

**成功 (200)**:
```json
{
  "chunks": [
    {
      "index": 0,
      "offset": 0,
      "size": 1048576,
      "uploaded": true
    },
    {
      "index": 1,
      "offset": 1048576,
      "size": 1048576,
      "uploaded": false
    }
  ]
}
```

**错误 (404)**:
```json
{
  "error": "Task not found"
}
```

#### 说明
- 访问分块信息时会自动更新 `last_active_time`
- 用于断点续传时确定哪些分块需要重新上传

---

### 7. 上传文件分块

**POST** `/api/tasks/{id}/chunks/{chunkIndex}`

上传指定任务的特定分块。

#### 路径参数
- `id`: 任务ID
- `chunkIndex`: 分块索引 (从0开始)

#### 请求体
- Content-Type: `multipart/form-data`
- Form字段: `chunk` (文件类型)

#### 响应

**成功 (200)**:
```json
{
  "message": "Chunk uploaded successfully",
  "written": 1048576
}
```

**错误响应**:

**400 - 无效分块索引**:
```json
{
  "error": "Invalid chunk index"
}
```

**400 - 分块索引超出范围**:
```json
{
  "error": "Chunk index out of range"
}
```

**400 - 未提供分块文件**:
```json
{
  "error": "No chunk file provided"
}
```

**404 - 任务不存在**:
```json
{
  "error": "Task not found"
}
```

**500 - 服务器错误**:
```json
{
  "error": "Failed to create chunk directory"
}
```

#### 说明
- 支持重复上传同一分块（幂等操作）
- 上传成功后自动更新任务进度和传输速度
- 当所有分块上传完成时，自动合并成最终文件
- **MD5校验**: 如果创建任务时提供了 `file_hash`，合并后会进行校验
  - 校验通过: 任务状态变为 `completed`
  - 校验失败: 任务状态变为 `failed`，合并的文件会被删除
- 文件合并失败时任务状态变为 `failed`
- 合并成功的文件存储在服务器的 `uploads` 目录中
- **注意**: 分块文件名格式为 `chunk_{index}`，从0开始

---

### 8. 下载完成的文件

**GET** `/api/tasks/{id}/download`

下载已完成传输的文件。

#### 路径参数
- `id`: 任务ID

#### 响应

**成功 (200)**:
- Content-Type: `application/octet-stream`
- 返回文件内容

**错误 (404)**:
```json
{
  "error": "Task not found"
}
```

**错误 (400)**:
```json
{
  "error": "File not ready for download"
}
```

#### 说明
- 仅当任务状态为 `completed` 时才能下载
- 文件存储在服务器的 `uploads` 目录中

---

## 使用流程

### 典型的文件上传流程

1. **创建任务**: `POST /api/tasks` - 创建传输任务并获取任务ID
2. **获取分块信息**: `GET /api/tasks/{id}/chunks` - 确定需要上传的分块
3. **上传分块**: `POST /api/tasks/{id}/chunks/{index}` - 逐个或并发上传分块
4. **监控进度**: `GET /api/tasks/{id}` - 定期检查任务状态和进度
5. **下载文件**: `GET /api/tasks/{id}/download` - 任务完成后下载文件

### 断点续传流程

1. **获取任务信息**: `GET /api/tasks/{id}` - 检查任务状态
2. **获取分块状态**: `GET /api/tasks/{id}/chunks` - 确定哪些分块已上传
3. **上传缺失分块**: 只上传 `uploaded: false` 的分块
4. **继续监控**: 直到所有分块上传完成

## 完整示例

### 使用 curl 上传文件

```bash
# 1. 启动服务器
go run main.go server

# 2. 获取文件信息
FILE_PATH="example.txt"
FILE_SIZE=$(wc -c < "$FILE_PATH")
FILE_HASH=$(md5sum "$FILE_PATH" | cut -d' ' -f1)

# 3. 创建任务
TASK_RESPONSE=$(curl -s -X POST http://localhost:8080/api/tasks \
  -H "Content-Type: application/json" \
  -d "{
    \"file_name\": \"example.txt\",
    \"file_size\": $FILE_SIZE,
    \"file_hash\": \"$FILE_HASH\"
  }")

# 4. 提取任务ID
TASK_ID=$(echo $TASK_RESPONSE | grep -o '"task_id":"[^"]*' | cut -d'"' -f4)
echo "Task ID: $TASK_ID"

# 5. 获取分块信息
curl -s http://localhost:8080/api/tasks/$TASK_ID/chunks

# 6. 上传分块 (假设只有一个分块)
curl -X POST http://localhost:8080/api/tasks/$TASK_ID/chunks/0 \
  -F "chunk=@$FILE_PATH"

# 7. 检查任务状态
curl -s http://localhost:8080/api/tasks/$TASK_ID

# 8. 下载文件
curl -s http://localhost:8080/api/tasks/$TASK_ID/download -o downloaded_file.txt
```

### Python 示例

```python
import requests
import hashlib
import os

def upload_file(file_path, server_url="http://localhost:8080"):
    # 获取文件信息
    file_size = os.path.getsize(file_path)
    file_name = os.path.basename(file_path)
    
    # 计算MD5哈希
    with open(file_path, 'rb') as f:
        file_hash = hashlib.md5(f.read()).hexdigest()
    
    # 创建任务
    task_data = {
        "file_name": file_name,
        "file_size": file_size,
        "file_hash": file_hash
    }
    
    response = requests.post(f"{server_url}/api/tasks", json=task_data)
    task_id = response.json()["task_id"]
    print(f"Created task: {task_id}")
    
    # 获取分块信息
    chunks_response = requests.get(f"{server_url}/api/tasks/{task_id}/chunks")
    chunks = chunks_response.json()["chunks"]
    
    # 上传分块
    chunk_size = 1024 * 1024  # 1MB
    with open(file_path, 'rb') as f:
        for chunk in chunks:
            if not chunk["uploaded"]:
                f.seek(chunk["offset"])
                chunk_data = f.read(chunk["size"])
                
                files = {'chunk': chunk_data}
                upload_response = requests.post(
                    f"{server_url}/api/tasks/{task_id}/chunks/{chunk['index']}",
                    files=files
                )
                print(f"Uploaded chunk {chunk['index']}: {upload_response.json()}")
    
    # 检查最终状态
    final_response = requests.get(f"{server_url}/api/tasks/{task_id}")
    final_status = final_response.json()
    print(f"Final status: {final_status['status']}")
    
    return task_id

# 使用示例
if __name__ == "__main__":
    task_id = upload_file("example.txt")
    print(f"Upload completed. Task ID: {task_id}")
```

## 错误处理

### HTTP状态码
- `200`: 成功
- `400`: 请求错误（参数无效、格式错误等）
- `404`: 资源不存在（任务不存在）
- `500`: 服务器内部错误

### 错误响应格式
```json
{
  "error": "错误描述信息"
}
```

## 重要注意事项

### 文件哈希校验
- **强烈建议**在创建任务时提供 `file_hash`
- 哈希不匹配会导致任务失败，合并的文件会被删除
- 使用标准的MD5算法计算哈希值

### 并发和性能
- 所有API操作都是线程安全的
- 支持多个分块并发上传
- 重复上传同一分块是安全的（幂等操作）

### 数据持久化
- 任务信息自动保存到 `server_tasks.json` 文件
- 服务器重启后任务状态会恢复
- 超时任务会被自动清理（默认1小时超时）

### 文件存储
- 完成的文件存储在 `./uploads/` 目录
- 临时分块存储在 `./uploads/{task-id}/` 目录
- 任务完成或取消后，分块目录会被自动清理
- 支持保持原始目录结构（通过 `relative_path`）
- 自动处理文件名冲突（添加序号后缀如 `file(1).txt`）

### 错误处理
- 网络中断时可以断点续传
- 分块上传失败可以重试
- MD5校验失败时任务状态变为 `failed`
- 详细错误信息记录在服务器日志中

### 安全考虑
- 自动记录客户端和服务器IP地址
- 所有文件操作都在指定的上传目录内
- 不支持路径遍历攻击

## 服务器配置

### 启动参数
```bash
# 默认配置 (host: 0.0.0.0, port: 8080)
go run main.go server

# 自定义配置
go run main.go server --host 127.0.0.1 --port 9000 --upload-dir ./my-uploads

# 所有可用参数
go run main.go server --help
```

### 目录结构
```
项目根目录/
├── uploads/                 # 完成的文件
│   ├── example.txt
│   └── folder/
│       └── nested_file.txt
├── server_tasks.json       # 任务持久化文件
└── server.log             # 服务器日志（可选）
```

### 环境要求
- Go 1.19+
- 足够的磁盘空间存储上传文件
- 网络端口访问权限

## 故障排除

### 常见问题

1. **任务状态为 `failed`**
   - 检查文件哈希是否正确
   - 确认所有分块都已成功上传
   - 查看服务器日志获取详细错误信息

2. **分块上传失败**
   - 检查分块索引是否正确（从0开始）
   - 确认分块大小不超过1MB
   - 使用正确的 multipart/form-data 格式

3. **任务不存在**
   - 确认任务ID正确
   - 检查任务是否已被清理（超时）
   - 验证服务器地址和端口

4. **下载失败**
   - 确认任务状态为 `completed`
   - 检查文件是否存在于uploads目录
   - 验证文件权限

### 日志分析
服务器日志包含详细的操作信息：
```
time="2023-01-01T10:00:00+08:00" level=info msg="Task abc123 created by client IP: 192.168.1.100"
time="2023-01-01T10:00:01+08:00" level=info msg="Chunk 0 uploaded for task abc123"
time="2023-01-01T10:00:02+08:00" level=info msg="File merged successfully for task abc123"
```
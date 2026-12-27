# 115 上传功能实现方案

> **状态：部分实现** — Phase 1（≤200 MiB `UploadSample`）与 Phase 2（≤5 GiB `UploadCreateTicket` + HTTP PUT）已落地（`p115/upload.go`、`cmd/fs_upload.go`）；Phase 3（>5 GiB OSS 分片上传）暂未实现，保留作为远期提案。

## 1. 文档目的

本文定义 115 上传功能在 `cloudfs` 抽象层和 `p115` provider 层的实现方案，覆盖：

- `cloudfs` 层上传能力接口设计
- 115 provider 的上传实现映射
- CLI `fs upload` 一次性命令
- `fs shell` 交互式上传命令
- 分阶段实施路径

本文遵循 [cloudfs 接口契约](../cloudfs-contract.md) 和 [115 Provider 约束](../provider-115-spec.md) 的设计原则：

- 上传能力按组合接口拆分，不污染现有 `Reader/Mkdirer/Renamer/...` 契约
- provider 层按 `EntryID` 工作，路径解析归 `Session`
- 写操作采用结果型返回模型
- 错误归一化为 `cloudfs` 稳定错误语义

## 2. 前置决策

### 2.1 上传能力独立于目录操作

上传方案不应混入目录操作阶段，而应独立设计（契约边界参见 [cloudfs 接口契约](../cloudfs-contract.md) 与 [115 Provider 约束](../provider-115-spec.md)）。本文是在目录操作已落地后的独立上传设计。

### 2.2 上传走 `cloudfs` 抽象层

上传能力不直接暴露 115 私有对象，而是：

- 在 `cloudfs` 层定义 `Uploader` 组合接口
- 115 provider 在 `p115.FileSystem` 上实现 `Uploader`
- `Session` 和 CLI 命令基于 `cloudfs.Uploader` 消费

这和现有 `Reader/Mkdirer/Renamer/...` 的设计保持一致。

### 2.3 结果型返回

上传完成后必须返回可信的 `Entry` 对象，不能返回猜测结果。这和 [cloudfs 接口契约](../cloudfs-contract.md) 第 5.4 节"结果不能靠猜"原则一致。

## 3. elevengo 上传 API 分析

当前项目依赖的 `github.com/deadblue/elevengo` 在 `go.mod` 中通过 `replace` 指向 `github.com/Nahuimi/elevengo`，提供三种上传方式：

### 3.1 UploadSample — 小文件直传（≤200MB）

```go
func (a *Agent) UploadSample(dirId, name string, size int64, r io.Reader) (fileId string, err error)
```

- 内部自动完成 init + 上传
- 接受 `io.Reader`，不需要 `ReadSeeker`
- 限制：`size <= 200MB`
- 返回 `fileId`

### 3.2 UploadCreateTicket — 中等文件 OSS 直传（≤5GB）

```go
func (a *Agent) UploadCreateTicket(dirId, name string, r io.ReadSeeker, ticket *UploadTicket) error
```

- 需要 `io.ReadSeeker`（会完整读取计算 SHA1/MD5，之后需 seek 回开头）
- 返回 `UploadTicket`，包含 OSS PUT 请求的 URL、Header、Authorization
- 调用者自行构造 HTTP PUT 请求发送文件内容到 `ticket.Url`
- ticket 1 小时内有效
- 上传完成后用 `agent.UploadParseResult(resp.Body, &file)` 解析结果
- 秒传时 `ticket.Exist == true`，无需上传

### 3.3 UploadCreateOssTicket — 大文件 OSS 分片上传（≤115GB）

```go
func (a *Agent) UploadCreateOssTicket(dirId, name string, r io.ReadSeeker, ticket *UploadOssTicket) error
```

- 返回 OSS SDK 所需全部参数
- 需配合 `aliyun-oss-go-sdk` 做分片上传
- 限制：115GB
- 同样支持秒传
- OSS SDK 有已知 bug：设置 Callback 时 `CompleteMultipartUpload` 返回 `io.EOF`，需忽略

### 3.4 共同特性：秒传

三种方式都在 `uploadInit` 阶段发送文件 SHA1：

- `status=2`：秒传成功，`Exist=true`
- `status=7`：需额外签名验证，库内部自动处理
- `status=1`：需实际上传

## 4. `cloudfs` 层上传接口设计

### 4.1 Uploader 组合接口

```go
type Uploader interface {
    Upload(ctx context.Context, parentID, name string, size int64, r io.Reader) (Entry, error)
}
```

设计要点：

- 独立组合接口，不修改现有 `Driver` 聚合门面
- 按 `parentID` + `name` 工作，路径解析归 `Session`
- `size` 由调用方提供；若 `size < 0` 表示未知大小（流式上传场景）
- 返回 `Entry`（结果型），和 `Mkdir/Rename/Move` 保持一致
- 接受 `io.Reader`，不接受 `io.ReadSeeker`

### 4.2 为什么接口接受 `io.Reader` 而非 `io.ReadSeeker`

#### rclone 的参考

rclone 是最成熟的云存储上传框架之一，其核心设计如下：

- **`Fs.Put(in io.Reader, ...)` — 所有 provider 统一接受 `io.Reader`**
- **`Fs.PutStream(in io.Reader, ...)` — 流式上传也接受 `io.Reader`**
- **provider 层从不知道 `ReadSeeker`** — Seek 需求由调用方解决，不是 provider 的责任

rclone 解决 Seek 需求的策略是按场景分层处理：

| 场景 | rclone 做法 |
|------|-----------|
| 小文件（< StreamingUploadCutoff，默认 250KiB） | 读入内存 → `bytes.NewReader` → 天然 `ReadSeeker`，传给 `Put` |
| 大文件 + provider 不支持流式 | 落到临时文件 `os.CreateTemp` → 天然 `ReadSeeker`，传给 `Put` |
| 大文件 + provider 支持流式 | 直接用 `io.Reader`，走 `PutStream`，无需 Seek |
| 重试时 | 已经有 `ReadSeeker`（内存或临时文件），`Seek(0)` 后重新传 |

关键设计原则：**provider 接口保持最小约束，Seek 的复杂性留在调用方**。

#### 对 `cloudfs.Uploader` 的决策

采用 `io.Reader` 而非 `io.ReadSeeker`，理由如下：

1. **接口最小化原则** — `io.Reader` 是 Go 中最通用的数据流接口。`ReadSeeker` 是对数据源的额外约束，不应在抽象层强制要求。rclone 的所有 40+ 个 backend 都只接收 `io.Reader`，证明这是可行的。

2. **Seek 是实现细节，不是接口需求** — 115 的 `UploadCreateTicket` 需要 `ReadSeeker` 是 115 SDK 的实现选择，不是 `cloudfs` 层应该泄漏的约束。如果未来接入一个不需要 Seek 的 provider（如支持流式上传的网盘），强制 `ReadSeeker` 会变成无意义的要求。

3. **调用方天然拥有更多上下文** — 调用方知道数据来源是本地文件还是网络流，能做出最优的 Seek 策略选择：
   - 本地文件：`*os.File` 本身就是 `ReadSeeker`，provider 可以在运行时断言 `r.(io.ReadSeeker)` 按需使用
   - 标准输入/网络流：调用方负责决定是缓存到内存还是临时文件
   - rclone 的做法证明了这种分层是成熟且稳定的

4. **115 provider 可以在运行时断言 `ReadSeeker`** — 当 115 SDK 需要 `ReadSeeker` 时，provider 实现可以做类型断言 `r.(io.ReadSeeker)`。对于本地文件上传场景，调用方传入的 `*os.File` 天然满足。如果未来出现非 `ReadSeeker` 数据源，provider 返回 `ErrUnsupported` 或由调用方负责转换，职责边界清晰。

5. **避免将临时文件风险推给不相关的调用方** — 如果接口要求 `ReadSeeker`，所有调用方（包括未来不需要 Seek 的 provider 的调用方）都必须提供 `ReadSeeker`，即使底层并不需要。这和"接口最小约束"相矛盾。

#### 调用方的 Seek 职责

在 CLI/shell 场景中，调用方打开本地文件并传入 `*os.File`：

```go
// cmd/fs_upload.go
file, err := os.Open(localPath)
// file 同时满足 io.Reader 和 io.ReadSeeker
entry, err := session.Upload(ctx, targetDir, name, size, file)
```

115 provider 在运行时断言并使用 `ReadSeeker`：

```go
// p115/upload.go
func (fs *FileSystem) Upload(ctx context.Context, parentID, name string, size int64, r io.Reader) (cloudfs.Entry, error) {
    if size >= 0 && size <= uploadMaxSampleSize {
        return uploadSample(fs, ctx, parentID, name, size, r)  // 只需 io.Reader
    }
    // 中等/大文件需要 ReadSeeker
    seeker, ok := r.(io.ReadSeeker)
    if !ok {
        return cloudfs.Entry{}, cloudfs.ErrUnsupported
    }
    // ...
}
```

对于未来可能出现的非文件上传场景（如 stdin 管道），由调用方决定如何提供 `ReadSeeker`：

```go
// 未来可能的调用方式：小文件缓存到内存
buf, _ := io.ReadAll(stdin)
entry, err := session.Upload(ctx, dir, name, int64(len(buf)), bytes.NewReader(buf))
```

### 4.3 为什么不在 `Driver` 聚合门面中加 `Upload`

当前 `Driver` 的定位是"过渡门面"（参见 [cloudfs 接口契约](../cloudfs-contract.md) 第 7.2 节）。上传能力属于后续扩展，应通过接口断言发现：

```go
if u, ok := driver.(cloudfs.Uploader); ok {
    // 支持上传
}
```

不修改 `Driver` 定义，避免破坏现有 provider 实现。

### 4.4 错误归一化

上传相关错误归入现有 `cloudfs` 错误体系：

| 场景 | cloudfs 错误 |
|------|-------------|
| 目标目录不存在 | `ErrNotFound` |
| 目标不是目录 | `ErrNotDirectory` |
| 同名文件已存在 | `ErrAlreadyExists` |
| 文件大小为 0 | `ErrUploadNothing`（新增） |
| 文件过大 | `ErrUploadTooLarge`（新增） |
| provider 上传失败 | `ErrProviderFailure` |

新增两个上传专用错误：

```go
var ErrUploadNothing  = errors.New("cloudfs: upload nothing")
var ErrUploadTooLarge = errors.New("cloudfs: upload too large")
```

## 5. 115 provider 上传实现

### 5.1 文件新增

`p115/upload.go`

### 5.2 实现映射

```
cloudfs.Upload(parentID, name, size, reader)
  ├── size <= 200MB → UploadSample
  ├── size <= 5GB   → uploadViaTicket (内部函数)
  └── size > 5GB    → uploadViaOss (内部函数)
```

### 5.3 UploadSample 路径（≤200MB）

```go
func uploadSample(fs *FileSystem, ctx context.Context, parentID, name string, size int64, r io.Reader) (cloudfs.Entry, error) {
    fileId, err := fs.agent.UploadSample(parentID, name, size, r)
    if err != nil {
        return cloudfs.Entry{}, mapUploadError(err)
    }
    return fs.Stat(ctx, fileId)
}
```

- 直接使用 `elevengo.UploadSample`
- 上传完成后用 `Stat` 获取完整 `Entry`（结果型返回）

### 5.4 uploadViaTicket 路径（≤5GB）

```go
func uploadViaTicket(fs *FileSystem, ctx context.Context, parentID, name string, size int64, r io.ReadSeeker) (cloudfs.Entry, error) {
    ticket := &elevengo.UploadTicket{}
    if err := fs.agent.UploadCreateTicket(parentID, name, r, ticket); err != nil {
        return cloudfs.Entry{}, mapUploadError(err)
    }
    if ticket.Exist {
        // 秒传成功，需要额外查询获取 Entry
        // ticket 中没有 fileId，需通过 List + name 匹配
        return fs.lookupUploadedEntry(ctx, parentID, name)
    }
    // Seek 回文件开头
    if _, err := r.Seek(0, io.SeekStart); err != nil {
        return cloudfs.Entry{}, cloudfs.ErrProviderFailure
    }
    // 构造 HTTP PUT 请求
    req, err := http.NewRequestWithContext(ctx, http.MethodPut, ticket.Url, r)
    // ... 设置 ticket.Header ...
    resp, err := http.DefaultClient.Do(req)
    // 解析结果
    var file elevengo.File
    if err := fs.agent.UploadParseResult(resp.Body, &file); err != nil {
        return cloudfs.Entry{}, mapUploadError(err)
    }
    return entryFromFile(&file), nil
}
```

关键点：

- `UploadCreateTicket` 会读完整文件计算 SHA1/MD5，之后必须 `Seek(0, io.SeekStart)`
- 秒传时 `ticket.Exist == true`，但没有 `fileId`，需通过 `Lookup` 在目标目录下按名称查找
- 上传完成后用 `UploadParseResult` 解析响应

### 5.5 uploadViaOss 路径（>5GB）

```go
func uploadViaOss(fs *FileSystem, ctx context.Context, parentID, name string, size int64, r io.ReadSeeker) (cloudfs.Entry, error) {
    ticket := &elevengo.UploadOssTicket{}
    if err := fs.agent.UploadCreateOssTicket(parentID, name, r, ticket); err != nil {
        return cloudfs.Entry{}, mapUploadError(err)
    }
    if ticket.Exist {
        return fs.lookupUploadedEntry(ctx, parentID, name)
    }
    // 创建 OSS Client 并分片上传
    client, err := oss.New(ticket.Client.Endpoint, ticket.Client.AccessKeyId,
        ticket.Client.AccessKeySecret, oss.SecurityToken(ticket.Client.SecurityToken))
    bucket, err := client.Bucket(ticket.Bucket)
    err = bucket.UploadFile(ticket.Object, filePath, 100*1024*1024,
        oss.Callback(ticket.Callback), oss.CallbackVar(ticket.CallbackVar))
    // OSS SDK 已知 bug：Callback 模式下返回 io.EOF，需忽略
    if err != nil && err != io.EOF {
        return cloudfs.Entry{}, cloudfs.ErrProviderFailure
    }
    return fs.lookupUploadedEntry(ctx, parentID, name)
}
```

关键点：

- 需要引入 `github.com/aliyun/aliyun-oss-go-sdk` 依赖
- `UploadFile` 使用本地文件路径，因此 `io.ReadSeeker` 需先落盘（调用方已在 CLI 层打开本地文件，无需额外临时文件）
- OSS SDK 的 `io.EOF` bug 需特殊处理
- 分片上传完成后没有直接返回 `fileId`，需通过 `Lookup` 查找

### 5.6 秒传后的 Entry 查找

三种上传方式在秒传场景下都没有直接返回完整 `Entry`，需要统一查找：

```go
func (fs *FileSystem) lookupUploadedEntry(ctx context.Context, parentID, name string) (cloudfs.Entry, error) {
    return fs.Lookup(ctx, parentID, name)
}
```

这和 `Mkdir` 写后 `Stat` 的模式一致（参见 [cloudfs 接口契约](../cloudfs-contract.md) 中"写操作后重新获取对象"的原则）。

### 5.7 `io.Reader` 与 `ReadSeeker` 的运行时断言

`cloudfs.Upload` 接受 `io.Reader`，115 provider 在需要 Seek 时做运行时类型断言：

```go
func (fs *FileSystem) Upload(ctx context.Context, parentID, name string, size int64, r io.Reader) (cloudfs.Entry, error) {
    if size >= 0 && size <= uploadMaxSampleSize {
        // UploadSample 只需 io.Reader
        return uploadSample(fs, ctx, parentID, name, size, r)
    }
    // 中等/大文件需要 ReadSeeker，做运行时断言
    seeker, ok := r.(io.ReadSeeker)
    if !ok {
        return cloudfs.Entry{}, cloudfs.ErrUnsupported
    }
    if size <= uploadMaxTicketSize {
        return uploadViaTicket(fs, ctx, parentID, name, size, seeker)
    }
    return uploadViaOss(fs, ctx, parentID, name, size, seeker)
}
```

关键点：

- 小文件（≤200MB）：`UploadSample` 只需 `io.Reader`，直接传入
- 中等/大文件：运行时断言 `r.(io.ReadSeeker)`，CLI/shell 场景传入的 `*os.File` 天然满足
- 如果传入的 `io.Reader` 不实现 `ReadSeeker`，中等/大文件上传返回 `ErrUnsupported`
- 不在 provider 层创建临时文件，避免磁盘翻倍占用和清理风险
- 调用方在 CLI 层用 `os.Open` 打开文件，上传完成后 `Close`，整个生命周期由调用方管理

### 5.8 错误映射

```go
func mapUploadError(err error) error {
    if err == nil {
        return nil
    }
    // 复用现有 mapError
    mapped := mapError(err)
    if mapped != cloudfs.ErrProviderFailure {
        return mapped
    }
    // 上传专用错误
    if errors.Is(err, llErrors.ErrUploadTooLarge) {
        return cloudfs.ErrUploadTooLarge
    }
    if errors.Is(err, llErrors.ErrUploadNothing) {
        return cloudfs.ErrUploadNothing
    }
    return cloudfs.ErrProviderFailure
}
```

## 6. Session 层上传

### 6.1 Session.Upload

```go
func (s *Session) Upload(ctx context.Context, targetDir, name string, size int64, r io.Reader) (Entry, error) {
    uploader, ok := s.driver.(Uploader)
    if !ok {
        return Entry{}, ErrUnsupported
    }
    // 验证 targetDir 是目录
    dir, _, err := s.Resolve(ctx, targetDir)
    if err != nil {
        return Entry{}, err
    }
    if !dir.IsDir() {
        return Entry{}, ErrNotDirectory
    }
    // 验证 name 是合法 basename
    if err := validateBaseName(name); err != nil {
        return Entry{}, err
    }
    entry, err := uploader.Upload(ctx, dir.ID, name, size, r)
    if err != nil {
        return Entry{}, err
    }
    s.invalidateCachedDirs(dir.ID)
    return entry, nil
}
```

设计要点：

- `targetDir` 走 `Session.Resolve` 解析路径，和 `Mkdir/Mv/Cp` 一致
- `name` 必须是 basename，走 `validateBaseName` 校验，和 `Rename/Mkdir` 一致
- 上传完成后清空目标目录缓存，和写入类操作一致
- 通过接口断言检查 `Uploader` 能力，和 `Searcher` 的发现方式一致

### 6.2 与现有写入操作的对称性

| 操作 | Session 方法 | target 含义 | name 参数 | 返回 | 缓存失效 |
|------|-------------|-------------|-----------|------|---------|
| mkdir | `Mkdir(path)` | 路径（含新名） | 隐含 | `Entry` | 父目录 |
| rename | `Rename(path, newName)` | 对象路径 | 显式 | `Entry` | 父目录 |
| mv | `Mv(dir, sources...)` | 目标目录 | 无 | `[]Entry` | 源+目标目录 |
| cp | `Cp(dir, sources...)` | 目标目录 | 无 | `error` | 目标目录 |
| rm | `Rm(paths...)` | 对象路径 | 无 | `error` | 父目录 |
| **upload** | **`Upload(dir, name, size, r)`** | **目标目录** | **显式** | **`Entry`** | **目标目录** |

注意：`r` 参数类型为 `io.Reader`，115 provider 在中等/大文件场景下通过运行时断言 `r.(io.ReadSeeker)` 获取 Seek 能力。

## 7. CLI 命令设计

### 7.1 一次性命令

```
rss2cloud fs upload <local-path> --to <cloud-dir> [--name <remote-name>]
```

参数：

| 参数 | 必需 | 说明 |
|------|------|------|
| `<local-path>` | 是 | 本地文件路径 |
| `--to` | 是 | 云盘目标目录（绝对或相对路径） |
| `--name` | 否 | 远程文件名，默认取本地文件名 |

示例：

```bash
# 上传文件到云盘根目录
rss2cloud fs upload ./video.mp4 --to /

# 上传并重命名
rss2cloud fs upload ./video.mp4 --to /anime --name episode01.mp4

# 使用 --cwd 指定起始目录
rss2cloud fs upload ./video.mp4 --to inbox --cwd /anime
```

共享 flag（沿用 `fs` 命令集）：

- `--cwd`：起始工作目录
- `--root-id`：provider 逻辑根
- `--json`：JSON 输出

实现位置：`cmd/fs_upload.go`

### 7.2 交互式 shell 命令

```
upload <local-path> [<cloud-dir>] [--name <remote-name>]
```

与一次性命令的区别：

- `<cloud-dir>` 可选，默认为当前 `cwd`
- 路径解释基于 `Session` 的当前工作目录

示例：

```
rss2cloud fs shell
/anime $ upload ~/video.mp4
/anime $ upload ~/video.mp4 inbox
/anime $ upload ~/video.mp4 /archive --name special.mp4
```

### 7.3 输出

成功时输出上传后的 `Entry` 信息，与 `stat`/`mkdir` 输出格式一致：

- 人类可读模式：`uploaded: <name>  <size>  <id>`
- `--json` 模式：标准 `Entry` JSON

秒传时额外提示：

- 人类可读模式：`uploaded (fast): <name>  <size>  <id>`
- `--json` 模式：不区分秒传与普通上传，统一返回 `Entry`

## 8. 依赖变化

| 阶段 | 新增依赖 | 支持文件大小 |
|------|---------|------------|
| Phase 1 | 无 | ≤200MB |
| Phase 2 | 无（标准库 `net/http`） | ≤5GB |
| Phase 3 | `github.com/aliyun/aliyun-oss-go-sdk` | ≤115GB |

## 9. 分阶段实施

### Phase 1：小文件上传（≤200MB）

范围：

- `cloudfs` 层：新增 `Uploader` 接口 + `ErrUploadNothing` + `ErrUploadTooLarge`
- `p115` 层：`FileSystem.Upload` 实现 `UploadSample` 路径
- `Session` 层：`Session.Upload`
- CLI：`fs upload` 一次性命令
- Shell：`upload` 命令

不包含：

- 中等/大文件上传
- 进度显示
- 断点续传

### Phase 2：中等文件上传（≤5GB）

范围：

- `p115` 层：增加 `uploadViaTicket` 路径
- `io.Reader` 运行时断言 `ReadSeeker` 逻辑
- 秒传后 `Lookup` 查找 `Entry`

不包含：

- 大文件分片上传

### Phase 3：大文件分片上传（≤115GB）

范围：

- 引入 `aliyun-oss-go-sdk` 依赖
- `p115` 层：增加 `uploadViaOss` 路径
- OSS SDK `io.EOF` bug 处理
- 进度显示（可选）

## 10. 与现有架构的衔接

### 10.1 不影响现有 `Driver` 定义

`Uploader` 是独立组合接口，`Driver` 聚合门面不变。能力发现通过接口断言：

```go
if u, ok := driver.(cloudfs.Uploader); ok {
    // 上传可用
} else {
    // 上传不支持
}
```

### 10.2 复用现有 `initFsSession` 链路

CLI `fs upload` 命令复用 `cmd/fs.go` 中的 `initFsSession`，和 `ls/stat/mkdir/...` 保持一致。

### 10.3 复用现有路径解析

`Session.Upload` 通过 `Resolve` 解析 `targetDir`，和 `Mkdir/Mv/Cp` 语义一致。

### 10.4 复用现有缓存失效

上传完成后调用 `invalidateCachedDirs(dir.ID)`，和 `Mkdir/Rename/Mv` 一致。

### 10.5 不引入新的 `server` API

上传功能通过 CLI 和 shell 暴露，不在 `server/server.go` 的 HTTP API 中新增上传端点。原因：

- HTTP 文件上传涉及 multipart、流式处理、超时控制等复杂问题
- 当前 server 的定位是离线任务管理（`/add`），不是完整文件管理
- 如果后续需要 HTTP 上传，应独立设计，不在此方案范围内

## 11. 一句话总结

上传能力以独立 `Uploader` 组合接口进入 `cloudfs`，接口接受 `io.Reader` 遵循最小约束原则（参考 rclone 的 `Put(in io.Reader)` 设计），115 provider 在中等/大文件场景通过运行时断言 `r.(io.ReadSeeker)` 获取 Seek 能力，避免在 provider 层创建临时文件。`Session` 和 CLI 命令沿袭现有的路径解析、basename 校验、结果型返回和缓存失效模式，分三个阶段从 ≤200MB 逐步扩展到 ≤115GB。

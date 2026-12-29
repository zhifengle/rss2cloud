# rss2cloud 架构文档

## 1. 项目定位

`rss2cloud` 是一个基于 Go 1.25 的 115 网盘离线下载与云盘文件管理 CLI 工具，同时内置简易 HTTP 服务与面向 AI Agent 的统一 `--json` 机器契约。

当前包含三条核心能力线：

1. **RSS 离线投递**：抓取订阅源、正则过滤、SQLite 去重并分块提交到 115。
2. **手动磁链与任务管理**：支持单条/文本/stdin 批量提交磁链、HTTP `POST /add`、实时离线任务查询/删除/清理及本地投递历史检索。
3. **115 云盘文件系统（`fs`）**：支持路径与 `id:<fid>` 直达、只读搜索、批量 `mv / cp / rm / flatten`、统一单条/批量 `rename`（含回滚）、受控直链、`<=5 GiB` 上传及人类交互式 `fs shell`。

## 2. 模块划分

| 模块 | 主要职责 |
| :--- | :--- |
| `main.go`、`cmd/` | CLI 入口与命令编排（`status`、`auth`、`rss`、`magnet`、`task`、`history`、`fs`、`server`）。 |
| `cmd/output.go` | 全局 `--json` 统一 Envelope（`ok / command / data / error`）、`0–6` 语义化退出码映射、stderr 日志路由及 `error.details.partial` 部分成功回执。 |
| `p115/` | 115 适配与业务编排：`Agent` 登录/凭证/RSS/离线任务、`FileSystem`（适配 `elevengo` 含 `DeleteBatch / MoveBatch / CopyBatch`）、`upload.go`（`<=200 MiB` 直传与 `<=5 GiB` OSS PUT，含 HTTP `429` 上报）。 |
| `p115/throttle.go`、`p115/errors.go` | 进程内自适应退避（`DoWithRetryPolicy`：只读短预算重试，写操作遇 `WAF_TIMEOUT` 只记冷却不自动重试）；上游错误归一化为 `SecurityVerificationError`（退出码 `6`）、`RateLimitError`（退出码 `5`）等。 |
| `p115/p115.go`（版本缓存） | `resolveAppVersion` 通过 `store.GetMeta` / `SetMeta` 缓存 `PC-115chrome` 客户端版本号（24h TTL），冷启动经 `opts.WithVersion(...)` 传入 `elevengo.New`，省去额外启动请求。 |
| `cloudfs/` | 云盘抽象层：`Driver` 基础门面、可选接口（`Searcher`、`BatchRenamer`、`BatchDeleter`、`BatchMover`、`BatchCopier`、`LinkProvider`、`Uploader`）及 `DirCacheStore`；`Session` 实现路径与 `id:<fid>` 解析、先全量解析再按 50 项/批执行、双层目录缓存与精准失效、`Flatten`（自底向上批量删空目录）。 |
| `store/` | SQLite 持久化：`rss_items`（去重与投递历史）、`app_meta`（24h `AppVersion` 缓存）、`fs_dir_cache`（按 `115:<UID>:<rootID>` 隔离的默认 `30s` 跨进程目录缓存）。 |
| `rsssite/` | RSS 站点适配器（`mikanani`、`nyaa`、`dmhy`、`acgnx`、`rsshub`、`anibt`）与 `filter` / `exclude` 过滤规则。 |
| `request/` | 按 host 复用的 HTTP 客户端封装（代理、请求头注入、gzip/deflate 解压、Cookie Jar）。 |
| `config/` | 配置加载（支持 `--config <path>`）、敏感字段脱敏及 `.cookies` 原子写入。 |
| `server/` | HTTP 服务封装（默认 `:8115`，暴露 `POST /add` 批量投递接口）。 |

## 3. 核心数据流

### 3.1 RSS 离线投递

```text
rss2cloud / rss2cloud rss run
  -> cmd.initAgent（读取 config.toml / 传统配置、24h AppVersion 缓存）
  -> rsssite.GetMagnetItemListWithError（拉取、filter/exclude 过滤、提取 magnet）
  -> store.HasItem 去重（--no-cache 可跳过）
  -> elevengo.Agent.OfflineAddUrl 分块提交
  -> store.SaveMagnetItems（按成功分块事务写入 rss_items，含 taskHash）
```

> `rss run --dry-run` 不初始化 115 认证，且仅在 `db.sqlite` 已存在时只读打开，不创建空库。

### 3.2 HTTP 投递

```text
POST /add -> server.handleAddTask -> p115.Agent.AddMagnetTaskWithResult -> OfflineAddUrl
```

### 3.3 认证与 Cookie 导入

- `auth login`：扫码登录并原子写入 `cookies_file`（若存在内联 `auth.cookies` 则拒绝执行并返回退出码 `2`）。
- `auth import --stdin [--verify]`：单管道从 stdin 导入并校验必选字段（无明文回显，支持写入前在线校验）。

### 3.4 `fs` 文件操作与双层缓存

```text
cmd/fs*.go
  -> initFsSession（挂接 p115.FileSystem 与 sqliteDirCacheAdapter，scope = 115:<UID>:<rootID>）
  -> cloudfs.Session
       - 普通路径：内存 listCache -> SQLite fs_dir_cache -> driver.List（TTL 默认 30s，--cache-ttl 0 / --no-cache 绕过）
       - id:<fid>：命中缓存直接返回，批量 rm / cp 未命中时直接拼批提交（零 List / 零 Stat）
       - 写操作：先全量解析（错误零副作用），再按 50 项/批调用 Batch* 接口，完成后精准失效受影响目录缓存
```

## 4. 配置优先级与本地状态文件

配置合并优先级：`命令行参数 > config.toml > 传统配置（rss.json / node-site-config.json / .cookies）> 默认值`。字段细节见 [配置文件说明](./config-files.md)。

| 文件 | 用途 |
| :--- | :--- |
| `db.sqlite` | SQLite 数据库（`rss_items`、`app_meta`、`fs_dir_cache`） |
| `.cookies` | 115 登录凭证文件（推荐使用 `auth.cookies_file` 引用） |
| `.rss2cloud_shell_state.json` | 交互式 `fs shell` 上一次 `cwd` |
| `.rss2cloud_shell_history` | 交互式 `fs shell` 命令历史（`reeflective/readline` JSONL 格式） |

## 5. 已知边界与远期暂缓项

- **大文件分片上传暂缓**：当前已支持 `<=200 MiB` 直传与 `<=5 GiB` OSS PUT；`>5 GiB` 分片上传暂未实现。
- **低层协议扩展暂缓**：回收站查看/还原、分享预览/转存、重复文件检测、云端解压及离线任务重试/种子上传等能力暂缓。
- **运行期配置**：启动时通过 `request.ApplyConfig(cfg)` 一次性生效，不支持热重载。
- **CGO 依赖**：`store` 使用 `mattn/go-sqlite3`，编译与测试需启用 CGO。

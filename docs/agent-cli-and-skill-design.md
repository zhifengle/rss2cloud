# 面向 Agent / Skill 的 CLI 完善设计方案

> **当前状态**：Phase A（commit `1326f12`）与 Phase B1（commit `48519f2`）已实现并提交；Phase B2 正在推进中；Phase C（`SKILL.md`）计划下一步推进；Phase D 暂缓。

## 1. 文档目的与背景

本文定义 `rss2cloud` 面向 AI Agent 与可复用 Skill 的 CLI 机器契约、命令树收口、风控退避、安全护栏及分阶段落地路线，作为后续 `Phase A`、`Phase B`（`B1` / `B2`）、`Phase C` 实现与验收的设计基线（`Phase D` 为暂缓的远期协议扩展）。

### 1.1 项目现状

`rss2cloud` 当前基于 Go 1.25、Cobra CLI、`github.com/Nahuimi/elevengo`（通过 `go.mod` `replace` 替代 `github.com/deadblue/elevengo v0.7.8`）、SQLite（`store/`）与 `reeflective/readline`，已经形成三条业务线：

1. **RSS 离线投递**（`rsssite/` + `p115/` + `store/`）：支持 `mikanani / nyaa / dmhy / acgnx / rsshub / anibt` 抓取、白名单/黑名单过滤及 SQLite 磁链去重。
2. **手动磁链与任务管理**（`cmd/rss2cloud.go`、`cmd/task.go`、`cmd/history.go`、`server/`）：支持单条/文本文件提交磁链、HTTP `POST /add`、查看 115 实时离线任务与本地投递历史。
3. **云盘文件系统**（`cloudfs/` + `p115/filesystem.go` + `cmd/fs*.go`）：已实现路径规范化、防歧义解析、目录缓存、操作级限流、`SearchMove`、`Flatten` 及交互式 `fs shell`（详见 [fs-path-and-cli-spec.md](./fs-path-and-cli-spec.md) 与 [architecture.md](./architecture.md)）。上传能力目前停留在 [upload-implementation.md](./proposals/upload-implementation.md)，尚未落地代码。

### 1.2 面向 Agent / Skill 的 6 个核心契约缺口

1. **静默失败与退出码失真**：RSS 抓取/提交与 `magnet` 提交在 `p115/p115.go` 中仅打日志并 `return`，进程仍退出 `0`；`fs shell` 在非 TTY 环境下也返回 `0`。Agent 极易将失败误判为成功。
2. **输出契约割裂**：`--json` 仅挂在 `fs` 子命令组下，且数组、对象、空 stdout 并存；`task`、`history`、`magnet`、RSS 运行结果均无机器可读输出，stderr 日志与 stdout 数据未严格隔离。
3. **缺少“先查后改”的只读能力**：`cloudfs.Session.Search()` 已实现，但 CLI 仅暴露会移动文件的 `fs search-mv`；缺少 `rss list/preview`、`doctor`、`quota`、`auth status`、`config show`。
4. **破坏性操作缺少安全护栏**：`fs rm --force` 当前为未实现保留位且无 `--dry-run`；`fs search-mv` 无 `--dry-run`；根命令 `--clear-task-type 1-6` 为裸数字枚举，其中的 `5/6` 会直接删除网盘文件。
5. **配置定位与交互阻塞**：缺少 `--config <path>` 显式指定 `config.toml`（当前仅按 cwd 与 `~/.config/rss2cloud` 隐式查找）；Cookie 失效时若误带 `-q` 会阻塞等待扫码。
6. **高频操作上下文与请求成本**：`fs ls` 缺少过滤/排序/条数限制，大目录易撑爆上下文；`fs mkdir` 不支持 `-p/--parents`；`fs flatten --json` 仅返回数量而非具体移动/删除条目清单。

### 1.3 结合 115 桌面客户端协议/API 边界分析的设计升级

通过对 115 桌面客户端与 `elevengo` 导出 API 的只读静态对照，确认该客户端本身是单实例 GUI 客户端（其命令行与 NamedPipe IPC 仅用于唤起界面/打开链接/种子/快速上传），不适合作为 Agent Headless 工具，但其协议/API 边界提供了关键参考，推动本方案升级了 5 处设计：

1. 将**安全验证挑战**（115 错误码 `911` / `ErrCaptchaRequired`）从普通限流中拆分为独立错误码与退出码 `6`，严禁 Agent 自动重试；`verify_url` 作为可选增强字段（依赖只读 HTTP 响应拦截器旁路嗅探）。
2. 补齐**双层带抖动退避限流**（全局 + 接口级冷却、jitter 与连续击中退避）；`error_type="war"` 业务告警识别标记为可选增强项（`elevengo` 的 `BasicResp` 未解析该字段）。
3. 充分暴露 **`elevengo` 已内置但 `rss2cloud` 未使用的能力**（`UserGet`、`StorageStat`、`FileBatchRename`、`OfflineDelete`、`FileSetStar`、`FileWithStar`、`Label*`、`FileSetLabels`、`FileWithLabel`、`DownloadCreateTicket`、`VideoCreateTicket`、`ImageGetUrl`、`Upload*`），零新 SDK 依赖即可覆盖绝大多数 Agent 高频场景。
4. 修正 `FileTypeFilter` 枚举为完整 `0..7`（补齐 `7=book`），细化移动冲突为 4 类（`file_file`、`dir_dir`、`file_dir`、`dir_file`）。
5. 校准删除安全语义：115 常规 `FileDelete` 实为移入回收站（可逆），真正不可逆的是回收站永久清理及 `task clear *-and-delete` / `task delete --delete-files`。

---

## 2. 已确认的关键设计决策（Decision Log）

| # | 决策项 | 已确认结论 | 影响与理由 |
| --- | --- | --- | --- |
| D1 | `fs --json` 兼容性 | **全局统一 JSON 信封，不保留旧裸格式包袱** | 所有命令（含既有 `fs` 全部子命令）在 `--json` 模式下统一输出 `{ "ok": true, "command": "...", "data": ... }` 或 `{ "ok": false, "command": "...", "error": { ... } }`，避免 `SKILL.md` 维护两套解析规则。 |
| D2 | 远期低层协议扩展排期 | **按实施顺序 A → B1/B2 → C → D，Phase D 暂缓** | 近期聚焦 **Phase A（底座契约与风控硬化）→ Phase B1（Agent 主闭环）→ Phase B2（`elevengo` 扩展域）→ Phase C（文档与 `SKILL.md`，可在 B1 完成后提前交付可用版）**。基于 `elevengo.LowlevelClient()` 扩展的 `recycle`、`share`、`fs dedup`、`fs extract`、`task quota/retry/add-torrent` 统一归入 **Phase D** 并暂缓，作为远期演进路线保留。 |
| D3 | 外部 Cookie 提取工具导入 | **维持外部工具提取，`rss2cloud` 仅提供 `auth import --stdin`** | 不在 Go 侧耦合 115 桌面客户端私有会话落盘格式、平台相关解密逻辑或第三方同步逻辑，保持 `rss2cloud` 跨平台、零额外平台依赖。 |

### 2.1 外部 Cookie 提取工具协同方案

`rss2cloud` 定位为跨平台、纯 Go 实现的 CLI，不在主体内耦合 115 桌面客户端的私有会话落盘格式或特定平台的凭据解密逻辑（此类实现强依赖平台能力，且可能随客户端升级变化，引入平台绑定与维护成本）。因此，Cookie 提取由外部工具负责，`rss2cloud` 通过标准输入提供通用导入通道：

- 外部 Cookie 提取工具负责从其可访问的凭据来源提取并输出标准 Cookie header（需包含 `UID`、`CID`、`SEID`，可选 `KID`）。
- `rss2cloud` 侧提供跨平台、零新依赖的 `rss2cloud auth import --stdin [--verify]`，通过管道直接接收 Cookie：

```bash
<your-cookie-extractor> | rss2cloud auth import --stdin --verify --json
```

- **与公共 Skill 的解耦衔接**：仓库内公共 [skills/rss2cloud/SKILL.md](../skills/rss2cloud/SKILL.md) 不硬编码任何本机私有路径，而是约定从被 `.gitignore` 忽略的 `skills/rss2cloud/LOCAL.md` 或环境变量 `RSS2CLOUD_COOKIE_CMD` 读取本机 Cookie 导出命令，在单条管道内完成导入。

- 落盘策略：优先**原子写入** `config.toml` 中 `auth.cookies_file` 指向的文件（或回退到 `config.toml` 同目录/标准配置路径下的 `.cookies` 文件），不改写、不破坏 `config.toml` 注释；终端与 JSON 响应均**禁止回显明文 Cookie**。若目标 `config.toml` 存在优先级高于 `auth.cookies_file` 的内联 `auth.cookies`（优先级规则见 `config/config.go`），非交互模式下 `auth import --stdin` 直接返回退出码 `2`（`CONFIG_ERROR`），提示改用 `auth.cookies_file`，杜绝写入 `.cookies` 成功却继续读取旧内联 Cookie 的假成功。

---

## 3. `115Life` × `elevengo` × `rss2cloud` 能力对照与架构边界

### 3.1 能力对照表

| 业务域 | `115Life (Core115.Net)` 生产能力 | `elevengo` 已有方法 | `rss2cloud` 现状 | 本方案定位 |
| --- | --- | --- | --- | --- |
| **账号/空间/会话** | `AuthService`、`SessionMaintenance`、`UserService` | `UserGet`、`StorageStat`、`Qrcode*`、`Credential*` | 仅登录，无状态/空间查询 | **Phase B1**：`doctor`、`quota`、`auth status/login/import`、`config show` |
| **风控与限流** | `SecurityVerificationDetector`、`RequestThrottle`、`ApiException`（`war`） | `WithCooldown`、`ErrCaptchaRequired`（`911`）、`WithHttpClient`（可选拦截） | 静态冷却 + 操作层 limiter | **Phase A**：退出码 `6`（`911` 触发，`verify_url` 与 `war` 为可选增强）+ 进程内自适应退避 + `retry_after_ms` |
| **目录与文件读写** | `FileService`（列表/搜索/详情/路径/建目录/移动冲突预检/复制/删除） | `FileIterate`、`FileSearch`、`FileGet`、`DirMake`、`FileMove/Copy/Delete/Rename` | 缺 `fs search`、`mkdir -p`、`dry-run`、列表过滤 | **Phase A/B1**：收口 `search`（`0..7`，与 `--ext` 互斥）、`ls` 过滤、`mkdir -p`、`dry-run` 与冲突明细 |
| **批量重命名** | `BatchRenameSetNamesAsync` + 历史回滚 | `FileBatchRename(nameMap)` | 未暴露 | **Phase B1**：`fs batch-rename`（支持 `--dry-run`、环/链预检与 rollback 映射） |
| **标签与星标** | `SetStarAsync`、`Label*`、`SetFileLabels`、`ListByLabel` | `FileSetStar`、`FileWithStar`、`Label*`、`FileSetLabels`、`FileWithLabel` | 未暴露 | **Phase B2**：`fs star`、`fs label` |
| **上传（含秒传）** | `UploadService` + `OssUploader` + SHA1 秒传 | `UploadSample`、`UploadCreateTicket`、`UploadCreateOssTicket` | 仅文档（[upload-implementation.md](./proposals/upload-implementation.md)） | **Phase B2**：落地 Phase 1+2（≤200MB 与 ≤5GB，零新外部依赖） |
| **直链与媒体票据** | `DownloadService`、`Video` | `DownloadCreateTicket`、`VideoCreateTicket`、`ImageGetUrl` | 未暴露 | **Phase B2**：轻量 `fs link`（默认脱敏 `Cookie`，不做下载引擎） |
| **离线任务** | `CloudDownloadService`（列表/计数/配额/磁链/种子/暂停/恢复/重试/删除/清空） | `OfflineIterate`、`OfflineAddUrl`、`OfflineClear`、`OfflineDelete` | 缺 `delete`、JSON、错误透传 | **Phase A/B1**：修吞错、补 `task delete` 与命名 `task clear`；`quota/retry/add-torrent` 暂缓至 Phase D |
| **回收站** | `RecycleBinService` | 无高层封装（需 `LowlevelClient()`） | 无 | **Phase D（暂缓）** |
| **分享与转存** | `ShareReceiveService`、`ShareService` | 无高层封装（需 `LowlevelClient()`） | 无 | **Phase D（暂缓）** |
| **查重/云端解压** | `DuplicateFilesAsync`、`ExtractService`、`ExportDirTreeAsync` | 无高层封装（需 `LowlevelClient()`） | 无 | **Phase D（暂缓）** |
| **桌面重型域** | `Ebook`、`Listen`、`Music`、`Player`、`Purchase`、`FamilyShare`、本地原生扩展库 | — | — | **明确不做** |

### 3.2 架构边界与非目标

延续 [provider-115-spec.md](./provider-115-spec.md) 的核心原则：

- **不引入第二套 115 SDK**，不绑定 115 桌面客户端私有原生库，保持纯 Go 单二进制与跨平台特性。
- **Phase A/B 严格复用 `elevengo` 高层 API**，不绕过 `cloudfs` 向 CLI 泄漏 SDK 私有对象。
- **不把桌面 GUI 功能引入 CLI**（电子书、音视频播放引擎、多段下载器、内购、家庭共享等）。
- **保持与 `115Life` 独立设备会话**：`auth import --stdin` 仅作为可选导入通道，日常仍推荐使用 `auth login` 独立扫码以避免互踢。

---

## 4. 全局机器契约规范

### 4.1 持久化全局 Flag（提升至 `rootCmd`）

| Flag | 默认值 | 说明 |
| --- | --- | --- |
| `--json` | `false` | 开启机器可读模式；stdout 永远只输出单个合法 JSON 对象，所有诊断日志一律写往 stderr。 |
| `--config <path>` | 空（自动查找） | 显式指定 `config.toml` 路径，覆盖默认查找链（cwd / `~/.config/rss2cloud`，详见 [config-files.md](./config-files.md)）。 |
| `--non-interactive` | 非 TTY 时自动为 `true` | 禁止一切交互确认与二维码扫码等待；需要人工交互时直接失败并返回明确错误码。 |
| `--quiet` | `false` | 压制非必要的 stderr 进度/提示日志。 |

### 4.2 stdout / stderr 分离原则

- `--json` 模式下，**stdout 有且仅有一个合法 JSON 对象**（包括成功、业务失败、参数校验失败与风控熔断）。
- 所有 `log.*` 输出、警告、速率限制提示、调试信息统一写入 **stderr**。
- 禁止任何失败路径以退出码 `0` 结束。
- `rootCmd` 开启 `SilenceErrors: true` 与 `SilenceUsage: true`，所有子命令迁移为 `RunE`，消除 `cmd/` 层散落的 `log.Fatalln` 与直接 `os.Exit`；在 `Execute()` 解析前预扫描 `os.Args` 判断是否启用 `--json`，保证即使未知 flag 出现在 `--json` 之前导致 pflag 提前报错，stdout 仍输出合法失败 JSON Envelope。

### 4.3 统一 JSON Envelope

成功响应：

```json
{
  "ok": true,
  "command": "fs.search",
  "data": {
    "root": "/anime",
    "keyword": "Frieren",
    "type": "video",
    "count": 2,
    "total": 2,
    "truncated": false,
    "items": []
  }
}
```

失败响应（写入 stdout，并以对应非 `0` 退出码退出）：

```json
{
  "ok": false,
  "command": "fs.mv",
  "error": {
    "code": "SECURITY_VERIFICATION_REQUIRED",
    "message": "115 security verification required before continuing",
    "retryable": false,
    "retry_after_ms": 0,
    "details": {
      "verify_url": "https://... (optional)",
      "hint": "Pause automation and ask the user to complete verification in browser or 115Life."
    }
  }
}
```

字段约定：

- `ok`（bool）：与退出码严格一致（`ok == true` 当且仅当退出码为 `0`）。
- `command`（string）：规范化命令标识，采用点分隔（如 `doctor`、`auth.status`、`rss.preview`、`fs.batch-rename`）。
- `data`（object）：成功载荷，失败时省略。支持 `--limit` / `-n` 的列表命令（`fs.ls`、`fs.search`、`task.list`、`history`）统一包含 `count`、`total`（上游可获取时）与 `truncated: bool`。
- `error.code`（string）：稳定大写枚举码，供 Agent 规则分支匹配。
- `error.message`（string）：面向人类与日志的简要错误说明（脱敏，不含明文 Cookie）。
- `error.retryable`（bool）：是否允许 Agent 自动退避重试。
- `error.retry_after_ms`（int64，可选）：建议等待毫秒数，限流/WAF 错误时给出。
- `error.details`（object，可选）：结构化上下文（如 `path`、`conflict_kind`、`verify_url`、`hint`、`missing_flag` 等）。
  - **部分成功契约**：串行执行、遇错即停的批量或复合命令（`fs.mv`、`fs.rm`、`fs.flatten`、`fs.search-mv`、`rss.run`、`magnet`、`task.delete`）在中途失败时，应在 `error.details.partial`（如 `moved`、`deleted`、`submitted`、`failed_at`）中返回已生效记录与失败点，避免 Agent 重试时丢失已变更状态。

### 4.4 稳定退出码与错误码映射（0–6）

| 退出码 | 语义类别 | 典型 `error.code` | `retryable` | Agent / Skill 处置策略 |
| --- | --- | --- | --- | --- |
| `0` | 成功 | — | — | 解析 `data` 继续执行 |
| `1` | 通用/上游/网络错误 | `PROVIDER_FAILURE`, `NETWORK_ERROR`, `INTERNAL_ERROR` | 视情况 | 最多有限重试 1–2 次或上报错误 |
| `2` | 参数/配置/校验错误 | `INVALID_ARGS`, `INVALID_PATH`, `INVALID_NAME`, `CONFIG_ERROR`, `CONFIRMATION_REQUIRED`, `NON_INTERACTIVE_UNSUPPORTED` | `false` | 修正参数/补齐 `--yes` 后重调 |
| `3` | 认证缺失/过期/被踢 | `AUTH_REQUIRED`, `AUTH_EXPIRED`, `SESSION_KICKED` | `false` | 停止后续 115 请求，引导用户 `auth login` 或 `auth import` |
| `4` | 目标状态冲突 | `NOT_FOUND`, `NOT_DIRECTORY`, `ALREADY_EXISTS`, `AMBIGUOUS_PATH`, `MOVE_CONFLICT` | `false` | 先 `ls`/`stat` 核查状态或处理冲突类型 |
| `5` | 限流 / WAF 冷却 | `RATE_LIMITED`, `WAF_TIMEOUT` | `true` | 严格按 `retry_after_ms` 退避后有限重试 |
| `6` | 安全验证挑战 | `SECURITY_VERIFICATION_REQUIRED` | `false` | **立即熔断**，中止后续所有 115 调用；若含 `verify_url` 则交给用户，否则按 `hint` 引导人工完成验证 |

说明：

- **`SECURITY_VERIFICATION_REQUIRED` 与 `elevengo` 事实边界**：当前锁定的 `elevengo`（`internal/protocol/basic.go` `BasicResp`）仅反序列化 `state`、错误码与错误消息，**不解析 `error_type` 或 `verify_url`**；`lowlevel/errors/get.go` 将错误码 `911` 静态映射为 `ErrCaptchaRequired`。因此 Phase A 基础契约中，退出码 `6` 由 `ErrCaptchaRequired`（`911`）触发，`details.verify_url` 为**可选字段**（旁路嗅探到时返回，否则提供通用 `details.hint`）。
- `MOVE_CONFLICT` 的 `error.details.conflict_kind` 对齐 115 语义，采用 `file_file`、`dir_dir`、`file_dir`、`dir_file`。
- `BUSINESS_WARNING`（对齐 `115Life` 的 `error_type="war"`）标记为**可选增强项**（依赖 HTTP 响应旁路拦截器提取；若上游或 SDK 已丢弃 `error_type`，则不作为 Phase A 阻塞条件）。

### 4.5 自适应限流增强方案

保留现有双层限流结构：

1. **SDK 层冷却**：`elevengo.WithCooldown(minMs, maxMs)`，控制单次请求间隔。
2. **操作层限流**：`cloudfs.RateLimitedDriver`（`op-rate-limit-min-ms` / `op-rate-limit-max-ms`），控制复合命令频率。

在 `p115` 层叠加轻量**响应反馈退避**（参考 `Core115.Net.Networking.RequestThrottle`）：

- 区分**全局冷却桶**（`*`）与**操作类桶**（如 list / search / write）。
- 命中 115 限流业务码、“频繁”提示或瞬态 WAF 超时时，按指数退避 + **±25% jitter** 计算冷却时长，并回填到错误 `details` 与 `retry_after_ms`；连续成功时逐步清零 strike 计数。
- **明确短生命周期 CLI 边界**：
  - **进程内自适应退避**：仅服务单次命令内含多次 API 请求的循环（如 `flatten`、`rss run`、`mv`/`rm` 多目标）。
  - **跨进程退避**：单次命令退出后内存 `strike` 计数与冷却桶即归零；跨命令限流统一通过退出码 `5` + `error.retry_after_ms` 交由 Agent / 调用方编排（后续确有需要再另行引入极简本地冷却状态文件）。
- **单次 CLI 调用不无限自旋重试**：超过短退避预算直接返回退出码 `5` 与 `retry_after_ms`，避免命令长时间挂死。

---

## 5. 目标 CLI 命令树与契约（Phase A & B）

```text
rss2cloud
├── doctor [--check-auth]
├── quota
├── auth
│   ├── status
│   ├── login
│   └── import --stdin [--verify]
├── config
│   └── show
├── rss
│   ├── list [--site <host>]
│   ├── preview [url | --name <name> | --all]
│   └── run [url | --name <name> | --all] [--dry-run]
├── magnet [link...] [-l <link>] [--text <file>] [--stdin] [--cid <id> | --dir <cloud-path>] [--savepath <name>] [--dry-run]
├── task
│   ├── list [-n <limit>] [-s <status>] [--full-name]
│   ├── delete <hash...> [--delete-files --yes]
│   └── clear --type <done|all|failed|running|done-and-delete|all-and-delete> [--dry-run] [--yes]
├── history [--limit <N>] [--name <feed>] [--query <keyword>] [--full-name]
└── fs
    ├── pwd / stat / ls [--dirs-only|--files-only] [--sort name|size] [--limit <N>]
    ├── search <root> <keyword> [--type all|doc|image|audio|video|archive|app|book|0-7] [--ext <ext>] [--include-dirs] [--limit <N>]
    ├── mkdir [-p|--parents] <path...>
    ├── rename <path> <new-name>
    ├── batch-rename (--map <file> | --stdin) [--dry-run] [--save-rollback <file>]
    ├── mv <src...> <dst-dir> [--dry-run]
    ├── cp <src...> <dst-dir>
    ├── rm <path...> [--dry-run]
    ├── search-mv <root> <keyword> <dst-dir> [--type ...] [--ext ...] [--dry-run]
    ├── flatten <dir> [--dry-run] [--keep-empty-dirs]
    ├── star <add|remove|list> [path...]
    ├── label <list|create|delete|tag|files> ...
    ├── link <path> [--kind download|video|image]
    ├── upload <local-path> --to <cloud-dir> [--name <remote-name>]
    └── shell
```

### 5.1 自检、配额与认证（Skill 第一跳）

- **`rss2cloud doctor [--check-auth]`**：无副作用输出生效配置来源（`toml_path` / `cookies_path` / `legacy`）、SQLite DB 路径与可写性、代理配置、Cookie 是否存在及来源（脱敏：仅展示键名、端标识、脱敏 UserId 与长度，**绝不输出明文**）；带上 `--check-auth` 时调用 `elevengo.UserGet` 与 `StorageStat` 校验登录态与空间概览。
- **`rss2cloud quota`**：返回当前账号信息（脱敏 UID、VIP 标记）及网盘总容量 / 已用 / 剩余字节数（复用 `UserGet` + `StorageStat`）。
- **`rss2cloud auth status`**：检查 115 登录态有效性；失效返回退出码 `3`（`AUTH_EXPIRED` / `SESSION_KICKED`）。
- **`rss2cloud auth login`**：显式二维码登录并落盘 Cookie（替代根命令隐式 `-q`）。在 `--non-interactive` 模式下直接返回退出码 `2`（`NON_INTERACTIVE_UNSUPPORTED`）。
- **`rss2cloud auth import --stdin [--verify]`**：从 stdin 读取标准 Cookie header（校验必须包含 `UID`、`CID`、`SEID`），原子写入 `auth.cookies_file`（或默认 `.cookies` 文件），不改写 `config.toml` 注释；若 `config.toml` 已配置内联 `auth.cookies`，非交互模式直接返回退出码 `2`（`CONFIG_ERROR`）并提示迁移至 `auth.cookies_file`。可选 `--verify` 在落盘前后执行 `UserGet` 验证。输出脱敏元数据 `{ "keys": [...], "user_id_masked": "...", "target_file": "...", "verified": true }`。
- **`rss2cloud config show`**：输出合并优先级（CLI > TOML > Legacy > Defaults）后的最终生效配置，`auth.cookies` 与 `sites.*.headers` 中 `Cookie`/`Authorization` 等敏感值自动脱敏。

### 5.2 RSS 订阅闭环

- **`rss2cloud rss list [--site <host>]`**：列出已配置订阅及其 `name / site / url / cid / savepath / filter / exclude / expiration`。
- **`rss2cloud rss preview [url | --name <name> | --all]`**：只抓取解析、应用 `filter`/`exclude` 与本地去重检查，**不投递 115**，返回每个订阅的 `fetched / matched / filtered / skipped_cached` 与条目预览（供 Agent 辅助调优过滤规则）。
- **`rss2cloud rss run [url | --name <name> | --all] [--dry-run]`**：执行投递（`--dry-run` 等价于不投递但走完整校验链），返回结构化汇总：
  - 每个订阅：`name / url / fetched / filtered / skipped_cached / submitted / rejected / errors`
  - 总体：任一订阅发生错误时，保留全部已执行结果并**返回非 `0` 退出码**。
- **向后兼容**：直接运行 `rss2cloud` 或 `rss2cloud -u <url>` 内部复用 `rss run` 逻辑，消除原静默退出 `0`。

### 5.3 磁链、离线任务与历史

- **`rss2cloud magnet [link...] [-l <link>] [--text <file>] [--stdin] [--cid <id> | --dir <cloud-path>] [--savepath <name>] [--dry-run]`**：
  - 支持多位置参数与 `--stdin` 批量输入（逐行过滤空行）。
  - `--dir <cloud-path>` 与 `--cid <id>` 互斥，前者自动经 `cloudfs.Session.Resolve()` 解析为目标目录 ID。
  - JSON 返回 `submitted / rejected / hashes / target_cid / savepath`；提交失败不再静默吞错。
- **`rss2cloud task list [-n <limit>] [-s <status>] [--full-name]`**（保留 `rss2cloud task` 作为默认等价入口）：
  - JSON 输出对齐 `elevengo.OfflineTask` 实际字段：`info_hash / name / size / status / percent / url / file_id`（不包含 SDK 未提供的 `save_dir_id`），同时包含 `count / total / truncated`，不默认删 tag 或截断名称。
- **`rss2cloud task delete <hash...> [--delete-files --yes]`**：
  - 基于 `elevengo.OfflineDelete` 删除指定离线任务；带 `--delete-files` 时必须同时显式传 `--yes`（非交互模式下缺失则返回退出码 `2`）。
- **`rss2cloud task clear --type <enum> [--dry-run] [--yes]`**：
  - 命名枚举取代裸数字：`done`、`all`、`failed`、`running`、`done-and-delete`、`all-and-delete`（对应 `elevengo.OfflineClear` 与 `115Life` `CloudClearFlag`）。
  - `done-and-delete`、`all-and-delete` 在非交互模式下强制要求 `--yes`。
  - 保留根命令 `--clear-task-type` 作为兼容入口并标记 `Deprecated`。
- **`rss2cloud history [--limit <N>] [--name <feed>] [--query <keyword>] [--full-name]`**：
  - 补齐 `--json` 输出（含 `count / total / truncated`）与标题关键词筛选。

### 5.4 云盘文件系统收口（`fs`）

所有 `fs` 子命令在 `--json` 下统一使用第 4.3 节 Envelope（无旧裸 JSON 兼容分支）。

- **`fs search <root> <keyword>`**：直接暴露已实现的 `Session.Search()`。
  - `--type` 支持名称与数字：`all|0`、`doc|1`、`image|2`、`audio|3`、`video|4`、`archive|5`、`app|software|6`、`book|7`（注：`elevengo/option.FileListOptions` 无 `OnlyBook()` 辅助方法，但 `Type int` 字段可导出并直接透传，实现上直接赋值 `listOpt.Type = 7`）。
  - **`--type` 与 `--ext` 互斥**：不仅 `p115/filesystem.go:180-201` 当前为互斥分支，`elevengo/file.go:158-162` 底层本身也以 `if i.type_ >= 0 { SetFileType } else { SetFileExtension }` 互斥透传。CLI 显式规定同时传入 `--ext` 与非 `all`/`0` 的 `--type` 时返回退出码 `2`（`INVALID_ARGS`），禁止静默忽略参数。
  - 支持 `--include-dirs`、`--limit <N>`；JSON `data` 含 `count / total / truncated`。
- **`fs ls [path]`**：新增 `--dirs-only` / `--files-only`（互斥）、`--sort <name|size>`、`--limit <N>`，控制大目录返回体量；JSON `data` 含 `count / total / truncated`。
- **`fs mkdir [-p|--parents] <path...>`**：支持递归创建多级目录，返回新建或最终确认的 `Entry` 列表。
- **`fs batch-rename (--map <file> | --stdin) [--dry-run] [--save-rollback <file>]`**：
  - 基于 `elevengo.FileBatchRename(nameMap)` 一次请求完成批量改名，极大降低番剧/资料库整理请求数与风控概率。
  - 输入 JSON（数组或映射）：

```json
[
  { "path": "/anime/ep1.mkv", "new_name": "[Show] 01.mkv" },
  { "id": "2900001234", "new_name": "[Show] 02.mkv" }
]
```

  - 支持按 `path`（经 `Session.Resolve` 解析）或直接按 `id` 指定对象；对 `new_name` 执行 `validateBaseName`、目标父目录重名预检，并显式拦截**同目录换名环/链**（如 `a→b, b→a` 或 `a→b, b→c` 中与源名碰撞）。注：按 `id` 提交时需逐项 `FileGet` 获取 `old_name` 与 `parent_id` 才能生成 `rollback` 与预检，建议优先按 `path` 同目录提交以复用目录缓存。
  - 输出包含 `applied / skipped / conflicts / rollback`（其中 `rollback` 为 `{ "<id>": "<old_name>" }`，传入 `--save-rollback <file>` 时同步落盘以便反向回滚）。
- **`fs mv <src...> <dst-dir> [--dry-run]`**：在 `Session.Mv` 中抽离统一规划函数，先 `List(targetDir)` 对所有源做前置同名/类型冲突预检（确保 `--dry-run` 与实执行共用同一规划），并结构化返回 `conflict_kind`（`file_file` / `dir_dir` / `file_dir` / `dir_file`）与待移动清单。
- **`fs rm <path...> [--dry-run]`**：常规删除进入 115 回收站（可逆）；`--json` 返回 `dry_run` 与已删/待删条目明细（`id / name / parent_id / type / size`），不再空 stdout。
- **`fs search-mv <root> <keyword> <dst-dir> [--type ...] [--ext ...] [--dry-run]`**：同步补齐 readable `--type`（`0..7`，与 `--ext` 互斥）与 `--dry-run`；JSON 返回 `matched / moved / skipped / conflicts` 条目明细。
- **`fs flatten <dir> [--dry-run] [--keep-empty-dirs]`**：在现有 `FlattenResult` 基础上，`--json` 明确输出 `planned_moves / planned_removals / moved / removed_dirs` 具体条目列表，不再只输出数量。
- **`fs star <add|remove|list> [path...]`**：基于 `elevengo.FileSetStar` / `FileWithStar` 管理星标，便于 Agent 标记待处理/重点文件。
- **`fs label <list|create|delete|tag|files> ...`**：基于 `elevengo.Label*` / `FileSetLabels` / `FileWithLabel` 提供标签管理与按标签检索。
- **`fs link <path> [--kind download|video|image] [--include-cookie]`**：基于 `DownloadCreateTicket` / `VideoCreateTicket` / `ImageGetUrl` 返回受控地址与有效期提示（仅输出票据，不下载文件体）。因 `elevengo.DownloadTicket.Headers` / `VideoTicket.Headers` 会携带明文 `Cookie`（`ImageGetUrl` 无需 Cookie），**默认屏蔽 `Cookie` header**，仅输出 `url`、非敏感 header（如 `User-Agent`）与 `requires_cookie: true`；仅在显式传入 `--include-cookie`（且经用户授权）时才输出 `Cookie`。
- **`fs upload <local-path> --to <cloud-dir> [--name <remote-name>]`**：衔接 [upload-implementation.md](./proposals/upload-implementation.md) 的 Phase 1 + Phase 2（≤200MB `UploadSample` + ≤5GB `UploadCreateTicket` 标准库 HTTP PUT），零新增外部依赖，支持返回上传后 `Entry`。
- **`fs shell`**：仅面向人类交互使用；检测到非 TTY 时以退出码 `2`（`NON_INTERACTIVE_UNSUPPORTED`）退出，不再返回 `0`。

---

## 6. 风险分级与安全护栏

基于 115 回收站与批量回滚特性，将命令按真实风险分为三档，兼顾安全性与 Agent 执行效率：

| 风险等级 | 命令范围 | 护栏要求 |
| --- | --- | --- |
| **只读探查**（无副作用） | `doctor`、`quota`、`auth status`、`config show`、`rss list`、`rss preview`、`task list`、`history`、`fs pwd/ls/stat/search/link`、`fs star list`、`fs label list/files` | Agent 可自由调用；绝不泄漏明文 Cookie；大列表支持 `--limit`。 |
| **可逆 / 常规写操作** | `fs rm`（进回收站）、`fs batch-rename`、`fs mv`、`fs search-mv`、`fs flatten`、`fs mkdir`、`fs rename`、`fs cp`、`fs star add/remove`、`fs label create/delete/tag`、`fs upload`、`magnet`、`rss run`、`task delete`（仅删任务记录） | 默认不要求 `--yes`；高频整理与删除命令必须支持 `--dry-run` 并返回结构化回执；`batch-rename` 支持 `--save-rollback`。 |
| **不可逆 / 高影响操作** | `task clear --type done-and-delete \| all-and-delete`、`task delete --delete-files` | 非交互模式下**强制要求 `--yes`**，缺参直接返回退出码 `2`（`CONFIRMATION_REQUIRED`）。 |

---

## 7. 代码模块改动映射

| 模块 | 主要改动点 | 关联文件 |
| --- | --- | --- |
| `config/` | 支持显式 `--config <path>`；增加敏感字段脱敏导出（供 `config show` / `doctor` 使用）；增加 `cookies_file` 原子写回能力（供 `auth login` / `auth import` 使用，不破坏 `config.toml` 注释）及内联 `auth.cookies` 冲突检测。 | `config/config.go`、`config/paths.go`、`config/toml.go` |
| `rsssite/` | 消除 `ReadRssConfigDict()` 中绕过 CLI `--config` 的隐式 `config.LoadWithOptions(config.CLIParams{}, ...)` 调用，改为显式接收已解析配置；将 `rsssite/rsssite.go:98` 的 `regexp2.MustCompile` 改为 `regexp2.Compile` 返回错误，映射为 `CONFIG_ERROR`（退出码 `2`），防止非法正则 panic。 | `rsssite/rssconfig.go`、`rsssite/rsssite.go` |
| `p115/` | 消除 `LoadCookiesWithError` / `determineCookieSavePath` 中的隐式全局配置读取；改造 `addCloudTasks`、`AddRssUrlTask`、`ExecuteAllRssTask`、`AddMagnetTask` 返回结构化结果与 `error`（消除静默退出 `0`）；修复 `Search` 支持 `type=7`；补充 `UserGet`、`StorageStat`、`OfflineDelete`、`FileBatchRename`、`FileSetStar`/`FileWithStar`、`Label*`、票据获取与 Phase 1+2 上传适配；识别 `ErrCaptchaRequired`（`911`）及可选通过 `option.Agent().WithHttpClient(plugin.HttpClient)` 旁路嗅探 `verify_url` 与 `error_type="war"`（无需 fork `elevengo`）；实现进程内带 jitter 的自适应限流退避，并**下沉操作层限流至 `p115.FileSystem` 内部统一入口**。 | `p115/p115.go`、`p115/filesystem.go`、`p115/upload.go`（新增） |
| `cloudfs/` | 延续 [cloudfs-contract.md](./cloudfs-contract.md) 组合接口风格，按需新增 `BatchRenamer`、`Starrer`、`Labeler`、`LinkProvider`、`Uploader` 等可选能力接口，保持既有 `Driver` 门面稳定；因现有 `cloudfs/ratelimit.go` 仅靠 `rateLimitedSearcher` 单点包装，**避免再为新可选接口叠加外层装饰器**（防止类型断言穿透失败或组合爆炸），改由 `p115.FileSystem` 内部统一限流（或统一调用守卫）；`Session.Mv` 抽离冲突预检规划函数；扩展部分成功上下文与错误哨兵。 | `cloudfs/driver.go`、`cloudfs/errors.go`、`cloudfs/ratelimit.go`、`cloudfs/session.go`、`cloudfs/session_search.go`、`cloudfs/session_flatten.go` |
| `cmd/` | 将 `--json` / `--config` / `--non-interactive` / `--quiet` 提升至 `rootCmd`；开启 `SilenceErrors: true` 与 `SilenceUsage: true`，子命令迁移 `RunE`，消除 `log.Fatalln` / 直接 `os.Exit`；`Execute()` 前预扫描 `os.Args` 判断 `--json`；建立统一输出与退出码中心（Envelope 序列化、0–6 退出码映射、`error.details.partial`、stderr 日志路由）；移除 `fs` 既有裸 JSON 输出分支；新增/完善 `doctor`、`quota`、`auth`、`config`、`rss`、`magnet`、`task`、`history`、`fs` 各子命令；修复 `fs shell` 非 TTY 退出码。 | `cmd/rss2cloud.go`、`cmd/fs.go`、`cmd/fs_output.go`、`cmd/fs_rm.go`、`cmd/fs_flatten.go`、`cmd/fs_search_mv.go`、`cmd/fs_shell.go`、`cmd/task.go`、`cmd/history.go` 及新增子命令文件 |

---

## 8. 分阶段落地路线与验收清单

### 8.1 Phase A：底座契约与风控硬化（✅ 已落地，commit `1326f12`）

**目标**：建立可靠、无歧义的机器调用底线，杜绝静默失败与风控死循环。

- **范围**：
  - 全局持久化 flags：`--json`、`--config`（消除 `p115`/`rsssite` 隐式全局配置读取）、`--non-interactive`、`--quiet`。
  - `rootCmd` 开启 `SilenceErrors` / `SilenceUsage`、全面迁移 `RunE`、消除 `log.Fatalln` / 直接 `os.Exit`；`Execute()` 前预扫描 `os.Args` 判定 `--json`。
  - 统一 JSON Envelope（含部分成功 `error.details.partial`）与 0–6 退出码映射中心；stdout/stderr 严格分离。
  - 所有既有 `fs` 子命令 `--json` 切换至统一 Envelope（不保留裸 JSON）。
  - 改造 `p115` 投递函数返回结构化结果与 `error`，消除 RSS / `magnet` 静默退出 `0`；修复 `rsssite` 非法正则 panic（改为返回 `CONFIG_ERROR`）。
  - 补齐 `task`、`history`、`magnet`、`fs rm` JSON 输出，修复 `fs shell` 非 TTY 返回非 `0`。
  - 在 `p115` 层识别认证失效与 `ErrCaptchaRequired`（`911` → 退出码 `6`，`details.verify_url` 为可选增强；`error_type="war"` 为可选增强），并加入进程内带 ±25% jitter 的自适应退避与 `retry_after_ms` 输出。
- **验收标准**：
  - 所有 `--json` 调用无论成功或失败（含未知 flag 在 `--json` 之前的情况），stdout 均为单个合法 JSON 对象，且退出码与 `ok` / `error.code` 一一对应。
  - 显式传入 `--config <path>` 时，`auth`、`rss`、`fs`、`task` 均严格生效同一份配置。
  - RSS/磁链投递或批量 `mv`/`rm` 中途失败时返回非 `0`，且 `error.details.partial` 完整记录已生效项与失败点。
  - 命中 `ErrCaptchaRequired`（`911`）时返回退出码 `6`、`retryable: false` 与 `details.hint`（旁路拦截到 URL 时同时返回 `details.verify_url`）。
  - `fs shell` 在管道/非 TTY 下返回退出码 `2`。

### 8.2 Phase B：榨干 `elevengo` 已有能力闭环（拆分为 B1 / B2）

**目标**：零新增外部 SDK 依赖，拆分为两步交付，降低单次变更风险。

#### Phase B1：Agent 主闭环（✅ 已落地，commit `48519f2`）

- **范围**：
  - 自检与账号：`doctor [--check-auth]`、`quota`（与 `doctor --check-auth` 复用 `UserGet` + `StorageStat`）、`auth status`、`auth login`、`auth import --stdin [--verify]`（拦截内联 `auth.cookies` 冲突）、`config show`。
  - RSS 与离线：`rss list / preview / run`、`magnet --dir / --stdin / --dry-run`、`task delete`、`task clear`（命名枚举 + `--yes`）、`history --query`。
  - 文件系统核心：`fs search`（含 `type=0..7`，与 `--ext` 互斥）、`fs ls` 过滤/排序/limit（含 `truncated`）、`fs mkdir -p`、`fs batch-rename`（含 `--dry-run`、环/链预检与 rollback）、`fs mv` 统一冲突预检明细、`fs search-mv --dry-run`、`fs rm --dry-run`、`fs flatten --json` 条目明细。
- **验收标准**：
  - 可完成 `<your-cookie-extractor> | rss2cloud auth import --stdin --verify --json` 全链路且无明文泄漏；存在内联 `auth.cookies` 时非交互模式稳定返回退出码 `2`。
  - 所有“查-审-改”路径（`rss preview -> run`、`fs search -> batch-rename --dry-run -> batch-rename`、`fs flatten --dry-run -> flatten`、`fs search-mv --dry-run -> search-mv`）均可仅凭 JSON 输出驱动。
  - `task clear --type done-and-delete` 与 `task delete --delete-files` 在非交互模式下缺 `--yes` 时稳定返回退出码 `2`。
  - `fs search` 同时传入 `--ext` 与非 `all`/`0` 的 `--type` 时稳定返回退出码 `2`。

#### Phase B2：115 扩展域（✅ 已落地，commit `dea6996`）

- **范围**：在完成操作层限流下沉（避免 `RateLimitedDriver` 装饰器组合爆炸）后，补齐 `fs star`、`fs label`、`fs link`（默认脱敏 `Cookie`）与 `fs upload`（衔接 [upload-implementation.md](./proposals/upload-implementation.md) Phase 1+2，≤5GB）。
- **验收标准**：
  - 新增可选接口均通过统一操作层限流且类型断言不丢失。
  - `fs link` 默认不输出明文 `Cookie` header，返回 `requires_cookie: true`。
  - `fs upload` 在 ≤200MB 与 ≤5GB 路径下均可返回真实 `Entry` JSON。

### 8.3 Phase C：文档收口与 Agent Skill 撰写（✅ 已落地）

**目标**：将稳定契约封装为低 Token 成本、高执行确定性的 [SKILL.md](../skills/rss2cloud/SKILL.md)。

- **核心内容大纲**：
  - 启动前 Preflight 流程（`doctor --check-auth --json`）。
  - 统一“查 → 审（`--dry-run`）→ 改 → 核验”安全范式。
  - 退出码 `0–6` 恢复剧本（重点固化 `5` 退避等待与 `6` 立即熔断人工处理）。
  - 与外部 Cookie 提取工具的 `auth import --stdin` 协作说明。
  - 高频任务模板（RSS 规则调优、批量重命名整理、目录扁平化、磁链按目录投递）。
  - 明确禁用 `fs shell` 进行自动化调用。

### 8.4 Phase D：115 低层协议扩展（暂缓 / 远期演进路线）

以下能力在 `elevengo` 高层 API 中尚未封装，本期**暂缓实施**；后续确有需求时，统一经 `elevengo.LowlevelClient()` 接入，复用同一份会话、Cookie、代理与限流层：

- **`recycle`（回收站 Undo 层）**：`list`、`revert`、`purge --yes`、`clean --yes`。
- **`share`（分享链接工作流）**：`inspect`、`save --dry-run`、`create`、`list`、`cancel`。
- **`task` 增强**：`quota`、`retry <hash...>`、`add-torrent <file.torrent>`。
- **`fs` 高阶整理**：`dedup <dir>`（查重）、`extract <archive-path> --to <dir>`（云端解压）。

---

## 9. 一句话总结

本设计在不引入新 115 SDK、不绑定 115 桌面客户端私有原生库的前提下，以**统一 JSON 信封 + 0–6 语义化退出码（含风控熔断码 `6`）+ 自适应退避**夯实底座，并通过暴露 `elevengo` 已有高层能力形成完整的“先查后改 + 可回滚/防误删”CLI 闭环；Cookie 提取继续由外部工具通过 `auth import --stdin` 协作完成，Phase D 高阶协议扩展按需暂缓。

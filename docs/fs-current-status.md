# `fs/cloudfs` 当前实现状态

## 1. 文档目的

本文记录仓库当前已经落地的 `cloudfs`、115 provider、`rss2cloud fs` 一次性命令、`fs shell` 及面向 Agent / Skill 的 CLI 契约状态。

它的作用不是替代设计文档，而是回答两个更现实的问题：

1. 当前代码已经做到什么程度。
2. 哪些配置或能力仍然是保留位、验证项或待收口项。

## 2. 当前总体结论

`Phase A`（底座契约与风控硬化）、`Phase B1`（Agent 主闭环）、`Phase B2`（115 扩展域）及 `Phase C`（文档与 `SKILL.md`）均已落地：

1. 全局已统一 `--json` Envelope、`--config` 隔离加载、`--non-interactive`、`--quiet` 与 `0–6` 语义化退出码。
2. `cloudfs` 与 `p115.FileSystem` 已支持路径解析、`cwd`、目录缓存、内部下沉的操作层限流、冲突预检、批量重命名、星标、标签、受控直链及 `<=5 GiB` 上传。
3. 离线/RSS 侧已消除静默吞错，并补齐 `doctor`、`quota`、`auth status/login/import`、`config show`、`rss list/preview/run`、`task list/delete/clear`、`history --query`。
4. 通用 Agent Skill 已沉淀在 [skills/rss2cloud/SKILL.md](../skills/rss2cloud/SKILL.md)。

## 3. `cloudfs` 当前状态

当前已经落地：

- `Entry` / `EntryType` / `Label` / `LinkKind` / `LinkResult`
- 基础组合接口：
  - `Reader`、`Mkdirer`、`Renamer`、`Mover`、`Copier`、`Remover`
- 聚合门面：
  - `Driver`
- 可选扩展接口：
  - `Searcher`
  - `BatchRenamer`
  - `Starrer`
  - `Labeler`
  - `LinkProvider`
  - `Uploader`
- 稳定错误语义与结构化错误：
  - `ErrNotFound`、`ErrNotDirectory`、`ErrAlreadyExists`、`ErrInvalidPath`、`ErrInvalidName`、`ErrAmbiguousPath`、`ErrUnsupported`、`ErrRateLimited`、`ErrProviderFailure`
  - `ErrAuthRequired`、`ErrAuthExpired`、`ErrSessionKicked`、`ErrSecurityVerification`、`ErrMoveConflict`
  - `ErrUploadNothing`、`ErrUploadTooLarge`
  - `PartialError`、`MoveConflictError`（`file_file` / `dir_dir` / `file_dir` / `dir_file`）

`Session` 当前已经支持：

- `Pwd` / `Cwd` / `Resolve` / `Cd` / `Stat` / `Ls`
- `Mkdir` / `MkdirAll` / `Rename` / `BatchRename`（含同目录换名环/链预检与 rollback 映射）
- `PlanMv` / `Mv` / `Cp` / `RmEntries` / `Rm`
- `Search` / `PlanSearchMove` / `SearchMove`
- `Flatten`
- `SetStar` / `ListStarred`
- `ListLabels` / `CreateLabel` / `DeleteLabel` / `SetLabels` / `ListByLabel`
- `GetLink`
- `Upload`
- 目录列表缓存与 `Refresh()` 主动清空缓存

## 4. 115 provider 当前状态

当前 `p115.FileSystem` 已经实现：

- `Root`、`Stat`、`List`、`Lookup`、`Mkdir`、`Rename`、`BatchRename`、`Move`、`Copy`、`Delete`、`Search`（含 `type=0..7`）
- `SetStar`、`ListStarred`
- `ListLabels`、`CreateLabel`、`DeleteLabel`、`SetLabels`、`ListByLabel`
- `GetLink`（`download` / `video` / `image`）
- `Upload`（Phase 1 `<=200 MiB` `UploadSample` + Phase 2 `<=5 GiB` `UploadCreateTicket` 标准库 HTTP PUT）

架构与配置状态：

- `root-id`：已生效。
- `operation-rate-limit`：已下沉到 `p115.FileSystem` 内部 `waitLimit(ctx)` 统一执行，避免外层装饰器掩盖可选组合接口。
- 进程内自适应退避：`AdaptiveThrottle`（`p115/throttle.go`）负责单次命令内的短预算指数退避与 ±25% jitter；跨进程退避通过退出码 `5` + `error.retry_after_ms` 交由调用方编排。
- `page-size`：仍是预留位（`elevengo` 高层接口不提供逐次分页大小控制）。

## 5. `rss2cloud fs` 当前命令集

- 查询与导航：`pwd`、`stat`、`ls`（`--dirs-only` / `--files-only` / `--sort name|size` / `--limit`）、`search`（`--type` `0..7` 或名称，与 `--ext` 互斥 / `--include-dirs` / `--limit`）
- 写入与整理：`mkdir`（`-p`/`--parents`、多路径）、`rename`、`batch-rename`（`--map` / `--stdin` / `--dry-run` / `--save-rollback`）、`mv`（`--dry-run` + 冲突分类）、`cp`、`rm`（`--dry-run` + 已删明细）、`search-mv`（`search_mv` 别名、`--type` / `--ext` / `--dry-run`）、`flatten`（`--dry-run` / `--keep-empty-dirs` + 条目级明细）
- 扩展能力：`star`（`add` / `remove` / `list`）、`label`（`list` / `create` / `delete` / `tag` / `files`）、`link`（`--kind` / 默认屏蔽 `Cookie` / 显式 `--include-cookie`）、`upload`（`--to` / `--name`，`<=5 GiB`）
- 交互式终端：`shell`（仅面向人类；非 TTY 或 `--non-interactive` 返回退出码 `2`）

全局持久化 Flag（挂于 `rootCmd`）：`--json`、`--config`、`--non-interactive`、`--quiet`、`--no-cache`。

## 6. 当前未完成 / 暂缓项

1. **Phase D（远期低层协议扩展，暂缓）**：`recycle`（回收站查看/还原/彻底清理）、`share`（分享预览/转存/创建）、`task quota/retry/add-torrent`、`fs dedup`、`fs extract`。
2. **`>5 GiB` 分片上传（Phase 3）**：尚未引入 `aliyun-oss-go-sdk`。
3. **真实账号回归验证报告**：仍待基于真实 115 账号补充验证记录。
4. **`page-size` 实际分页控制**：受限于 `elevengo` 高层 API，仍为预留配置。

## 7. 阅读建议

1. 了解当前落地范围：先看本文。
2. 使用或集成 Agent Skill：直接看 [skills/rss2cloud/SKILL.md](../skills/rss2cloud/SKILL.md)。
3. 了解完整机器契约与决策背景：看 [agent-cli-and-skill-design.md](./agent-cli-and-skill-design.md)。

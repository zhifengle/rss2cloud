# v0.4.0

## 变动

### 命令精简
- `doctor`、`quota`、`config show`、`auth status` 合并为 `status [--local] [--show-config]`；`rss preview` 并入 `rss run --dry-run`；`fs batch-rename` 并入 `fs rename --map/--stdin`；`status` 对代理凭据与 RSS URL 敏感参数脱敏。
- 删除 `fs pwd`、`fs search-mv`、`fs star`、`fs label` 及对应接口，以及无效参数 `--page-size`、`--op-rate-limit-*`、`fs rm --force`；无子命令的 `fs`、`rss`、`auth` 直接显示帮助。

### `fs` 能力与缓存
- `fs` 目标与 `magnet --dir` 支持 `id:<fid>` 直达（未命中缓存时回退 `Stat`），写入类操作拒绝根目录作为源。
- `mv / cp / rm / flatten` 改用 115 批量接口（50 项/批）；`rm / mv / cp` 先解析目标后执行，路径错误零副作用；`flatten` 自底向上删除空目录；删除目录时清空缓存 scope。
- 新增 SQLite 目录缓存 `fs_dir_cache`（按 `115:<UID>:<rootID>` 隔离，默认 30s，`--cache-ttl` 替代 `--list-cache-ttl`，`0`/`--no-cache` 关闭）；缓存 115 客户端版本号 24h。
- 启动前校验 `UID/CID/SEID`；`fs shell` 的 cwd 改为按目录链跟踪，使用 `id:<fid>` 移走或删除 cwd 时正确回退根目录。

### 文档
- 删除过时的设计与提案文档，重写 `docs/architecture.md`，用法统一收敛到 `docs/cli-usage.md`，同步更新 `docs/README.md` 与 `SKILL.md`。

# v0.3.0

## 变动

### 统一 CLI 机器契约与风控硬化
- 新增全局持久化参数 `--json`、`--config <path>`、`--non-interactive`、`--quiet`；所有命令在 `--json` 模式下统一输出标准 JSON Envelope（stdout 仅输出单个 JSON 对象，日志统一写入 stderr）。
- 建立 `0–6` 语义化退出码与错误分类，覆盖参数/配置错误（`2`）、认证失效（`3`）、目标冲突（`4`）、限流退避（`5`）及 115 安全验证挑战熔断（`6`），并在批量操作中途失败时通过 `error.details.partial` 返回已生效条目。
- 消除 RSS 与 `magnet` 提交失败静默返回退出码 `0` 的问题；修复非 TTY 环境下 `fs shell` 返回 `0` 以及非法正则导致 panic 的问题。
- 新增 `p115` 进程内带抖动自适应退避限流（覆盖文件读写、离线任务与账号查询），并将操作层限流下沉至 `p115.FileSystem` 内部。

### 新增 CLI 命令与能力
- 诊断、配额与认证：新增 `doctor [--check-auth]`、`quota`、`auth status`、`auth login`、`auth import --stdin [--verify]`（原子写盘且无明文回显）与 `config show`（自动脱敏）。
- RSS 与离线任务：新增 `rss list / preview / run`、`magnet --dir / --stdin / --dry-run`、`task delete`、`task clear`（命名枚举，破坏性删除强制要求 `--yes`）与 `history --query`。
- 云盘文件管理（`fs`）：新增 `fs search`（支持 `--type 0..7` 名称或数字，与 `--ext` 互斥）、`fs ls` 过滤/排序/条数限制、`fs mkdir -p`、`fs batch-rename`（含重名与换名环预检及 `--save-rollback`）、`fs mv / rm / search-mv --dry-run`、`fs flatten --json` 条目明细、`fs star`、`fs label`、`fs link`（默认屏蔽 Cookie，显式 `--include-cookie` 才输出）以及 `fs upload`（支持 `<=5 GiB` 上传）。

### Agent Skill 与文档
- 新增面向 AI Agent 的标准技能文件 `skills/rss2cloud/SKILL.md` 及 `.claude-plugin/` 插件市场清单，支持通过 `npx skills add` 和 Claude Code `/plugin` 安装。
- 精简根目录 `README.md`，新增 `docs/cli-usage.md` 并整理完善 `docs/` 文档目录。

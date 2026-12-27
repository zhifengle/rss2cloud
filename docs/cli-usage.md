# CLI 使用指南

本文档汇集 `rss2cloud` 全部子命令的日常用法与示例；配置项细节见 [配置文件说明](./config-files.md)，`fs` 路径语义见 [路径与命令语义规范](./fs-path-and-cli-spec.md)，机器契约与 Agent 集成见 [skills/rss2cloud/SKILL.md](../skills/rss2cloud/SKILL.md)。

## 全局参数

以下持久化参数适用于所有子命令：

| 参数 | 说明 |
| :--- | :--- |
| `--json` | 以统一 JSON Envelope 输出结果（stdout 仅输出单个 JSON 对象，诊断日志走 stderr） |
| `--config <path>` | 显式指定 `config.toml` 路径，覆盖默认查找顺序 |
| `--non-interactive` | 禁止交互确认与二维码扫码等待（非 TTY 环境自动启用） |
| `--quiet` | 压制非必要的 stderr 日志 |
| `--no-cache` | 跳过本地 `db.sqlite` 去重缓存检查 |
| `--cookies <str>` | 临时传入 115 Cookie 字符串（覆盖配置文件） |
| `-r, --rss <path>` | 显式指定传统 `rss.json` 路径 |
| `--chunk-delay` / `--chunk-size` | 控制离线任务分块提交间隔（秒）与每批数量 |
| `--cooldown-min-ms` / `--cooldown-max-ms` | 控制 115 SDK 请求冷却区间（毫秒） |

> 退出码约定：`0` 成功、`1` 通用/上游错误、`2` 参数/配置/确认门禁错误、`3` 认证缺失或失效、`4` 目标冲突/不存在、`5` 限流退避（`retry_after_ms`）、`6` 115 安全验证挑战（需人工完成验证）。

---

## 诊断、配额与认证

```bash
# 检查配置来源、SQLite 可写性、代理与脱敏 Cookie 元数据
rss2cloud doctor

# 附加 115 实时登录态与空间校验
rss2cloud doctor --check-auth --json

# 查看当前账号与云盘容量
rss2cloud quota

# 查看合并优先级后的最终生效配置（敏感字段自动脱敏）
rss2cloud config show

# 交互式二维码登录（原子写入 .cookies）
rss2cloud auth login

# 检查当前登录态是否有效
rss2cloud auth status

# 通过 stdin 管道导入 Cookie（禁止回显明文，--verify 会在写盘前校验登录态）
<cookie-exporter> | rss2cloud auth import --stdin --verify --json
```

> 若 `config.toml` 中存在内联 `auth.cookies`，`auth login` 与 `auth import` 会拒绝执行（退出码 `2`），提示先迁移为 `auth.cookies_file`。

---

## RSS 订阅

```bash
# 列出已配置的 RSS 订阅（可按站点过滤）
rss2cloud rss list
rss2cloud rss list --site mikanani.me

# 仅拉取、过滤并检查本地去重，不提交 115（无需 115 认证）
rss2cloud rss preview --name frieren
rss2cloud rss preview "https://mikanani.me/RSS/Bangumi?bangumiId=2739&subgroupid=12"
rss2cloud rss preview --all

# 执行投递（建议先 --dry-run 校验）
rss2cloud rss run --name frieren --dry-run
rss2cloud rss run --name frieren
rss2cloud rss run --all

# 兼容旧入口：直接运行根命令等价于执行全部 RSS 订阅，-u 仅执行单个 URL
rss2cloud
rss2cloud -u "https://mikanani.me/RSS/Bangumi?bangumiId=2739&subgroupid=12"
```

---

## 磁链投递、离线任务与本地历史

### 磁链提交（`magnet`）

支持位置参数、`-l/--link`、`--text <file>` 与 `--stdin`（逐行读取），并支持直接按云盘路径 `--dir` 自动解析目录 ID（与 `--cid` 互斥）：

```bash
# 直接按云盘目录投递（推荐先 --dry-run 校验路径）
rss2cloud magnet "magnet:?xt=urn:btih:..." --dir /anime/show --dry-run
rss2cloud magnet "magnet:?xt=urn:btih:..." --dir /anime/show

# 按 cid 与多级 savepath 投递
rss2cloud magnet --link "magnet:?xt=urn:btih:..." --cid 12345 --savepath "文件夹/子目录"

# 从文本文件或 stdin 批量投递
rss2cloud magnet --text magnet.txt --dir /anime/inbox
cat links.txt | rss2cloud magnet --stdin --dir /anime/inbox --json
```

### 离线任务管理（`task`）

```bash
# 列出 115 实时离线任务（rss2cloud task 等价于 rss2cloud task list）
rss2cloud task list -n 20 -s running
rss2cloud task list --full-name --json

# 按 info hash 删除离线任务记录；同时删除网盘文件必须显式传 --yes
rss2cloud task delete <info-hash>
rss2cloud task delete <info-hash> --delete-files --yes

# 按命名类型清理离线任务（done|all|failed|running|done-and-delete|all-and-delete）
rss2cloud task clear --type done
rss2cloud task clear --type done-and-delete --dry-run
rss2cloud task clear --type done-and-delete --yes
```

> 根命令 `--clear-task-type 1-6` 仍保留向后兼容（标记 Deprecated），其中 `5`/`6` 在非交互模式下会被拦截并提示改用 `task clear`。

### 本地投递历史（`history`）

```bash
# 查看本地 db.sqlite 最近 20 条记录
rss2cloud history

# 按订阅名称与标题关键词过滤
rss2cloud history -n 50 --name "VCB-Studio" --query "1080p" --full-name
rss2cloud history --query "Frieren" --json
```

---

## 云盘文件管理（`fs`）

`fs` 共享参数：`--cwd <dir>`、`--root-id <id>`、`--op-rate-limit-min-ms` / `--op-rate-limit-max-ms`、`--list-cache-ttl <duration>`（默认 `5s`，`0` 关闭缓存）。

### 查询与浏览

```bash
rss2cloud fs pwd
rss2cloud fs stat /anime/episode.mkv
rss2cloud fs ls /anime --dirs-only --sort name --limit 50
rss2cloud fs ls /anime --files-only --sort size --limit 20

# 只读搜索：--type 支持 all|doc|image|audio|video|archive|app|book 或 0-7（与 --ext 互斥）
rss2cloud fs search /anime "Frieren" --type video --limit 50
rss2cloud fs search /anime "Frieren" --ext mkv --include-dirs
```

### 目录与整理操作

```bash
# 创建单级或多级目录（支持多路径）
rss2cloud fs mkdir /anime/inbox
rss2cloud fs mkdir -p /anime/2026/show /anime/2026/ova

# 重命名、移动、复制与删除（115 删除默认移入回收站）
rss2cloud fs rename /anime/old.mkv new.mkv
rss2cloud fs mv /anime/a.mkv /anime/b.mkv /anime/archive --dry-run
rss2cloud fs mv /anime/a.mkv /anime/b.mkv /anime/archive
rss2cloud fs cp /anime/a.mkv /anime/backup
rss2cloud fs rm /anime/tmp.txt --dry-run
rss2cloud fs rm /anime/tmp.txt

# 批量重命名（内置同目录重名与换名环预检，支持导出回滚映射）
rss2cloud fs batch-rename --map rename.json --dry-run --json
rss2cloud fs batch-rename --map rename.json --save-rollback rollback.json --json
rss2cloud fs batch-rename --map rollback.json --json

# 搜索并移动（search_mv 为兼容别名，--type 与 --ext 互斥）
rss2cloud fs search-mv /inbox "Show" /anime/show --type video --dry-run
rss2cloud fs search-mv /inbox "Show" /anime/show --ext mkv

# 目录扁平化（默认清理变空的子目录，可加 --keep-empty-dirs 保留）
rss2cloud fs flatten /anime/pack --dry-run
rss2cloud fs flatten /anime/pack
```

### 星标、标签、直链与上传

```bash
# 星标管理
rss2cloud fs star add /anime/show/ep01.mkv
rss2cloud fs star remove /anime/show/ep01.mkv
rss2cloud fs star list --limit 50

# 标签管理（颜色可选 blank|red|orange|yellow|green|blue|purple|gray）
rss2cloud fs label list
rss2cloud fs label create watching --color blue
rss2cloud fs label tag /anime/show/ep01.mkv watching
rss2cloud fs label tag /anime/show/ep01.mkv --clear
rss2cloud fs label files watching --limit 50
rss2cloud fs label delete watching

# 获取下载/播放/图片票据（默认屏蔽 Cookie header，显式传 --include-cookie 才输出）
rss2cloud fs link /anime/show/ep01.mkv --kind download --json
rss2cloud fs link /anime/show/ep01.mkv --kind video --json
rss2cloud fs link /anime/cover.jpg --kind image --json

# 上传本地文件（支持 <=200 MiB 直传与 <=5 GiB OSS PUT 上传）
rss2cloud fs upload ./ep01.mkv --to /anime/2026/show
rss2cloud fs upload ./ep01.mkv --to /anime/2026/show --name "01.mkv" --json
```

### 交互式终端（`fs shell`）

仅面向人类在真实 TTY 终端中连续操作（非 TTY 或 `--non-interactive` 模式下直接以退出码 `2` 退出，不用于自动化）：

```bash
rss2cloud fs shell
rss2cloud fs --list-cache-ttl 5s shell
```

支持命令：`pwd`、`ls`、`cd`、`stat`、`mkdir`、`rename`、`mv`、`cp`、`rm`、`search-mv`（`search_mv`）、`flatten`、`refresh`、`help`、`exit` / `quit`。非 Windows 平台提供 `reeflective/readline` 行编辑与路径补全；Windows 平台使用稳定逐行交互模式。

---

## HTTP 服务模式

```bash
rss2cloud server -p 8115
```

暴露 `POST /add` 批量提交磁链接口：

```bash
curl -X POST http://127.0.0.1:8115/add \
  -H "Content-Type: application/json" \
  -d '{"tasks":["magnet:?xt=urn:btih:xxx"],"cid":"12345","savepath":"文件夹/子目录"}'
```

Linux 生产环境部署请参考 [Linux systemd 安装](./linux-systemd-install.md)。

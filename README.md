# rss2cloud

115 网盘离线下载（RSS / 磁链）与云盘文件管理命令行工具，同时提供 HTTP 服务和 AI Agent Skill。

支持的 RSS 站点：`mikanani.me` / `mikanime.tv`、`nyaa.si` / `sukebei.nyaa.si`、`share.dmhy.org`、`share.acgnx.se` / `share.acgnx.net` / `www.acgnx.se`、`rsshub.app`、`anibt.net`。

## 安装

- **预编译二进制**：从 [Releases](https://github.com/zhifengle/rss2cloud/releases) 下载对应平台版本放入 `PATH`。
- **Linux systemd**：见 [Linux systemd 安装](./docs/linux-systemd-install.md)。
- **源码编译**（Go 1.25+，需启用 CGO）：

```bash
go build -ldflags "-s -w" -o rss2cloud .
```

## 快速开始

1. 在当前目录或 `~/.config/rss2cloud/` 创建 `config.toml`（完整字段及旧版 `rss.json` 兼容说明见 [配置文件说明](./docs/config-files.md)）：

```toml
[auth]
cookies_file = ".cookies"

[database]
path = "db.sqlite"

[[rss]]
site = "mikanani.me"
name = "frieren"
filter = "/简日双语|1080p/"
exclude = "720p"
url = "https://mikanani.me/RSS/Bangumi?bangumiId=2739&subgroupid=12"
```

2. 扫码登录并检查状态：

```bash
rss2cloud auth login
rss2cloud doctor --check-auth
```

3. 预览规则并添加离线任务：

```bash
rss2cloud rss preview --name frieren
rss2cloud rss run --name frieren
```

更多子命令（`magnet`、`task`、`history`、`fs` 文件管理与交互式 `fs shell`、`server`）及全局 `--json` 用法见 [CLI 使用指南](./docs/cli-usage.md)。

## Agent Skill

仓库自带 [`skills/rss2cloud/SKILL.md`](./skills/rss2cloud/SKILL.md) 和 `.claude-plugin/`，可直接在 Claude Code、Codex、Cursor、GitHub Copilot 等支持 [Agent Skills](https://agentskills.io/) 的工具中调用 `rss2cloud`。

### 安装

- **skills CLI**：

```bash
npx skills add zhifengle/rss2cloud --skill rss2cloud -g
# Windows 不使用软链接时可加 --copy
```

- **Claude Code 插件市场**：

```text
/plugin marketplace add zhifengle/rss2cloud
/plugin install rss2cloud@rss2cloud
```

- **手动复制**：将 `skills/rss2cloud/` 复制到 `~/.agents/skills/rss2cloud/`（或项目 `.agents/skills/rss2cloud/`；Claude Code 为 `.claude/skills/rss2cloud/`）。

### 使用说明

- 确保 `rss2cloud` 在 `PATH` 中，且已通过 `config.toml` 配置好认证（建议使用 `auth.cookies_file`，不要内联明文 Cookie）。
- Skill 默认强制使用 `--json` 和 `--dry-run`，自动处理退出码与限流/风控规则；如需在 Cookie 过期时通过外部命令自动刷新，可在本地配置 `RSS2CLOUD_COOKIE_CMD` 或 `skills/rss2cloud/LOCAL.md`（已加入 `.gitignore`）。具体规则见 [`skills/rss2cloud/SKILL.md`](./skills/rss2cloud/SKILL.md)。

## 文档

- [CLI 使用指南](./docs/cli-usage.md)
- [配置文件说明](./docs/config-files.md)
- [Linux systemd 安装](./docs/linux-systemd-install.md)
- [完整文档目录](./docs/README.md)（架构说明、`cloudfs` 契约、设计文档等）

## 相关项目

- 基于 [Nahuimi/elevengo](https://github.com/Nahuimi/elevengo)
- Rust 版本：[rss2pan](https://github.com/zhifengle/rss2pan)

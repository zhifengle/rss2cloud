# `fs shell` Readline 迁移说明

> **状态：已归档维护记录** — 记录 `fs shell` 迁移至 `reeflective/readline` 的背景与跨平台差异；现行命令规范见 [路径与命令语义规范](../fs-path-and-cli-spec.md)。

本文记录 `rss2cloud fs shell` 从手写 `term/raw-mode` 输入循环迁移到 `reeflective/readline` 后的行为变化、当前的跨平台差异，以及后续维护约定。

## 为什么迁移

旧实现手写维护了 raw mode、逐字节输入、Tab 补全、退格和部分控制字符处理，功能可用但交互边界较多，也让 shell 测试与输入状态机强耦合。

迁移到 `reeflective/readline` 后：

- 行编辑、补全展示、历史导航和搜索由成熟库统一负责。
- `fs shell` 只保留命令解析、命令分发和 cloudfs 会话状态。
- 在非 Windows 平台，prompt 仍保持 `provider:pwd> ` 的项目风格，并由 readline 托管渲染。

## 当前平台策略

- Linux / macOS 等非 Windows 平台继续使用 `reeflective/readline`。
- Windows 平台当前使用项目内置的基础逐行 shell 循环作为 fallback，不再依赖 readline 的光标重绘。

原因：

- 在当前 Windows 终端环境中，`reeflective/readline` 的 prompt / 光标重绘会出现定位错乱。
- 典型现象包括欢迎语、`ls`、`pwd` 等命令输出与新 prompt 光标重叠。
- 为优先恢复 `fs shell` 的稳定可用性，Windows 路径暂时回退到更保守的逐行读取实现。

当前影响：

- Windows 平台仍然支持相同的 shell 命令集、会话 cwd、状态持久化和 history 文件。
- Windows 平台当前不提供 readline 的行编辑、Tab 补全、历史搜索等增强交互能力。
- 非 Windows 平台保留 readline 的补全、历史导航和搜索体验。

## 行为变化

- `rss2cloud fs shell` 现在只支持真实交互终端。
- 非 TTY 输入会直接报错：`fs shell requires an interactive terminal`，命令以退出码 `2` 结束，错误码为 `NON_INTERACTIVE_UNSUPPORTED`（与 `cmd/fs_shell.go` 的现行实现一致）。
- `history` 命令已移除。
- `!N` 历史回放已移除。
- 非 Windows 平台的历史浏览和搜索由 readline 自带能力提供。
- 目录补全和路径解析会复用 `cloudfs.Session` 的目录缓存，默认 TTL 为 `5s`。
- 可通过 `rss2cloud fs --list-cache-ttl <duration> ...` 调整缓存时间，传 `0` 可禁用缓存。
- shell 内可使用 `refresh` 主动清空当前会话缓存。

补充说明：

- Windows fallback shell 目前只保证稳定的逐行输入与输出，不承担高级行编辑能力。
- 如果后续验证到上游库在 Windows 下修复了光标定位问题，可以再评估是否恢复统一的 readline 路径。

## History 文件格式

- `--history-file` flag 保留不变。
- 文件内容已从旧的纯文本逐行命令切换为 readline 使用的 JSONL 格式。
- 如果检测到现有文件仍是旧纯文本格式，shell 启动时会直接清空并重建为新格式。
- 本次迁移不做备份，也不做双格式兼容。

## 对测试的影响

- 旧的逐字节 REPL 测试已移除，因为非 Windows 输入循环不再由项目自己维护。
- 测试重点改为：
  - 命令解析和命令分发
  - 路径补全候选生成
  - readline completion 适配层
  - 非交互终端限制
  - history 文件重建逻辑
  - shell 输出与 prompt 的基础格式保证

## 维护建议

- 如果后续需要扩展非 Windows 平台的 shell 补全，应优先修改 `cmd/fs_shell_complete.go` 中的候选生成与 readline 适配层。
- 如果后续需要调整 shell 历史格式或迁移策略，应集中修改 `cmd/fs_shell_history.go`。
- Windows 平台的 fallback shell 逻辑集中在 `cmd/fs_shell_loop.go`，调整时应优先保持显示稳定性，而不是先追求复杂编辑能力。
- 不要重新引入新的 raw mode 状态机分支；如果需要恢复统一交互体验，应优先确认上游 readline 在 Windows 下的光标定位兼容性。

## 后续待办

- 考虑为 `--list-cache-ttl` 增加环境变量或配置文件默认值，例如 `RSS2CLOUD_FS_LIST_CACHE_TTL`。

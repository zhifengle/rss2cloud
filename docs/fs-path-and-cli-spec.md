# 路径与命令语义规范

## 1. 文档目的

本文定义 `cloudfs.Session` 之上的路径解释规则与命令语义，作为以下内容的统一依据：

- `rss2cloud fs ...` 一次性命令
- 交互式 `rss2cloud fs shell`
- 上层 HTTP / REPL / TUI 对路径的解释方式
- `flatten` 等 Session 层复合命令的行为

本文只定义“语义”和 CLI 可观察行为，不定义具体 UI 交互细节。

补充说明：

- 当前仓库的一次性 `fs` 命令、`fs shell`、`flatten`、`search`、`search-mv`、`batch-rename` 都已经实现。
- 本文中的 Phase 表述主要用于说明语义边界，不应再被直接理解为“尚未实现”。
- 历史实现状态文档中的保留项与平台约束已收拢到本文第 16 节。

## 2. 适用范围

本文覆盖：

- 路径格式与规范化
- `cwd` 与逻辑根的关系
- 命令集合、CLI flag 与输出契约
- 每个命令的最小保证语义
- 冲突、歧义与错误处理规则
- `flatten` 复合命令的完整语义

本文不覆盖：

- provider API 映射细节
- 上传命令
- 下载链接获取
- 权限与认证

## 3. 前置契约

本文基于 [cloudfs-contract.md](./cloudfs-contract.md) 中已经确认的结论：

1. provider 接口按组合能力拆分，可选能力（`Searcher`、`BatchRenamer`）通过接口断言发现。
2. `mkdir/rename/mv` 采用结果型返回。
3. `cp/rm` 在 provider 层维持 error-only；`Session` 层通过 `RmEntries`、`PartialError` 等提供更完整的结果。
4. `mv/cp` 只支持“进入已存在目录”的语义。

## 4. 会话模型

### 4.1 逻辑根

- 每个 provider 必须暴露一个逻辑根目录。
- 逻辑根在路径层统一表现为 `/`。
- 逻辑根不必等于网盘真实全局根，可以是 provider 配置指定的 `root-id`（115 provider 默认 `"0"`）。

### 4.2 当前工作目录

- `Session` 必须维护 `cwd`。
- `cwd` 必须始终是一个目录。
- `Pwd()` 返回的必须是从逻辑根出发的绝对路径。
- 当 `cwd` 或 `cwd` 的祖先被重命名时，`Session` 会同步更新 `cwdPath`；当 `cwd` 或其祖先被移动/删除/展开清理时，`cwd` 回退到逻辑根 `/`。

### 4.3 一次性命令与交互式 shell

一次性命令：

- 默认 `cwd` 为 `/`
- 可以通过 `fs --cwd` 指定起始工作目录
- 命令结束后不保留状态
- 每个命令执行时初始化会话；会话缓存默认 TTL 为 5 秒，可通过 `--list-cache-ttl` 调整（`0` 关闭缓存）

交互式 shell：

- 通过 `rss2cloud fs shell` 启动
- 启动时进入 `/` 或 provider 配置指定的起始目录
- 若未指定 `--cwd`，启动时从 `.rss2cloud_shell_state.json` 恢复上次的 `cwd`；恢复路径不存在时静默回退到逻辑根
- `cd` 会修改当前会话的 `cwd`
- 会话状态在 shell 生命周期内保留，退出时把当前 `cwd` 写回状态文件
- 历史文件由 `fs shell --history-file` 指定，默认 `.rss2cloud_shell_history`
- 要求交互式终端：stdin 不是 TTY 或指定 `--non-interactive` 时返回 `NON_INTERACTIVE_UNSUPPORTED`，退出码为 `2`
- 平台策略：
  - 非 Windows 平台使用 `reeflective/readline` 提供行编辑、历史导航与搜索、路径补全
  - Windows 使用内置逐行 fallback shell，仍然支持历史文件与基础命令，但不提供完整 readline 编辑能力
- 路径补全与 shell 命令共享会话目录列表缓存，可用 `fs --list-cache-ttl` 调节新鲜度（例如 `rss2cloud fs --list-cache-ttl 5s shell` 或 `rss2cloud fs --list-cache-ttl 0 shell`）

## 5. 路径格式

### 5.1 支持的路径类型

- 绝对路径
  - 以 `/` 开头
  - 例如 `/anime/2025`
- 相对路径
  - 相对于 `cwd`
  - 例如 `sub`, `../archive`
- 特殊段
  - `.`
  - `..`

### 5.2 不支持的形式

明确不支持：

- `~`
- 环境变量展开
- glob / 通配符
- Windows 风格 `\`
- URL 风格路径

### 5.3 basename 规则

basename 指单段名称，必须满足：

- 不能为空
- 不能包含 `/`
- 不能是 `.` 或 `..`

以下场景要求参数必须是 basename：

- `rename` 的新名称
- `mkdir` 的最后一段名称

补充：

- 输入路径末尾的 `/` 视为路径规范化提示，例如 `/anime/newdir/` 等价于 `/anime/newdir`。
- 对于 `mkdir`，原始最后一段为 `.` 或 `..` 时会直接返回 `ErrInvalidName`，不会被 `path.Clean` 吞掉。

## 6. 路径规范化规则

### 6.1 统一规范化

路径在进入 provider 前必须规范化为：

- 使用 `/` 作为分隔符
- 消除重复 `/`
- 处理 `.` 和 `..`
- 保证根目录规范化为 `/`

示例：

- `""` -> 当前目录
- `.` -> 当前目录
- `./a//b` -> 相对于 `cwd` 的 `a/b`
- `/a/./b/` -> `/a/b`
- `/a/../b` -> `/b`

### 6.2 越过根目录

- 对 `/` 再执行 `..` 仍然保持 `/`
- 不允许产生“逻辑根以上”的路径

## 7. 解析规则

### 7.1 Resolve 的基本过程

`Session.Resolve(path)` 的语义如下：

1. 先做路径规范化。
2. 如果是相对路径，则基于 `cwd` 拼接成绝对路径。
3. 从逻辑根开始逐段解析。
4. 每一段都在当前父目录下用 `Lookup(parentID, name)` 查找；会话层可复用目录列表缓存。
5. 全部解析成功后返回：
   - 最终对象
   - 规范化后的绝对路径

### 7.2 歧义处理

如果某个父目录下存在同名对象，且 provider 无法唯一判定，则：

- `Resolve` 必须失败
- 返回 `ErrAmbiguousPath`

不允许：

- 默认取第一个
- 随机选择
- 依赖 provider 返回顺序

### 7.3 根目录解析

以下输入都应解析为逻辑根：

- `/`
- `/.`
- `/..`

### 7.4 读取非目录路径

- `Ls` 收到文件路径时，返回仅包含该对象的单元素列表，等价于列出对象本身。

## 8. 命令集合与 CLI flag

### 8.1 一次性命令

当前 `rss2cloud fs` 已实现的一次性命令：

- `pwd`
- `ls [path]`
- `stat <path>`
- `mkdir <path...>`
- `rename <path> <new-name>`
- `mv <src...> <target-dir>`
- `cp <src...> <target-dir>`
- `rm <path...>`
- `flatten <dir>`
- `search <search-root> <keyword>`
- `search-mv <search-root> <keyword> <target-dir>`
- `batch-rename`
- `shell`

说明：

- `cd` 是交互式 shell 命令，不是一次性 `fs` 子命令；一次性命令通过 `--cwd` 指定起始目录。
- `search_mv` 是 `search-mv` 的兼容别名。
- `flatten`、`search`、`search-mv`、`batch-rename`、`shell` 与其余命令一样均注册在 `fs` 命令下。

### 8.2 交互式 shell 命令

shell 命令集包括：

- `pwd`
- `ls [path]`
- `cd <dir>`
- `stat <path>`
- `mkdir <path>`
- `rename <path> <new-name>`
- `mv <src...> <target-dir>`
- `cp <src...> <target-dir>`
- `flatten <dir>`
- `search-mv <root> <keyword> <target-dir>`
- `search_mv <root> <keyword> <target-dir>`
- `rm <path...>`
- `refresh`
  - 清空当前会话的目录列表缓存
- `help`
  - 显示当前 shell 支持的命令
- `exit` / `quit`
  - 退出 shell

注意：shell 内命令不做 CLI flag 解析。例如 shell 中的 `flatten <dir>` 只执行默认行为（无 `--dry-run` / `--keep-empty-dirs`），`search-mv` 使用默认过滤条件，`rm` 也不支持 `--dry-run` / `--force`。

### 8.3 `fs` 共享 persistent flags

挂载在 `fs` 命令上的共享 flag：

- `--cwd <path>`
  - 起始工作目录，默认 `/`
- `--root-id <id>`
  - 覆盖 provider 逻辑根 ID
- `--page-size <n>`
  - 列表分页大小提示（保留位；当前不改变真实列举行为，见第 16 节）
- `--op-rate-limit-min-ms <n>`
  - 操作层限流最小冷却（毫秒）
- `--op-rate-limit-max-ms <n>`
  - 操作层限流最大冷却（毫秒）
- `--list-cache-ttl <duration>`
  - 目录列表缓存 TTL，默认 `5s`；`0` 关闭缓存

### 8.4 根命令全局 persistent flags

以下 flag 定义在根命令 `rss2cloud` 上，对所有子命令（包括 `fs`）生效：

- `--json`
  - 输出统一 JSON envelope（不再只是 `fs` 专用 flag）
- `--config <path>`
  - 指定配置文件路径
- `--non-interactive`
  - 禁用交互式提示与二维码登录
- `--quiet`
  - 抑制非必要 stderr 日志

此外还有既有的认证/RSS 相关全局 flag（如 `--cookies`、`--qrcode` / `-q`、`--url` / `-u`、`--rss` / `-r`），`fs` 命令初始化会话时复用其中的 cookies / 二维码登录能力。

### 8.5 命令级 flag 一览

| 命令 | 命令级 flag |
| --- | --- |
| `pwd` | 无 |
| `ls [path]` | `--dirs-only`, `--files-only`, `--sort name\|size`, `--limit <n>` |
| `stat <path>` | 无 |
| `mkdir <path...>` | `--parents` / `-p` |
| `rename <path> <new-name>` | 无 |
| `mv <src...> <target-dir>` | `--dry-run` |
| `cp <src...> <target-dir>` | 无 |
| `rm <path...>` | `--dry-run`, `--force`（保留，见第 16 节） |
| `flatten <dir>` | `--dry-run`, `--keep-empty-dirs` |
| `search <search-root> <keyword>` | `--type`, `--ext`, `--include-dirs`, `--limit <n>` |
| `search-mv <search-root> <keyword> <target-dir>` | `--type`, `--ext`, `--dry-run` |
| `batch-rename` | `--map <file>`, `--stdin`, `--dry-run`, `--save-rollback <file>` |
| `shell` | `--history-file <file>` |

说明：

- `search` / `search-mv` 的 `--type` 接受 `all|doc|image|audio|video|archive|app|book` 或 `0`–`7`。
- `--ext` 与 `1`–`7` 的 `--type` 互斥；默认 `--type all` 时可与 `--ext` 同时使用。
- `ls` 的 `--dirs-only` 与 `--files-only` 互斥；`--sort` 只接受 `name` 或 `size`。

## 9. 读取类命令语义

### 9.1 `pwd`

语义：

- 返回当前工作目录的绝对路径

输入：

- 无参数

输出：

- 人类可读：输出路径文本
- JSON：`{"cwd": "<path>"}`

### 9.2 `ls [path]`

语义：

- 未传 `path` 时列出 `cwd`
- 传入目录路径时列出该目录的直接子项
- 传入文件路径时返回单个对象信息，等价于“列出该对象本身”

输入规则：

- `path` 可以是绝对路径或相对路径
- 支持 `--dirs-only`、`--files-only`、`--sort name|size`、`--limit <n>`（0 表示不限）

错误：

- 路径不存在 -> `ErrNotFound`
- 中间段不是目录 -> `ErrNotDirectory`

输出：

- 人类可读：使用共享列表格式（类型字符 `d`/`-`、ID、名称）
- JSON：`count`、`total`、`truncated`、`items`

### 9.3 `cd <dir>`

语义：

- 将 `cwd` 修改为目标目录

输入规则：

- 仅交互式 shell 支持
- 目标必须能解析为目录

错误：

- 目标不存在 -> `ErrNotFound`
- 目标是文件 -> `ErrNotDirectory`

### 9.4 `stat <path>`

语义：

- 返回指定路径对应对象的元信息

输入规则：

- `path` 可以是文件也可以是目录

输出：

- 人类可读：共享单对象格式（`id`、`parent_id`、`name`、`type`、`size`、`pick_code`）
- JSON：单个 `Entry` JSON 对象

### 9.5 `search <search-root> <keyword>`

语义：

- 只读搜索：在 `search-root` 下按关键字搜索条目，不执行移动或修改

规则：

- `search-root` 必须解析为目录
- `keyword` 去除首尾空白后不能为空
- 默认只返回文件；`--include-dirs` 为 `true` 时包含匹配目录
- 支持 `--type`、`--ext` 过滤；二者互斥规则同第 8.5 节
- 支持 `--limit <n>`（0 表示不限）；超出时截断并返回 `total` / `truncated`
- provider 未实现 `Searcher` 时返回 `ErrUnsupported`

错误：

- 搜索根不存在 -> `ErrNotFound`
- 搜索根不是目录 -> `ErrNotDirectory`
- 关键字为空 -> 参数错误（`INVALID_ARGS`，退出码 2）
- provider 不支持搜索 -> `ErrUnsupported`

输出：

- 人类可读：共享列表格式
- JSON：`root`、`keyword`、`type`、`count`、`total`、`truncated`、`items`

示例：

```bash
rss2cloud fs search /anime episode --type video --limit 20
rss2cloud --json fs search /anime episode --ext mkv
```

## 10. 写入类命令语义

### 10.1 `mkdir <path...>`

语义：

- 在目标父目录下创建最后一段目录
- 支持一次传入多个路径，按参数顺序串行创建

解析规则：

- `/a/b/c`
  - 解析父目录 `/a/b`
  - 创建 basename `c`
- 默认不负责递归创建多层目录
- 使用 `--parents` / `-p` 时调用 `Session.MkdirAll`，逐段补齐缺失父目录，复用已存在目录；遇到已存在的非目录段返回 `ErrNotDirectory`

要求：

- 每个目标最后一段必须是合法 basename

错误：

- 父目录不存在 -> `ErrNotFound`
- 父路径不是目录 -> `ErrNotDirectory`
- 目标名称非法 -> `ErrInvalidName`
- 已存在同名对象 -> `ErrAlreadyExists`
- 多目标中后续目标失败且前面已创建成功 -> 返回带已创建对象的 `PartialError`

返回：

- 新目录对象（或 `MkdirAll` 复用的已存在目录对象）

输出：

- 人类可读：逐个输出共享单对象格式
- JSON：单目标输出单个 `Entry`；多目标输出 `count` 与 `entries`

### 10.2 `rename <path> <new-name>`

语义：

- 仅修改对象名称，不修改父目录

要求：

- `<new-name>` 必须是 basename
- 不接受 path 作为新名称

错误：

- 目标不存在 -> `ErrNotFound`
- 新名称非法 -> `ErrInvalidName`
- 同目录下目标名称已存在 -> `ErrAlreadyExists`

返回：

- 重命名后的对象

输出：

- 人类可读：共享单对象格式
- JSON：单个 `Entry` JSON 对象

### 10.3 `mv <src...> <target-dir>`

语义：

- 将一个或多个源对象移动到已存在目录

规则：

- 最后一个参数解释为目标目录
- 前面的所有参数解释为源对象
- 不承担改名语义
- 支持 `--dry-run`：调用 `Session.PlanMv` 仅验证并展示计划与冲突，不产生写入
- 执行前预检查目标目录同名冲突及同批源之间 basename 冲突

错误：

- 目标不存在 -> `ErrNotFound`
- 目标不是目录 -> `ErrNotDirectory`
- 任一源不存在 -> `ErrNotFound`
- 实际执行出现重名冲突 -> `MoveConflictError`（`MOVE_CONFLICT`，`errors.Is` 兼容 `ErrMoveConflict` 与 `ErrAlreadyExists`）；`--dry-run` 将冲突放在计划的 `conflicts` 中返回，不返回错误
- 执行中途失败且已有部分成功 -> 返回 `PartialError`

返回：

- 对每个源逐个移动后返回结果列表

明确不支持：

- `mv src new-name`
- `mv src /dir/new-name`

输出：

- `--dry-run` 人类可读：`mv plan for <target>: N move(s), M conflict(s)`
- 实际执行人类可读：逐行 `moved: <name>`
- JSON：`dry_run`、`target`、`count`、`moved`；`--dry-run` 时输出 `target`、`planned`、`conflicts`

### 10.4 `cp <src...> <target-dir>`

语义：

- 将一个或多个源对象复制到已存在目录

规则：

- 最后一个参数解释为目标目录
- 前面的所有参数解释为源对象
- 不承担改名语义
- 串行执行，不支持 `--dry-run`

错误：

- 目标不存在 -> `ErrNotFound`
- 目标不是目录 -> `ErrNotDirectory`
- 任一源不存在 -> `ErrNotFound`
- provider 不支持复制 -> `ErrUnsupported`
- 出现重名冲突 -> `ErrAlreadyExists`
- 执行中途失败且已有部分成功 -> 返回 `PartialError`

返回：

- provider 层只返回 `error`；CLI 输出复制数量

明确不支持：

- `cp src new-name`
- `cp src /dir/new-name`

输出：

- 人类可读：`copied N object(s) to <target>`
- JSON：`copied`、`target`

### 10.5 `search-mv <search-root> <keyword> <target-dir>`

语义：

- 在 `search-root` 下搜索文件名匹配 `keyword` 的文件
- 将匹配结果移动到已存在目录 `target-dir`

规则：

- `search-root` 必须解析为目录
- `keyword` 去除首尾空白后不能为空白字符串
- `target-dir` 必须解析为已存在目录
- 支持 `--type`、`--ext` 作为附加过滤条件，二者互斥规则同第 8.5 节
- 支持 `--dry-run`：仅生成计划并检查冲突，不执行移动
- 兼容别名 `search_mv`
- 搜索移动会跳过目录、已经在目标目录中的对象以及重复 ID
- 执行前预检查目标目录已存在同名对象和匹配结果之间 basename 冲突

错误：

- 搜索根不存在 -> `ErrNotFound`
- 搜索根不是目录 -> `ErrNotDirectory`
- 目标目录不存在 -> `ErrNotFound`
- 目标不是目录 -> `ErrNotDirectory`
- 关键字为空 -> 参数错误（`INVALID_ARGS`，退出码 2）
- `--type` 与 `--ext` 同时给出且 `--type` 非 all -> 参数错误（`INVALID_ARGS`，退出码 2）
- provider 不支持搜索 -> `ErrUnsupported`
- 实际执行出现重名冲突 -> `MoveConflictError`（`MOVE_CONFLICT`，退出码 4）；`--dry-run` 将冲突放在计划的 `conflicts` 中返回，不返回错误
- 执行中途失败且已有部分成功 -> 返回 `PartialError`

返回：

- 对每个成功移动的匹配文件返回结果列表

输出：

- `--dry-run` 人类可读：`search-mv plan: N matched, P planned, S skipped, C conflict(s)`
- 实际执行人类可读：逐行 `moved: <name>`；无匹配时输出 `moved 0 matched file(s) to <target>`
- JSON：`dry_run`、`root`、`keyword`、`target`、`matched`、`planned`、`moved`、`skipped`、`conflicts`（应用后还会返回 `count`）

使用例子：

```bash
rss2cloud fs search-mv /anime episode /anime/inbox
```

上面的命令会在 `/anime` 下搜索名称包含 `episode` 的文件，并把匹配文件移动到 `/anime/inbox`。

```bash
rss2cloud fs search-mv /anime episode / --type video
rss2cloud fs search-mv /anime episode / --type 4
```

上面的命令会只移动 `/anime` 下匹配 `episode` 的视频文件。

```bash
rss2cloud fs search-mv /anime episode / --ext mkv
```

上面的命令会进一步限制扩展名为 `mkv`；`--ext` 不能与 `1`–`7` 的 `--type` 同时使用。

```bash
rss2cloud fs search-mv /anime episode / --dry-run
```

上面的命令只输出匹配、待移动、跳过与冲突计划，不执行移动。

```bash
rss2cloud --json fs search-mv /anime episode /
```

上面的命令会以统一 JSON envelope 输出移动结果，适合脚本消费。

```text
rss2cloud fs shell
search-mv /anime episode /archive
search_mv /anime special /archive
```

上面的例子分别演示了 shell 中的标准写法和别名写法；shell 中不支持 `--type` / `--ext` / `--dry-run` 过滤参数。

### 10.6 `rm <path...>`

语义：

- 删除一个或多个对象

规则：

- 每个参数独立解析
- provider 如果允许目录删除，则目录与文件使用统一删除入口
- `--dry-run`：仅解析并列出待删除对象，不执行删除
- `--force`：保留参数，当前不提供交互确认逻辑（见第 16 节）
- 串行执行，删除 `cwd` 或其祖先时会把 `cwd` 回退到逻辑根
- 在 115 provider 上，`Delete` 走统一删除入口（CLI 描述为移入 115 回收站）

错误：

- 任一目标不存在 -> `ErrNotFound`
- provider 不支持删除 -> `ErrUnsupported`
- 执行中途失败且已有部分成功 -> 返回 `PartialError`

返回：

- provider 层只返回 `error`；`Session.RmEntries` 返回已删除对象列表

输出：

- `--dry-run` 人类可读：逐行 `would delete: <name>`
- 实际执行人类可读：逐行 `deleted: <name>`
- JSON：`--dry-run` 输出 `dry_run: true`、`count`、`planned`、`deleted: []`；实际执行输出 `dry_run: false`、`count`、`deleted`

### 10.7 `flatten <dir>`

#### 10.7.1 语义

`flatten <dir>` 的目标场景：

```text
/video_folder
  /ep1
    ep1.mp4
  /ep2
    ep2.mp4
```

执行：

```text
rss2cloud fs flatten /video_folder
```

期望结果：

```text
/video_folder
  ep1.mp4
  ep2.mp4
```

并在默认情况下移除因此变空的后代目录。

语义定义：

1. 目标参数必须解析为已存在目录，否则返回 `ErrNotFound` / `ErrNotDirectory`。
2. 在该目录的所有后代目录中递归查找文件对象；只移动文件，不移动或重命名目录。
3. 将这些文件移动到目标目录本身，保持原 basename。
4. 默认按从深到浅删除因此变空的后代目录；删除前会重新 `List` 确认目录为空。
5. 目标目录当前已有的直接子文件保持不动。
6. 原本就是空目录（子树中没有文件）的后代目录不纳入删除计划，避免误删既有空目录。

注意：

- `flatten` 不承担重命名语义。
- `flatten` 不跨越逻辑根。
- `flatten` 不处理通配符。
- `flatten` 不自动覆盖同名对象。

#### 10.7.2 参数

一次性命令：

- `rss2cloud fs flatten <dir>`

支持的 flag：

- `--dry-run`
  - 只生成计划并检查冲突，不执行移动和删目录
- `--keep-empty-dirs`
  - 移动文件后不删除变空目录

交互式 shell：

- `flatten <dir>`
  - 只执行默认行为；shell 不解析上述 flag

#### 10.7.3 冲突预检查规则

以下情况必须在执行前失败（包括 `--dry-run`）：

- 目标目录中已经存在同名对象（文件或目录）
- 待提升的多个文件在 basename 上互相冲突
- 冲突错误：`ErrAlreadyExists`

明确不做：

- 自动改名
- 自动加序号
- 静默覆盖

#### 10.7.4 执行模型

`flatten` 是 `Session` 层复合命令，不要求 provider 提供原生“展开目录”API。

执行顺序：

1. 解析并校验目标目录，读取目标目录现有条目并按名称排序。
2. 递归构建计划：收集所有后代文件，按从深到浅的顺序收集候选后代目录。
3. 预检查冲突（目标已有同名对象、待移动文件之间 basename 重复）。
4. 如果是 `--dry-run`，直接返回计划。
5. 串行执行 `Move`，把每个文件移入目标目录。
6. 如果未指定 `--keep-empty-dirs`，按从深到浅顺序遍历候选目录：
   - 重新 `List` 确认目录为空
   - 串行执行 `Delete`
7. 失效受影响的目录缓存；若 `cwd` 位于被删除的后代目录中，回退到逻辑根。

失败策略沿用当前写操作模型：

- 遇错即停
- 前面已经成功的操作不回滚
- 移动/删除中途失败时，`FlattenResult` 保留已经成功的 `Moved` / `RemovedDirs`；CLI 在错误详情中附带 `moved` / `removed_dirs` 部分结果

#### 10.7.5 结果模型

`Session` 层返回：

```go
type FlattenOptions struct {
    DryRun        bool
    KeepEmptyDirs bool
}

type FlattenMove struct {
    Source Entry
}

type FlattenResult struct {
    Target          Entry
    PlannedMoves    []FlattenMove
    PlannedRemovals []Entry
    Moved           []Entry
    RemovedDirs     []Entry
}
```

含义：

- `Target`：目标目录
- `PlannedMoves`：dry-run 或预检查阶段生成的移动计划
- `PlannedRemovals`：计划删除的空目录（`KeepEmptyDirs` 为 true 时不生成）
- `Moved`：真正已移动的文件
- `RemovedDirs`：真正已删除的目录

#### 10.7.6 使用例子

给定目录结构：

```text
/video_folder
  /ep1
    ep1.mp4
  /ep2
    ep2.mp4
```

直接执行展开：

```bash
rss2cloud fs flatten /video_folder
```

输出：

```text
flattened /video_folder: moved 2 file(s), removed 2 directory(s)
```

只查看计划，不真正执行：

```bash
rss2cloud fs flatten /video_folder --dry-run
```

输出：

```text
flatten plan for /video_folder: 2 move(s), 2 directory removal(s)
```

保留移动后变空的后代目录：

```bash
rss2cloud fs flatten /video_folder --keep-empty-dirs
```

输出：

```text
flattened /video_folder: moved 2 file(s), removed 0 directory(s)
```

JSON 输出（全局 `--json`）：

```bash
rss2cloud --json fs flatten /video_folder --dry-run
```

返回的 `data` 字段包括：

- `target`
- `planned_moves`（每个计划项包含源 `Entry`）
- `planned_removals`
- `moved`
- `removed_dirs`
- `dry_run`
- `keep_empty_dirs`

在交互式 shell 中执行：

```text
rss2cloud fs shell
flatten /video_folder
```

#### 10.7.7 与 provider 的边界

`flatten` 不是 provider 原生能力，而是建立在 `List/Move/Delete` 之上的 `Session` 复合命令。对 115 而言可复用：

- 候选文件查找 / 目录列举：`List`（或搜索能力）
- 目标目录和中间目录检查：`List`
- 文件移动：`FileMove`
- 空目录删除：`FileDelete`

因此 provider 不需要新增 `Flatten` 原生接口，主要复杂度位于 `cloudfs.Session`。

### 10.8 `batch-rename`

语义：

- 根据输入映射批量重命名条目，执行前做环/冲突预检查，并可导出回滚映射

规则：

- 不接受位置参数
- 必须且只能指定 `--map <file>` 或 `--stdin` 之一
- 输入支持两种 JSON 形式：
  - 数组：`[{"path": "...", "id": "...", "new_name": "..."}]`
  - 对象映射：`{"<entry-id>": "<new-name>"}`
- `--dry-run`：只校验和预览，不执行重命名
- `--save-rollback <file>`：非 dry-run 且成功应用后写入 `{id: oldName}` JSON 回滚映射
- 预检查名称合法性、重复 ID、目标名冲突以及同目录重命名环/链
- 要求 provider 实现 `BatchRenamer`，否则返回 `ErrUnsupported`
- 实际执行通过单次 provider `BatchRename` 调用完成

错误：

- 未指定或同时指定 `--map` / `--stdin` -> 参数错误（`INVALID_ARGS`，退出码 2）
- 输入为空或 JSON 非法 -> 参数错误（`INVALID_ARGS`，退出码 2）
- 存在冲突 -> `MoveConflictError`（`MOVE_CONFLICT`，退出码 4）
- provider 不支持批量重命名 -> `ErrUnsupported`

输出：

- 人类可读：
  - dry-run：`batch-rename plan: N planned, M skipped, K conflict(s)`
  - 应用后：`batch-rename applied: N renamed, M skipped`
- JSON：`dry_run`、`planned`、`applied`、`skipped`、`conflicts`、`rollback`

## 11. 多源与复合命令执行策略

### 11.1 串行执行

`mv/cp/rm` 接受多个源时，采用串行执行语义。

理由：

- 便于定义结果顺序
- 便于控制限流
- 便于失败定位

`search-mv` 在预检查后按计划串行移动；`flatten` 按计划串行移动，再按从深到浅顺序串行删除空目录；`batch-rename` 通过 provider 单次批量原语执行。

### 11.2 预检查与失败策略

- `mv`、`search-mv`、`batch-rename` 在执行任何变更前做冲突/环预检查。
- `flatten` 在移动前做目标同名与待移动文件 basename 冲突预检查；`--dry-run` 同样会返回冲突错误。
- 写操作采用“遇错即停”策略：
  - 前面已成功的操作不自动回滚
  - 返回第一个错误
  - 多源/复合操作在已有部分成功时返回 `PartialError` 或保留部分结果；CLI 将部分结果放入错误 `details.partial`

如果未来需要事务式回滚，应作为新能力单独设计。

### 11.3 会话副作用

- 重命名 `cwd` 或 `cwd` 的祖先时，`Session` 更新 `cwdPath`（并在 `cwd` 本身被重命名时更新名称）。
- 移动、删除或 `flatten` 清理掉 `cwd` 或其祖先时，`cwd` 回退到逻辑根。
- 写操作后会失效受影响的目录缓存；shell 中可用 `refresh` 主动清空全部缓存。

## 12. 输出与展示边界

### 12.1 人类可读输出

- 单对象和列表对象的人类可读格式由共享函数负责：
  - 单对象：`id`、`parent_id`、`name`、`type`、`size`、`pick_code`
  - 列表：类型字符 `d`/`-`、ID、名称
- 命令层必须以 `cloudfs.Entry` 为基础构建输出，不能直接暴露 provider 私有对象。
- 结果型命令必须以返回对象为展示基础。
- 常见提示文本：
  - `moved: <name>`
  - `copied N object(s) to <target>`
  - `deleted: <name>` / `would delete: <name>`
  - `flattened <dir>: moved N file(s), removed M directory(s)`
  - `flatten plan for <dir>: N move(s), M directory removal(s)`
  - shell 中错误以 `error: <message>` 输出，不退出 shell
- 一次性命令与 shell 的输出风格仍有少量差异，尚未形成完全统一的最终输出策略。

### 12.2 统一 JSON envelope（全局 `--json`）

`--json` 是根命令全局 persistent flag，对所有命令生效；启用后成功与失败都向 stdout 输出统一 envelope：

成功：

```json
{
  "ok": true,
  "command": "fs.ls",
  "data": { "...": "..." }
}
```

失败：

```json
{
  "ok": false,
  "command": "fs.ls",
  "error": {
    "code": "NOT_FOUND",
    "message": "...",
    "retryable": false,
    "retry_after_ms": 0,
    "details": {}
  }
}
```

约定：

- `command` 使用规范化命令名，例如 `fs.pwd`、`fs.ls`、`fs.search-mv`、`fs.batch-rename`；根命令为 `rss2cloud`。
- `error.details.partial` 用于承载 `PartialError` 或 `flatten` 等复合命令的部分结果（例如 `applied` / `failed_at` 或 `moved` / `removed_dirs`）。
- 未启用 `--json` 时，错误以 `error: <message>` 输出到 stderr。
- 即使 Cobra 解析 flag 失败，只要参数中出现 `--json` / `--json=true`，也会输出 JSON 错误 envelope。
- `retryable` 与 `retry_after_ms` 用于限流类错误；`details` 可用于冲突列表、安全验证提示等附加信息。

### 12.3 退出码

| 退出码 | 常量 | 含义 |
| --- | --- | --- |
| `0` | `ExitOK` | 成功 |
| `1` | `ExitGeneralError` | 通用/上游错误；包括 `ErrProviderFailure` 及未单独分类的 `ErrUnsupported` |
| `2` | `ExitInvalidArgs` | 参数/flag/路径/名称非法、配置错误、`NON_INTERACTIVE_UNSUPPORTED` |
| `3` | `ExitAuthError` | `AUTH_REQUIRED`、`AUTH_EXPIRED`、`SESSION_KICKED` |
| `4` | `ExitConflict` | `NOT_FOUND`、`NOT_DIRECTORY`、`ALREADY_EXISTS`、`AMBIGUOUS_PATH`、`MOVE_CONFLICT` |
| `5` | `ExitRateLimited` | `RATE_LIMITED`、`WAF_TIMEOUT`（`retryable` 为 true，可带 `retry_after_ms`） |
| `6` | `ExitSecurityVerification` | `SECURITY_VERIFICATION_REQUIRED`（带提示信息，不自动重试） |

## 13. 错误映射要求

命令层必须尽量把错误分成以下语义：

- 路径不存在
- 目标不是目录
- 名称/路径非法
- 同名冲突、移动冲突、歧义路径
- 认证/会话失效
- 风控验证
- provider 不支持
- provider 限流 / 上游失败

当前错误码映射包括：

- `ErrNotFound` -> `NOT_FOUND`（退出码 4）
- `ErrNotDirectory` -> `NOT_DIRECTORY`（退出码 4）
- `ErrAlreadyExists` -> `ALREADY_EXISTS`（退出码 4）
- `ErrAmbiguousPath` -> `AMBIGUOUS_PATH`（退出码 4）
- `MoveConflictError` / `ErrMoveConflict` -> `MOVE_CONFLICT`（退出码 4）
- `ErrInvalidPath` -> `INVALID_PATH`（退出码 2）
- `ErrInvalidName` -> `INVALID_NAME`（退出码 2）
- `ErrAuthRequired` / `ErrAuthExpired` / `ErrSessionKicked` -> 退出码 3
- `ErrRateLimited` / `p115.RateLimitError` -> `RATE_LIMITED` 或 `WAF_TIMEOUT`（退出码 5）
- `ErrSecurityVerification` / `p115.SecurityVerificationError` -> `SECURITY_VERIFICATION_REQUIRED`（退出码 6）
- 其余未分类错误（包括 `ErrUnsupported`、`ErrProviderFailure`）-> `PROVIDER_FAILURE`（退出码 1）

不建议把不同错误统一折叠为：

- `invalid operation`
- `request failed`

## 14. 与 provider 的边界

路径和命令语义层不应假设 provider 支持：

- rename-style move
- rename-style copy
- 递归复制
- 通配符查找
- 原生 `flatten` 接口
- 原生搜索/批量重命名（需通过可选接口断言）

这些都是上层语义；若 provider 不支持，命令层也不应绕过契约强行模拟。

`flatten`、`search-mv`、`batch-rename` 的预检查与组合逻辑都在 `Session` 层完成；provider 只需稳定提供基础能力，或在可选接口中提供搜索/批量重命名原语。

## 15. 115 在本文规则下的特殊说明

结合当前 115 能力：

- `mv/cp` 的目标必须是目录
- `rename` 是唯一改名入口
- `copy` 在 provider 层只返回 error
- `lookup` 依赖目录列举逐段解析
- `search` 通过 `FileSearch` 实现
- `batch-rename` 通过 `FileBatchRename` 实现
- `delete` 走统一删除入口（CLI 描述为移入 115 回收站）
- 认证、会话失效、风控验证与限流错误由 `p115.NormalizeError` 归一化

因此 115 的命令设计不应追求本地文件系统式的完整 POSIX 体验，而应优先保证：

- 语义明确
- 返回稳定
- 错误可解释

## 16. 当前实现状态与保留项

当前仓库已经落地：

- `cloudfs.Session` 的路径解析、`cwd`、目录列表缓存、结果型写操作与错误语义
- 115 provider 的 `root-id`、操作层 limiter、`Search` 与 `BatchRename` 能力
- 一次性 `rss2cloud fs` 命令与 `rss2cloud fs shell`
- `flatten`、`search`、`search-mv`、`batch-rename` 复合/扩展命令

当前保留项与约束：

- `--page-size`
  - CLI flag 与 `p115.FileSystemOption.PageSize` 入口已存在，但属于保留位
  - 当前 `elevengo` 高层 `FileIterate` 不提供逐次 `List` 的分页大小控制
  - 因此记录该配置但不会改变真实列举行为
- `rm --force`
  - 当前是保留参数，不提供交互确认逻辑
- `fs shell` 平台策略
  - 非 Windows 平台使用 `reeflective/readline`
  - Windows 使用项目内置逐行 fallback shell
  - 非 TTY 或 `--non-interactive` 启动 `fs shell` 返回退出码 `2`（`NON_INTERACTIVE_UNSUPPORTED`）
- shell 内命令不解析 CLI flag：`flatten` / `search-mv` / `rm` 等在 shell 中只执行默认行为
- 一次性命令与 shell 的输出风格仍有少量差异，shell 保留 `moved: <name>`、`copied N object(s) to <target>`、`flattened ...` 等交互式提示文本
- 真实 115 账号验证结果尚未沉淀为正式验证报告

## 17. 一句话总结

本文定义的路径与命令语义不是复刻完整 shell，而是建立一套对 provider 友好、对上层稳定、对用户可解释的最小文件操作语义，并通过 `Session` 层复合命令（`flatten`、`search-mv`、`batch-rename` 等）和统一 CLI/JSON 输出契约补齐实际使用场景。

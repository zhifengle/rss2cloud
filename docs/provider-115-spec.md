# 115 provider 约束文档

## 1. 文档目的

本文定义 115 provider 在 `cloudfs` 契约下的设计边界、能力映射与实现约束，作为 `p115.FileSystem`、CLI 命令和验证计划的依据。

当前 `p115.FileSystem` 已实现本文列出的目录读写、搜索与批量重命名能力；文中的真实账号验证项仍待补充。

## 2. 依赖与参考

当前 115 provider 的 SDK 依赖关系（见 `go.mod`）：

- `github.com/deadblue/elevengo v0.7.8`
- 通过 `replace` 实际使用 `github.com/Nahuimi/elevengo`：
  - `replace github.com/deadblue/elevengo => github.com/Nahuimi/elevengo v0.0.0-20260321033752-c4aee517fc16`

设计参考：

- 参考开源多存储驱动架构的组合接口与限流实践

原则：

- 以 `elevengo`（经 `replace` 指向 `github.com/Nahuimi/elevengo`）作为主 SDK
- 以开源多存储驱动的组合接口与限流实践作为结构参考
- 不引入第二套并行 115 SDK 作为主实现

## 3. 设计定位

115 provider 是 `cloudfs` 的首个实现，目标是：

- 提供目录与文件的统一操作能力
- 兼容当前 `rss2cloud` 的 115 登录与离线任务能力
- 为 `rss2cloud fs` 命令和交互式 `fs shell` 提供基础

不追求：

- 一次实现完整上传系统
- 复刻本地文件系统的所有语义
- 绕过 `cloudfs` 直接暴露 115 私有对象

## 4. 逻辑根与标识模型

### 4.1 逻辑根

115 provider 的逻辑根默认使用：

- `root-id = "0"`

逻辑根在 `cloudfs` 层统一表现为：

- `ID = "0"`（默认值）
- `Name = "/"`
- `Type = directory`

### 4.2 根目录可配置性

115 provider 已支持通过 provider 选项显式指定逻辑根：

- 配置项：`root-id`
- 对应代码：`p115.FileSystemOption.RootID`
- CLI：`rss2cloud fs --root-id <id> ...`

语义：

- 若未配置或为空，则默认 `0`
- 若配置，则 `Root()` 返回 `{ID: rootID, Name: "/", Type: directory}`
- 所有 path 解析都相对于该逻辑根进行
- `Stat("")` 与 `Stat(rootID)` 返回逻辑根
- `List("")`、`Mkdir`、`Move`、`Copy` 等方法的空父/目标 ID 默认回落到该逻辑根

该能力已接入 CLI 与 provider 初始化链路并实际生效，与第 9.2 节当前状态一致。

## 5. 能力映射

### 5.1 已确认可映射能力

结合 `elevengo` 当前高层 API，可直接映射：

- `Provider`
  - 返回 `"115"`
- `Root`
  - 逻辑根，默认 `0`，可由 `root-id` 覆盖
- `Stat`
  - `FileGet`；空 ID 或逻辑根 ID 返回逻辑根
- `List`
  - `FileIterate`
- `Lookup`
  - 基于 `List` 结果按名称匹配
- `Mkdir`
  - `DirMake`
- `Rename`
  - `FileRename`
- `Move`
  - `FileMove`
- `Copy`
  - `FileCopy`
- `Delete`
  - `FileDelete`
- `Search`（可选 `Searcher`）
  - `FileSearch`，支持扩展名、文件类型过滤；默认过滤目录，除非指定包含目录
- `BatchRename`（可选 `BatchRenamer`）
  - `FileBatchRename`

### 5.2 已确认的返回模型

按当前契约：

- `Mkdir`
  - 返回新目录对象
- `Rename`
  - 返回刷新后的对象
- `Move`
  - 返回刷新后的对象
- `Copy`
  - 只返回 `error`
- `Delete`
  - 只返回 `error`
- `Search`
  - 返回匹配条目列表
- `BatchRename`
  - 只返回 `error`，冲突与环预检由 `Session` 负责

### 5.3 仍需真实验证的能力

以下能力从 SDK 结构看可行，但仍建议用真实 115 账号做集成验证：

- 目录重命名
- 目录移动
- 目录删除
- 文件与目录同名冲突时的真实错误形式
- 搜索与批量重命名在大目录/真实账号上的行为

这些点在文档层可视为“设计允许”，但在实现层不能把它们误当成完全已验证事实。

## 6. 目录列举与路径解析约束

### 6.1 路径解析方式

115 provider 不直接按 path 工作，path 解析采用：

1. 从逻辑根出发
2. 按段列举当前目录
3. 在当前目录下按名称查找
4. 逐层进入下一段

也就是说，115 provider 的 path 解析本质上依赖：

- `List + Lookup`

而不是依赖一个统一的“文件 path 定位”接口。

### 6.2 为什么不依赖 `DirGetId(path)`

`DirGetId(path)` 只适合定位目录 id，不足以覆盖：

- 文件路径解析
- 统一路径语义
- `Session.Resolve()` 的完整行为

因此 115 provider 的长期路径策略仍以逐段解析为准。

### 6.3 重名处理

若某目录下出现同名对象且 provider 无法唯一判定：

- 必须返回 `ErrAmbiguousPath`
- 不允许默认取第一个

## 7. 写操作约束

### 7.1 `rename`

115 provider 的 `Rename`：

- 仅承担重命名语义
- 不承担 path 级移动语义
- `newName` 必须是 basename

### 7.2 `move`

115 provider 的 `Move`：

- 仅承担“移入目标目录”语义
- 目标必须是已存在目录
- 不承担改名语义

### 7.3 `copy`

115 provider 的 `Copy`：

- 仅承担“复制到目标目录”语义
- 目标必须是已存在目录
- 不返回新副本对象

明确不支持：

- `cp src new-name`
- `cp src /dir/new-name`

### 7.4 `delete`

115 provider 的 `Delete`：

- 通过 `FileDelete` 统一删除入口工作，文件与目录共用该入口
- 目录删除行为仍建议用真实账号做进一步验证

### 7.5 `batch-rename`

115 provider 的 `BatchRename`：

- 通过 `FileBatchRename` 执行 `entryID -> newName` 映射
- 不承担冲突/环检测，由 `Session.BatchRename` 在调用前完成预检查

## 8. 限流模型

### 8.1 SDK 层限流

115 provider 的基础限流以 `elevengo.WithCooldown()` 为主。

当前建议配置：

- `cooldown-min-ms`
- `cooldown-max-ms`

语义：

- 每一次真实 115 API 调用之间维持冷却区间
- 若只设置最小值，则最大值默认等于最小值

### 8.2 操作层限流

在以下场景，可叠加操作层限流：

- 交互式 shell 高频 `ls/cd`
- 大目录路径解析
- 多源 `mv/cp/rm`
- 搜索、批量重命名等扩展操作

当前实现：

- CLI 通过 `--op-rate-limit-min-ms` / `--op-rate-limit-max-ms` 构造 `cloudfs.CooldownLimiter`
- 通过 `p115.FileSystemOption.OperationLimiter` 注入 `FileSystem`
- `FileSystem` 在每个 provider 方法入口调用 `limiter.Wait(ctx)`，等待服从 `context`
- 限流器放在 `FileSystem` 内部而不是外层装饰器，以避免遮蔽 `Searcher`、`BatchRenamer` 等可选接口
- `cloudfs.RateLimitedDriver` 仍保留，并会透传 `Searcher`；当前 115 初始化链路使用内部 limiter

操作层限流不替代 SDK 层冷却。

### 8.3 推荐的双层模型

115 provider 正式采用：

1. SDK 层冷却
   - 防止单个用户操作打出过密 API 请求
2. 操作层限流
   - 防止连续命令把 provider 打满

## 9. 配置模型

### 9.1 必备配置

115 provider 当前必须考虑的配置项：

- `cookies`
- `qrcode`
- `cooldown-min-ms`
- `cooldown-max-ms`

### 9.2 当前已接入或预留的补充配置

当前状态：

- `root-id`
  - 已接入 provider 初始化链路并实际生效。
  - 对应 `p115.FileSystemOption.RootID` 与 CLI `fs --root-id`。
- `operation-rate-limit`
  - 已通过 CLI `--op-rate-limit-min-ms` / `--op-rate-limit-max-ms` 接入，并通过 `p115.FileSystemOption.OperationLimiter` 在 `FileSystem` 内部生效。
  - 当前不是独立的 TOML 配置键，而是 fs 命令级 flag / provider 选项。
- `page-size`
  - 当前只保留配置入口，尚未改变真实列举行为。
  - 对应 `p115.FileSystemOption.PageSize` 与 CLI `fs --page-size`。

### 9.3 配置职责边界

- 登录配置
  - 由 `p115` agent 初始化负责
- provider 行为配置
  - 由 provider 自身消费

不要把所有配置都混在一个超大对象里不加区分。

## 10. 分页与性能约束

### 10.1 分页

参考开源多存储驱动在分页与限流上的实践，115 provider 长期仍应支持显式分页大小配置。

建议配置项：

- `page-size`

理由：

- 大目录列举成本高
- `Resolve()` 可能触发多次目录读取
- 交互式 shell 对列举延迟更敏感

当前实现状态：

- `p115.FileSystemOption.PageSize` 已存在。
- `rss2cloud fs --page-size` 已存在。
- 当前 `elevengo` 高层 `FileIterate` 不提供逐次 `List` 的分页大小控制。
- 因此当前实现把 `page-size` 视为保留位，而不是已经真正完成的性能配置。

### 10.2 性能边界

115 provider 不承诺：

- 大目录低延迟
- 批量命令并行加速
- 本地文件系统级的即时响应

优先目标是：

- 语义正确
- 错误稳定
- 限流可控

## 11. 错误模型约束

115 provider 必须尽量把 SDK 或上游错误归一化为稳定的 `cloudfs` 错误语义，包括：

- `ErrNotFound`
- `ErrNotDirectory`
- `ErrAlreadyExists`
- `ErrAmbiguousPath`
- `ErrUnsupported`
- `ErrRateLimited`
- `ErrProviderFailure`
- `ErrAuthRequired`
- `ErrAuthExpired`
- `ErrSessionKicked`
- `ErrSecurityVerification`

补充：

- `ErrMoveConflict` 由 `Session` 的移动/搜索移动/批量重命名预检查产生，不是 provider 原语错误。
- 带类型的 provider 错误必须能通过 `errors.Is` 关联到上述稳定哨兵。

### 11.1 错误透传原则

- provider 可以包装原始错误文本
- 但上层必须能用 `errors.Is` 识别稳定错误语义

### 11.2 当前 `p115` 错误归一化实现

`p115.NormalizeError(err)` 负责把 elevengo / 115 错误转换为稳定语义或带类型的错误；`p115.mapError` 在其外层做兜底：

- captcha（`ErrCaptchaRequired`）或 API 错误码 `911`
  - 转换为 `*SecurityVerificationError`，其 `Unwrap()` 返回 `ErrSecurityVerification`
  - 附带提示信息，要求暂停自动化并请用户在浏览器或 115Life 完成安全验证，不应自动重试
- `ErrSessionExited` 或 API 错误码 `40101037`
  - 转换为 `ErrSessionKicked`
- `ErrNotLogin`、`ErrCredentialInvalid` 或 API 错误码 `99`、`990001`、`40101032`
  - 转换为 `ErrAuthExpired`
- `ErrNotExist` 或 API 错误码 `50003`
  - 转换为 `ErrNotFound`
- `ErrExist` 或 API 错误码 `20004`、`21003`
  - 转换为 `ErrAlreadyExists`
- `ErrInvalidOperation` 或 API 错误码 `20022`
  - 转换为 `ErrNotDirectory`
- `ErrInvalidParameters`
  - 转换为 `ErrInvalidName`
- API 错误码 `429`，或错误文本包含「频繁」、`too many requests`、`rate limit`、`http 429`、`status 429`
  - 转换为 `*RateLimitError`，其 `Unwrap()` 返回 `ErrRateLimited`，并带 `RetryAfterMs`
- 错误文本同时包含 `waf` 与 `timeout`
  - 转换为 `*RateLimitError{IsWAF: true}`，其 `Unwrap()` 返回 `ErrRateLimited`
- 已经是 `*SecurityVerificationError` 或 `*RateLimitError` 的错误保持原样
- 其余未匹配错误由 `mapError` 兜底为 `ErrProviderFailure`

`mapError` 只透传已归一化且属于稳定错误链的错误（认证/会话/风控验证/限流/不存在/已存在/非目录/非法名称），避免把未知 SDK 错误误判为具体语义。

### 11.3 当前高风险错误区

优先关注：

- 目录删除失败时的错误类型
- 复制冲突时的错误类型
- 重命名冲突时的错误类型
- 批量重命名部分失败时的真实返回形式

这些地方不应在实现阶段随意猜测。

## 12. Session 配合约束

115 provider 对 `Session` 的配合要求：

- `Provider()` 返回稳定的 `"115"`
- `Root()` 必须稳定，并尊重 `root-id`
- `List()` 必须只返回直接子项
- `Lookup()` 必须在单层目录内判定名称
- `Rename()` 不能接受 path 作为新名称
- `Move/Copy()` 目标必须是目录
- `Search` 必须遵守 `SearchOptions`（类型、扩展名、是否包含目录）
- `BatchRename` 只接收已通过 `Session` 预检查的 `entryID -> newName` 映射

这保证 `Session` 可以独立承担：

- path 规范化
- `cwd` 维护
- 多源命令展开
- 冲突/环预检查

补充说明：

- `flatten` 这类复合命令继续放在 `Session` 层实现
- 115 provider 只需要稳定提供 `List/Search/Move/Delete`
- 具体路径、命令与 `flatten` 语义见 [fs-path-and-cli-spec.md](./fs-path-and-cli-spec.md)

## 13. 当前不纳入 115 provider 的内容

明确不纳入本阶段：

- 上传实现
- 秒传 / 分片上传设计
- 下载 ticket 或直链策略
- 分享能力
- 标签、收藏、描述等元数据扩展
- 回收站语义扩展

这些能力可以后续独立设计，不应挤占当前目录操作设计的收敛空间。

## 14. 真实账号验证清单

115 provider 实现后或收口前，建议优先验证：

1. 目录 `rename`
2. 目录 `move`
3. 目录 `delete`
4. 文件 `copy` 后的可见性
5. 同名文件/目录冲突
6. 大目录 `List` 的分页与时延表现
7. 冷却参数对连续命令的实际影响
8. `Search` 与 `BatchRename` 在真实账号上的行为与错误形式

## 15. 一句话总结

115 provider 的目标不是提供完整 115 文件管理系统，而是在 `cloudfs` 契约下稳定支持“读目录、路径解析、建目录、重命名、移动、复制到目录、删除”这些核心能力，并额外提供可选的搜索与批量重命名能力，同时通过显式配置、双层限流与稳定错误归一化保证行为可控。

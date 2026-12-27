# cloudfs 接口契约文档

## 1. 文档目的

本文定义 `cloudfs` 抽象层的接口契约，作为以下内容的统一依据：

- provider 实现
- `cloudfs.Session` 的行为
- CLI 命令（`rss2cloud fs ...` 与交互式 `fs shell`）
- HTTP / REPL / TUI 等上层消费方式

本文关注“契约”和“语义”，不关注具体实现细节。当前 `cloudfs` 抽象层、`p115` 实现、一次性 `fs` 命令和 `fs shell` 均已落地，具体命令行为见 [fs-path-and-cli-spec.md](./fs-path-and-cli-spec.md)。

## 2. 适用范围与非目标

### 2.1 适用范围

本文覆盖：

- `cloudfs` 的数据模型
- provider 能力接口（含可选能力接口）
- `Session` 的职责边界与复合操作
- 路径与命令的最小语义
- 错误模型
- 限流和 `context` 的契约要求

### 2.2 非目标

本文不覆盖：

- UI 交互细节
- 上传链路实现
- 离线下载业务流程
- 115 API 的具体请求细节
- 数据库存储结构

这些内容应由独立文档说明。

## 3. 已确认的核心决策

本文基于以下已收敛结论：

1. `cloudfs` 采用组合接口设计，聚合 `Driver` 只作为门面，可选能力通过独立接口暴露。
2. 写操作采用“部分结果型”模型：
   - `mkdir` 返回新对象
   - `rename` 返回更新后的对象
   - `mv` 返回更新后的对象列表
   - `cp` 只返回 `error`
   - `rm` 只返回 `error`；`Session.RmEntries` 额外返回已删除对象列表
3. `mv/cp` 只支持“移动/复制到已存在目录”，改名统一走 `rename`。
4. 搜索、批量重命名等 provider 扩展能力通过可选接口实现，`Session` 通过接口断言发现能力。

## 4. 核心术语

- `Provider`
  - 某个网盘实现，例如 115。
- `Entry`
  - 云盘中的单个对象，可以是文件，也可以是目录。
- `EntryID`
  - provider 内部用来唯一标识 `Entry` 的 id。
- `Root`
  - provider 暴露给上层的逻辑根目录，不一定等于云盘真实全局根。
- `cwd`
  - `Session` 当前工作目录。
- `Absolute Path`
  - 以 `/` 开头的路径。
- `Relative Path`
  - 相对于 `cwd` 解释的路径。
- `Capability`
  - 某个 provider 是否支持某类操作，例如 `Copy`、`Rename`、`Search`。
- `Operation`
  - 一次面向用户或上层语义的操作，例如 `mv a b/`。

## 5. 设计原则

### 5.1 ID 优先，Path 辅助

provider 接口优先按 `EntryID` 工作。  
路径解析属于 `Session` 责任，而不是 provider 主接口责任。

### 5.2 能力按接口拆分

不要求每个 provider 一次性实现所有写能力。  
能力发现优先依赖接口断言，而不是一个“大而全”的统一接口。

可选能力（例如搜索、批量重命名）不放入核心 `Driver` 接口，避免强制所有 provider 实现。

### 5.3 写操作默认显式

`rename`、`move`、`copy` 的语义必须明确，不做隐式路径重解释。

### 5.4 结果不能靠猜

如果写操作契约要求返回对象，provider 必须返回可信的新对象；不能构造猜测结果冒充真实状态。

### 5.5 Context 是硬约束

所有 provider 方法都必须接受 `context.Context`。  
阻塞、限流、取消都必须受 `context` 控制。

## 6. 数据模型契约

### 6.1 `EntryType`

`EntryType` 只有两种合法值：

- `file`
- `directory`

### 6.2 `Entry`

契约字段如下：

```go
type Entry struct {
    ID       string
    ParentID string
    Name     string
    Type     EntryType

    Size     int64
    PickCode string
}
```

`Entry` 提供 `IsDir()` 便捷方法。

### 6.3 字段要求

必填字段：

- `ID`
- `Name`
- `Type`

强烈建议返回：

- `ParentID`

可选字段：

- `Size`
- `PickCode`

### 6.4 数据模型边界

`Entry` 不承诺：

- 携带完整路径
- 包含 provider 全量元数据
- 包含权限、分享、下载链接等扩展信息

如需更多信息，应通过扩展字段或 provider 专属接口补充，而不是污染基础契约。

### 6.5 搜索选项

```go
type SearchOptions struct {
    FileType           int
    ExtName            string
    IncludeDirectories bool
}
```

- `FileType`：0 表示不限；1–7 对应文档、图片、音频、视频、压缩包、应用、书籍等类型。
- `ExtName`：扩展名过滤，忽略前导 `.`。
- `IncludeDirectories`：默认只返回文件；为 `true` 时包含目录。

## 7. 能力接口契约

### 7.1 核心组合接口

```go
type Reader interface {
    Provider() string
    Root(ctx context.Context) (Entry, error)
    Stat(ctx context.Context, entryID string) (Entry, error)
    List(ctx context.Context, dirID string) ([]Entry, error)
    Lookup(ctx context.Context, parentID, name string) (Entry, error)
}

type Mkdirer interface {
    Mkdir(ctx context.Context, parentID, name string) (Entry, error)
}

type Renamer interface {
    Rename(ctx context.Context, entryID, newName string) (Entry, error)
}

type Mover interface {
    Move(ctx context.Context, targetDirID, entryID string) (Entry, error)
}

type Copier interface {
    Copy(ctx context.Context, targetDirID, entryID string) error
}

type Remover interface {
    Delete(ctx context.Context, entryID string) error
}
```

### 7.2 可选能力接口

可选能力不进入 `Driver` 聚合接口，上层通过接口断言判断是否存在：

```go
type Searcher interface {
    Search(ctx context.Context, dirID, keyword string, opts SearchOptions) ([]Entry, error)
}

type BatchRenamer interface {
    BatchRename(ctx context.Context, nameMap map[string]string) error
}
```

- `Searcher`：按目录、关键字和 `SearchOptions` 搜索条目。
- `BatchRenamer`：按 `entryID -> newName` 映射批量重命名；冲突与环检测由 `Session` 负责。

### 7.3 聚合门面

代码层保留：

```go
type Driver interface {
    Reader
    Mkdirer
    Renamer
    Mover
    Copier
    Remover
}
```

它只是聚合六项核心能力的门面，不作为扩展能力的唯一入口。

### 7.4 为什么 provider 层默认单对象操作

契约层默认用“单对象写操作”，原因是：

- 返回值语义更清晰
- 更适合多 provider 对齐
- 批量行为可以由 `Session` 层或 provider 内部优化来承担

因此：

- provider 层 `Move/Copy/Delete` 以单对象为默认契约
- `Session` 层可以提供多源与复合语义
- 批量重命名由 provider 的 `BatchRenamer` 提供单次批量原语，`Session` 负责预检查

## 8. 方法契约总表

| 方法 | 职责 | 输入约束 | 成功返回 | 典型错误 |
| --- | --- | --- | --- | --- |
| `Provider` | 返回 provider 名称 | 无 | provider 标识字符串（如 `"115"`） | 无 |
| `Root` | 获取逻辑根目录 | 无 | 根目录 `Entry` | provider 初始化失败 |
| `Stat` | 按 `EntryID` 获取对象 | `entryID` 非空；根目录可允许特殊值 | 单个 `Entry` | `ErrNotFound` |
| `List` | 列出目录下直接子项 | `dirID` 必须指向目录 | `[]Entry` | `ErrNotDirectory`, `ErrNotFound` |
| `Lookup` | 在父目录下按名称找子项 | `parentID` 必须是目录；`name` 为单段名称 | 单个 `Entry` | `ErrNotFound`, `ErrAmbiguousPath` |
| `Mkdir` | 在父目录下创建目录 | `parentID` 必须是目录；`name` 为 basename | 新目录 `Entry` | `ErrNotDirectory`, `ErrAlreadyExists` |
| `Rename` | 修改对象名称 | `entryID` 非空；`newName` 为 basename | 更新后的 `Entry` | `ErrInvalidName`, `ErrAlreadyExists` |
| `Move` | 将对象移入目标目录 | `targetDirID` 必须是目录；`entryID` 非空 | 更新后的 `Entry` | `ErrNotDirectory`, `ErrAlreadyExists` |
| `Copy` | 将对象复制到目标目录 | `targetDirID` 必须是目录；`entryID` 非空 | `nil` | `ErrNotDirectory`, `ErrAlreadyExists`, `ErrUnsupported` |
| `Delete` | 删除对象 | `entryID` 非空 | `nil` | `ErrNotFound`, `ErrUnsupported` |
| `Search`（可选） | 在目录下按关键字搜索 | `dirID` 必须是目录；`keyword` 非空 | `[]Entry` | `ErrNotFound`, `ErrRateLimited`, `ErrProviderFailure` |
| `BatchRename`（可选） | 按 ID 映射批量重命名 | `nameMap` 为 `entryID -> newName` | `nil` | `ErrInvalidName`, `ErrAlreadyExists` |

## 9. 读取能力详细契约

### 9.1 `Provider()` 与 `Root(ctx)`

约束：

- `Provider()` 返回稳定的 provider 标识，例如 `"115"`。
- `Root(ctx)` 必须稳定返回 provider 的逻辑根目录。
- 同一个会话内，`Root()` 返回的 `ID` 应保持稳定。

### 9.2 `Stat(ctx, entryID)`

约束：

- 只按 `EntryID` 查询，不负责解析 path。
- 若 provider 对根目录有特殊表示，应在实现层兼容。

### 9.3 `List(ctx, dirID)`

约束：

- 只返回直接子项，不做递归展开。
- 返回结果是否排序不属于基础契约；如有排序要求，应由上层明确指定。
- provider 可以分页请求，但必须向上层返回完整聚合结果。

### 9.4 `Lookup(ctx, parentID, name)`

约束：

- `name` 必须是单段 basename，不能包含 `/`。
- provider 应在一个目录范围内查找单个名称。

重名处理：

- 如果 provider 层天然允许同名且无法唯一定位，应返回 `ErrAmbiguousPath`。
- 不允许默默取“第一个匹配项”。

### 9.5 `Search(ctx, dirID, keyword, opts)`（可选）

约束：

- 只有实现 `Searcher` 的 provider 才提供搜索能力；否则 `Session.Search` 返回 `ErrUnsupported`。
- `keyword` 不能为空白字符串。
- 默认只返回文件；`opts.IncludeDirectories` 为 `true` 时可包含目录。
- `opts.FileType` 与 `opts.ExtName` 由 provider 解释并映射到上游过滤参数。

## 10. 写能力详细契约

### 10.1 `Mkdir(ctx, parentID, name) (Entry, error)`

约束：

- `name` 必须是单段 basename。
- 创建成功后，必须返回新目录对象。

### 10.2 `Rename(ctx, entryID, newName) (Entry, error)`

约束：

- `newName` 必须是 basename，不允许 path。
- 成功后必须返回重命名后的对象。

### 10.3 `Move(ctx, targetDirID, entryID) (Entry, error)`

约束：

- 只表示“移动到目录”。
- 不承担改名语义。
- 成功后必须返回移动后的对象。

### 10.4 `Copy(ctx, targetDirID, entryID) error`

约束：

- 只表示“复制到目录”。
- 不承诺返回新副本对象。
- 如果 provider 无法支持复制，应返回 `ErrUnsupported`。

### 10.5 `Delete(ctx, entryID) error`

约束：

- 只返回成功或失败。
- 不要求返回被删除对象。
- `Session.RmEntries` 会在调用 `Delete` 前解析对象并收集已删除对象列表。

### 10.6 `BatchRename(ctx, nameMap) error`（可选）

约束：

- `nameMap` 为 `entryID -> newName`。
- 只承担重命名，不改变父目录。
- 空映射应直接返回 `nil`。
- `Session` 负责调用前预检查名称合法性、重复 ID、目标名冲突及同目录重命名环/链。

## 11. Session 契约

`Session` 是 path 语义的持有者，而不是 provider 的替代者。当前实现为 `*cloudfs.Session` 结构体。

### 11.1 `Session` 的职责

- 保存当前工作目录 `cwd`
- 解析绝对路径和相对路径
- 把 path 变成 provider 层的 `EntryID`
- 把多源命令展开成多次 provider 操作
- 提供目录列表缓存与主动刷新
- 承载搜索、搜索移动、`flatten`、批量重命名等复合操作
- 在写操作后失效受影响的目录缓存，并在必要时修正或回退 `cwd`

### 11.2 `Session` 公开方法

```go
func NewSession(ctx context.Context, driver Driver) (*Session, error)

func (s *Session) Provider() string
func (s *Session) Pwd() string
func (s *Session) Cwd() Entry
func (s *Session) ListCacheTTL() time.Duration
func (s *Session) SetListCacheTTL(ttl time.Duration)
func (s *Session) Refresh()

func (s *Session) Resolve(ctx context.Context, target string) (Entry, string, error)
func (s *Session) Cd(ctx context.Context, target string) (Entry, error)
func (s *Session) Stat(ctx context.Context, target string) (Entry, error)
func (s *Session) Ls(ctx context.Context, target string) ([]Entry, error)

func (s *Session) Mkdir(ctx context.Context, target string) (Entry, error)
func (s *Session) MkdirAll(ctx context.Context, target string) (Entry, error)
func (s *Session) Rename(ctx context.Context, target, newName string) (Entry, error)
func (s *Session) PlanMv(ctx context.Context, targetDir string, sources ...string) (MovePlan, error)
func (s *Session) Mv(ctx context.Context, targetDir string, sources ...string) ([]Entry, error)
func (s *Session) Cp(ctx context.Context, targetDir string, sources ...string) error
func (s *Session) RmEntries(ctx context.Context, targets ...string) ([]Entry, error)
func (s *Session) Rm(ctx context.Context, targets ...string) error

func (s *Session) Search(ctx context.Context, searchRoot, keyword string, opts SearchOptions) ([]Entry, error)
func (s *Session) PlanSearchMove(ctx context.Context, searchRoot, keyword, targetDir string, opts SearchOptions) (SearchMovePlan, error)
func (s *Session) SearchMove(ctx context.Context, searchRoot, keyword, targetDir string, opts SearchOptions) ([]Entry, error)
func (s *Session) Flatten(ctx context.Context, target string, opts FlattenOptions) (FlattenResult, error)
func (s *Session) BatchRename(ctx context.Context, inputs []BatchRenameInput, dryRun bool) (BatchRenameResult, error)
```

### 11.3 基础方法返回模型

- `Mkdir` / `MkdirAll`
  - 返回新对象或已存在目录对象
- `Rename`
  - 返回更新后的对象
- `Mv`
  - 对每个源逐个执行并返回 `[]Entry`
- `Cp`
  - 返回 `error`；失败时若已有部分对象复制成功，返回 `*PartialError`
- `RmEntries`
  - 串行删除并返回已删除对象列表；失败时若已有部分对象删除成功，返回 `*PartialError`
- `Rm`
  - 包装 `RmEntries`，只返回 `error`
- 目录列表缓存
  - 默认 TTL 为 `DefaultListCacheTTL`（5s），可通过 `SetListCacheTTL` 调整，`0` 或负数关闭缓存
  - `Refresh()` 清空缓存；写操作会失效受影响的目录缓存

### 11.4 复合操作

- `Search`
  - 先解析 `searchRoot` 为目录，再要求 `driver` 实现 `Searcher`；否则返回 `ErrUnsupported`。
- `PlanMv` / `Mv`
  - `PlanMv` 校验源与目标目录并返回计划/冲突，不产生写入。
  - 冲突包括目标目录已存在同名对象，以及同批源之间 basename 重复。
  - 存在冲突时 `Mv` 返回 `*MoveConflictError`；其 `Unwrap()` 为 `ErrMoveConflict`，且 `errors.Is(err, ErrAlreadyExists)` 也为真。
  - 实际移动采用串行执行，遇错即停；若已有部分成功，返回带已应用结果的 `*PartialError`。
- `PlanSearchMove` / `SearchMove`
  - `PlanSearchMove` 搜索并预检查目标目录冲突，不产生写入。
  - 搜索移动会跳过目录、已经位于目标目录的对象以及重复 ID。
  - 目标同名冲突或匹配结果 basename 冲突会形成 `MoveConflict`，`SearchMove` 在执行前返回 `*MoveConflictError`。
  - 实际移动采用串行执行，遇错即停并返回 `*PartialError`。
- `RmEntries`
  - 逐个解析并删除目标；删除 `cwd` 或其祖先时会把 `cwd` 回退到逻辑根。
  - 若已有部分目标删除成功后才失败，返回已删除对象与 `*PartialError`。
- `Flatten`
  - 目标必须是已存在目录。
  - 递归收集所有后代目录中的文件，按名字排序后预检查目标目录同名冲突及待移动文件之间 basename 冲突；冲突返回 `ErrAlreadyExists`。
  - `DryRun` 只构建并返回计划（冲突仍会检查并失败）。
  - 实际执行按计划串行 `Move`，默认随后按从深到浅顺序删除因此变空的后代目录；`KeepEmptyDirs` 为 `true` 时跳过删除。
  - 删除空目录前会重新 `List` 确认确实为空；只处理原本子树中包含文件的后代目录，不会删除目标目录下原本就存在的空目录。
  - 不承担重命名、不覆盖同名对象、不跨越逻辑根；遇错即停、不回滚。
- `BatchRename`
  - 要求 `driver` 实现 `BatchRenamer`，否则返回 `ErrUnsupported`。
  - 预检查名称合法性、重复 ID、目标名冲突以及同目录重命名环/链。
  - `dryRun` 只返回计划、跳过项与冲突；存在冲突时返回 `*MoveConflictError`。
  - 实际执行通过单次 `BatchRename` 完成，返回计划、已应用、跳过、冲突与 `{id: oldName}` 回滚映射。

## 12. 路径语义契约

### 12.1 支持的路径形式

- 绝对路径：`/anime/2025`
- 相对路径：`../sub`
- 当前目录：`.`
- 上级目录：`..`

### 12.2 规范化规则

- 空 path 解释为当前目录
- 连续 `/` 应归一化
- 根目录永远规范化为 `/`
- 对 `/` 再执行 `..` 仍保持 `/`

### 12.3 明确限制

不支持：

- glob / 通配符
- `~`
- 环境变量替换
- Windows 风格路径分隔符

### 12.4 命令语义限制

- `rename`
  - 第二个参数只能是 basename
- `mv/cp`
  - 目标必须解析为已存在目录
- basename 不能为空、`.`、`..`，且不能包含 `/`

## 13. 错误模型

`cloudfs` 层定义稳定错误哨兵：

- `ErrNotFound`
- `ErrNotDirectory`
- `ErrAlreadyExists`
- `ErrInvalidPath`
- `ErrInvalidName`
- `ErrAmbiguousPath`
- `ErrUnsupported`
- `ErrRateLimited`
- `ErrProviderFailure`
- `ErrAuthRequired`
- `ErrAuthExpired`
- `ErrSessionKicked`
- `ErrSecurityVerification`
- `ErrMoveConflict`

结构化错误类型：

```go
type PartialError struct {
    Err      error
    FailedAt string
    Applied  []Entry
}

type MoveConflictError struct {
    Conflicts []MoveConflict
}
```

- `PartialError` 表示串行批量操作在失败前已经应用了部分对象；`Unwrap()` 返回原始错误。
- `MoveConflictError` 表示移动/重命名/搜索移动前的预检冲突；`Unwrap()` 返回 `ErrMoveConflict`，且 `Is(ErrAlreadyExists)` 为真以兼容既有调用方。
- provider 可以定义带类型的错误，但必须能通过 `errors.Is` 关联到上述稳定哨兵（例如 `p115.SecurityVerificationError` 关联 `ErrSecurityVerification`，`p115.RateLimitError` 关联 `ErrRateLimited`）。

### 13.1 错误归一化原则

- provider 原始错误可以保留，但上层必须能通过 `errors.Is` 识别稳定语义错误。
- path 解析失败和对象不存在要尽量区分。
- 目录与文件类型错误必须明确，不允许笼统返回“invalid operation”。
- 认证、会话失效、风控验证与限流应有独立语义，便于上层停止自动化、提示用户或退避重试。

## 14. 能力发现机制

正式约束：

- 不引入显式 `Capabilities()` 方法
- 上层通过接口断言判断能力是否存在

例如：

- 是否支持 `Copy`
  - 看 provider 是否实现 `Copier`
- 是否支持 `Rename`
  - 看 provider 是否实现 `Renamer`
- 是否支持搜索
  - 看 provider 是否实现 `Searcher`
- 是否支持批量重命名
  - 看 provider 是否实现 `BatchRenamer`

只有在未来需要：

- HTTP 层做显式能力暴露
- UI 层做动态按钮控制
- 远程协商能力集

时，再评估引入 `Capabilities()`。

## 15. Context 与限流契约

### 15.1 Context

所有方法必须接受 `context.Context`，并遵循：

- 阻塞等待应可被 `ctx.Done()` 打断
- provider 级限流等待也必须服从 `context`
- 调用取消后不得继续长时间阻塞

### 15.2 限流

限流分两层：

1. SDK 层限流
   - 例如 115 使用 `elevengo.WithCooldown()`
2. 操作层限流
   - 使用 `cloudfs.Limiter` / `cloudfs.CooldownLimiter`，或 `RateLimitedDriver` 装饰器

契约要求：

- 限流行为允许表现为阻塞等待
- 如果等待被取消，应返回 `context` 错误
- 若 provider 主动拒绝高频请求，可映射为 `ErrRateLimited`

## 16. 当前实现状态

当前实现已超出最初的 Phase 1 范围：

- `cloudfs.Driver` 作为核心六项能力的聚合门面保留。
- 可选能力 `Searcher` 与 `BatchRenamer` 已定义，115 provider 已实现。
- `Session` 已实现路径解析、`cwd`、目录列表缓存、结果型写操作以及 `Search`、`PlanSearchMove`、`SearchMove`、`Flatten`、`BatchRename` 等复合操作。
- 一次性 `rss2cloud fs` 命令和交互式 `fs shell` 已实现并可用，详见 [fs-path-and-cli-spec.md](./fs-path-and-cli-spec.md)。
- provider 层 `Copy`/`Delete` 仍为 error-only；`Session` 层通过 `Mv`/`RmEntries` 等方式补足结果型语义。
- `page-size` 仍是保留配置入口，不影响底层列举行为；真实 115 账号验证仍是后续收口重点。

## 17. 115 实现映射

115 provider 的当前映射关系：

- `Provider`
  - `"115"`
- `Root`
  - 逻辑根目录，默认 `0`，可通过 `root-id` 配置
- `Stat`
  - `FileGet`（空 ID 或逻辑根 ID 返回逻辑根）
- `List`
  - `FileIterate`
- `Lookup`
  - 目录列举后按名称匹配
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
- `Search`（可选）
  - `FileSearch`
- `BatchRename`（可选）
  - `FileBatchRename`

特别说明：

- `Copy` 在 115 provider 层不返回结果对象。
- 目录 `rename/move/delete` 仍需真实账号做进一步集成验证。
- 115 provider 将 SDK/上游错误归一化为稳定的 `cloudfs` 错误语义，包括认证、会话失效、风控验证与限流。

## 18. 配套文档

在本文之后，配套文档包括：

1. [fs-path-and-cli-spec.md](./fs-path-and-cli-spec.md)
   - 命令参数、路径语义、`flatten` 与 CLI 输出契约
2. [provider-115-spec.md](./provider-115-spec.md)
   - 115 provider 配置、错误映射与行为约束
3. [agent-cli-and-skill-design.md](./agent-cli-and-skill-design.md)
   - 面向 Agent / Skill 的 CLI 契约、风控退出码与演进路线

## 19. 一句话总结

`cloudfs` 的契约是：provider 按组合接口暴露核心能力，可选能力通过独立接口断言发现，`Session` 负责 path 语义与复合操作，写操作采用“部分结果型”模型，而 `mv/cp` 只承担“进入目标目录”的明确语义。

# ADR 0002：配置读取边界与不可变缓存快照

> 状态：已落地。本文只记录决策；当前实施状态、验证基线与逐文件例外以 [REFACTORING.md](../REFACTORING.md) 和 [MODULES.md](../MODULES.md) 为准。

## 背景

配置以 JSON 对象持久化，历史调用方通过 `LoadConfig() Obj` 读取。缓存命中时返回深拷贝可以防止调用方就地修改污染缓存，但权限校验、配置校验等每请求只读路径也要复制整份嵌套配置；同时，如果直接把缓存中的 `Obj` 暴露给调用方，又会出现 map/slice 被就地改写的问题。

## 决策

- `Obj` / `map[string]any` 只作为 JSON 与配置边界容器；领域逻辑使用强类型参数或窄接口读取需要的字段，不把整份动态配置继续向领域层传递。
- 配置缓存条目（`configCacheEntry`）内部持有的 `cfg` 视为不可变快照：只在读盘/保存/恢复时整体替换，绝不在原对象上修改；写操作统一经 `cfgMu` 下的 `UpdateConfig` / `SaveConfig`。
- `LoadConfig()` 保持“返回可写深拷贝”的契约，只用于写配置、补丁、恢复以及真正需要完整动态 map 的兼容边界；只读路径统一使用 `LoadConfigSnapshot()` 的类型化快照，不再按字符串路径取值。
- 保留的窄入口只服务于特定派生数据：
  - `LoadRootPolicy()`：复用缓存快照与白名单版本，直接返回路径策略；
  - `AuthEnabled()` / `ConfigMustChangePassword()`：基于同一快照一次性判断鉴权/改密状态，避免每个请求克隆整份配置；
  - `ConfigSnapshotVersion()` / `ConfigFileChanged()`：前者在配置保存、恢复、外部改文件或白名单变更时递增；后者只做一次 stat 签名比较。目录监听每 30 秒巡检通过二者在配置未变时跳过 `LoadConfig()` 整份深拷贝，仍能发现内存保存与外部手改配置。
- 类型化快照（`config_types.go`）：`type Config struct` 按 schema 建模顶层与 `net`/`jobs`/`auto_scrape`/`watch`/`organize`（含分类与地区）/`notify` 等只读字段；`LoadConfigSnapshot()` 随 `configCacheEntry` 一起构建并复用同一版本，配置保存/外部修改后整体替换。`ConfigFromObj` 是配置 map 进入类型化模型的边界，`RawView` 是 `/api/config` 完整响应投影的只读顶层视图，未知键仍由原始快照保留；鉴权、`/health`、诊断、通知、扫描与任务只读路径已迁到类型化快照，不再为只读请求深拷贝整份配置。`Config` 只读，修改配置仍走 `LoadConfig` 副本与现有补丁/保存流程。
- `Config` 是配置 schema 的唯一类型化视图，领域默认值与范围钳制只在 `store.ConfigFromObj` 落地一次：`net.prefer_ipv4`、`notify.email_tls`/`email_port`、`watch.debounce_seconds`（30，5..300 钳制）、`organize` 的模板/覆盖策略/延迟（120，30..3600 钳制）/完整性校验/复用专辑目录，以及地区 `enabled`（默认 true）、`skip` 清洗与 `split.mode`（mode 优先、旧 enabled 兼容语义）和默认名称都在解析时成为生效值。`NotifyConfig.Present`/`OrganizeConfig.Configured` 只表达原始配置段是否存在，不再为每个默认字段保留 `*Set` 标记。`notify.ConfigFromSnapshot`/`organize.ConfigFromSnapshot` 只做字段投影与领域目录归一化，不再补默认值或重复钳制，并以与仅测试保留的 `configFromMap` 的逐字段对比测试锁定旧口径；生产代码不再暴露原始 map 的 `ConfigFrom`。
- 配置补丁走单一管线：`ValidateConfigPatch(body, current)` 直接校验原始请求，随后 `SanitizeConfigPatch` 产出白名单补丁并经 `MergeObj` 落盘，不再维护第二套 typed 补丁 DTO。统一校验音乐目录更新、监听端口范围、整理根目录与软链白名单；根目录合法性复用 `validateConfigRootPath`，配置恢复与设置页补丁共用同一套“绝对路径/禁卷根/可解析目录”规则，恢复错误码由调用方翻译。未知字段仍由清洗白名单控制，不进入可落盘补丁。

## 约束

- 禁止向缓存外返回内部 `map`、`[]any` 或 `[]string` 引用；需要可变或跨 goroutine 序列化的容器必须由调用方复制（如 `AutoScrapeConfig.ClonedLastSummaryParts`），类型化快照字段只读。
- 新增只读字段优先加入类型化 `Config` / 领域配置构建器，不再新增按字符串路径取值的通用 `Config*` 访问器。
- 类型化 `Config` 已作为只读快照接入，保留 `LoadConfig`/`UpdateConfig` 门面；`ValidateConfigPatch` 原始请求校验已落地，继续把剩余只读调用点迁到 `LoadConfigSnapshot()`，迁移以现有测试和配置恢复兼容为边界。

## 后果

正面：鉴权白名单、保存前目录校验等高频只读路径不再每请求深拷贝整份配置；缓存快照的不可变约束清晰，可用 `ConfigSnapshotVersion` 做派生缓存失效。

代价：完整类型化配置迁移仍按调用点渐进推进，不一次性替换 `Obj`；默认值与范围钳制统一在 `store.ConfigFromObj`，领域 `ConfigFromSnapshot` 只消费生效字段，新增有默认值的配置必须先落到 store schema 与对比测试；`provider` 运行时已改由类型化快照构造，扫描配置由 `scan.ConfigFromSnapshot` 从同一快照投影，`jobs.jobConfig` 只返回类型化快照与 `*provider.Runtime`。`SnapshotObj()` 已删除，`/api/config` 响应只取 `Config.RawView()` 的顶层浅拷贝（脱敏函数逐段复制待修改的嵌套段），不再深拷贝整份配置；`LoadConfig()` 仅限写配置/启动鉴权/恢复边界与 `LoadRootPolicy`/快照构建的缓存回退，不再作为只读业务入口。


## 从窄访问器收敛到类型化快照

- 原先并存的 11 个按字符串路径读取的 `ConfigStringList/ConfigString/ConfigBool/ConfigInt/...At/Or/ClonedAt` 访问器已删除，26 处生产调用点改为直接读取 `LoadConfigSnapshot()` 字段或领域配置构建器。
- `AutoScrapeSnapshot` 从类型化快照取字段，仅通过 `ClonedLastSummaryParts` 克隆 `last_summary_parts` 列表；`scan` 的歌手别名/种子开关、`rename_audio_with_lrc`、封面缓存上限、任务并行度、FFmpeg 路径和通知配置也走类型化快照。
- `store.ConfigFromObj` 统一落地 notify/organize 的默认值与钳制，`notify.ConfigFromSnapshot` / `organize.ConfigFromSnapshot` 只做字段投影，测试保留的 `configFromMap` 作为旧口径参照校验对比一致；通知测试接口的未保存表单先经 `store.ConfigFromObj` 转类型化快照再构造通知配置；`/api/config` 保存前目录校验等只读路径也不再调用已删除的字符串访问器。

## 校验与路径策略收口

- `store.ValidateMusicDirsUpdate(current, next)` 成为音乐目录变更的唯一校验入口：只校验新增目录、已有目录时拒绝提交空列表、结构化错误码与参数都在配置层决定；HTTP handler 只做 `RequestBody` 到 `[]string` 的解析和 `ConfigValidationError` 到 HTTP 错误的翻译，CLI/脚本复用同一规则。
- `Config.RootPolicyForRoots(roots)` 用同一份类型化快照里的 `AllowedSymlinkDirs` 编译临时根集合的路径策略；CUE 列表/分割/补标签等只读入口已改为 `LoadConfigSnapshot()`，不再为一次路径白名单判断深拷贝整份配置。
- 入库账本撤销/改路径/改标签的根集合与路径策略、整理命名风格读取、批量标签待整理目录解析，以及歌词落库复检配置都改走类型化快照；实时监听触发自动刮削在关闭状态下直接读 `Config.AutoScrape.Enabled` 返回，开启时也直接传类型化快照，不再克隆完整配置。
- 自动刮削周期与监听主循环在无候选/关闭状态下不克隆完整配置；配置保存的「新增宽根」告警只取快照中的 `MusicDirs` / `AllowedSymlinkDirs`；`/api/config` 读写响应在一次性副本上原地脱敏投影，避免再深拷贝一遍。
- 端口范围（`1..65535`）收口到 `core.ValidPort` / `core.MinPort` / `core.MaxPort`：命令行与环境变量、监听端口设置与首设写入、配置补丁 `email_port`、SMTP 通知端口共用同一判定。
- `store.UpdateConfigWithResult` 在保存成功后把本次已持有的一次性配置副本返回给调用方；`/api/config` POST 响应用它直接做脱敏投影，不再在保存后重新 `LoadConfig()` 读盘并深拷贝。
- `Config.MusicRoots()` 统一空白过滤口径，`OrganizeConfig.VerifyIntegrity` 为默认 true 的生效布尔值；单曲手动入库从类型化快照直接构造命令配置与完整性设置，不再回退整份 map。
- 整理域新增 `organize.ConfigFromSnapshot`：地区页视图、入库统计分类器与缓存键（改用 `ConfigSnapshotVersion` 不再每请求 JSON 序列化配置）、预览、整理/自动入库/地区识别任务及手动入库兼容入口全部改走类型化快照；`organize.ConfigFrom` 降为仅测试使用的 `configFromMap`，类型边界基线再减少一项。
- 只读业务层迁移收尾：登录/改密校验改读类型化快照（`Config.AuthCredentials` / `PasswordOK` / `PasswordHashNeedsUpgrade`），配置响应、平台状态/探测、诊断、歌词候选保存、专辑元数据、匹配缓存、歌词替换、任务配置边界与目录体检全部改用 `LoadConfigSnapshot()`；整份配置响应投影走 `Config.RawView()` 顶层浅拷贝，脱敏函数只复制要改写的嵌套段。请求级局部覆盖不再克隆整份配置：`Config.WithOrganizeOverride` / `WithNotifyOverride` 只复制并合并对应配置子树后重新走同一 schema 解析。生产 `LoadConfig()` 只剩写配置/启动鉴权/恢复与 `LoadRootPolicy`/快照缓存的内部回退。
- 配置补丁收敛：删除 `ConfigPatch` 双轨 DTO，设置页 POST `/api/config` 统一先 `ValidateConfigPatch(body, LoadConfigSnapshot())` 再 `SanitizeConfigPatch(body)`；handler 不再自行解析 `music_dirs`、`listen_port` 或相对 `organize.root/inbox`；恢复校验与补丁校验共用 `validateConfigRootPath`，保留恢复流程既有错误码与离线目录兼容语义。

## provider 运行时上下文类型化

- `internal/provider` 新增 `Runtime`（`provider_runtime.go`），只从类型化配置快照构造，集中承载 `providers` 开关、`cookies`、`net.prefer_ipv4`/`proxy`、LRCLib `contact`/`app_id` 与旧 `lrclib.enabled` 覆盖、`min_match_score`；`store.LRCLibConfig` 增加 `Enabled`/`EnabledSet` 保持旧开关优先于 `providers.lrclib`。
- 删除 `WithCtx` 的 `__mld_request_ctx` 魔法键、包级 `requestCtxs` 注册表与 `_diag` 魔法键：任务取消上下文通过 `Runtime.WithContext(ctx)` 浅拷贝派生，取消即可中断在途请求；检索预算通过 `WithSearchBudget(cfg)` 在任务上下文上叠加时限；每轮请求诊断通过 `WithDiag()` 挂载独立收集器，`DiagSnapshotAndClear()` 一次性取走并清理。
- `provider` 全部平台回调、公共入口与调用方（`jobs`/`httpapi`/`match`/`albummeta`/`fix`/`cmd` 装配）改为传 `*provider.Runtime`；`core.EnsureLyric` 全局注入点取消，`EnrichCandidates` 改为显式回调参数，标签刮削显式接收 `model.LyricConfig`，`bootstrap.go` 不再注册全局抓正文函数。
- `jobs.jobConfig` / `jobConfigFromSnapshot` 只返回本次任务的类型化配置快照与 `*provider.Runtime`，不再附带原始配置 map；任务内 provider、歌词与校验设置直接读类型化字段，配置保存不再需要剔除魔法键，扫描断点指纹也不再对运行时键做特殊跳过。

## 扫描配置类型化

- `internal/scan` 新增 `Config`（`scan_config.go`），只包含扫描实际读取的字段：`music_dirs`、`exclude_dirs`、`skip_hidden`、`scan_workers`、`scan_pace`、`bi`、`write_instrumental_lrc`；`scan.ConfigFromSnapshot` 从 `store.Config` 一次投影，扫描入口、walker、并发池、分析器、单曲预检与断点指纹全部改为接收 `scan.Config`，不再读取原始配置 map。
- 任务请求的单次覆盖只改副本：`scanRun`、自动刮削与实时增量扫描从同一快照构造配置，双语模式与 dry-run 不写纯音乐占位直接覆盖副本字段；自动修复改名开关、核对跳过纯音乐开关与歌词复检配置改为显式类型化字段，`lyricConfigFromLegacy`/`lyricConfigToObj` 与 `hasLocalActions` 的 map 参数删除。
- 扫描断点指纹改为对 `scan.Config` 序列化，只随扫描相关配置变化；歌词配置不再作为扫描断点失效条件。`jobs` 的自动/监听/核对任务不再为扫描或歌词选项克隆整份配置。

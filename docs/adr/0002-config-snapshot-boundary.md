# ADR 0002：配置读取边界与不可变缓存快照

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
- 类型化快照（`config_types.go`）：`type Config struct` 按 schema 建模顶层与 `net`/`jobs`/`auto_scrape`/`watch`/`organize`（含分类与地区）/`notify` 等只读字段；`LoadConfigSnapshot()` 随 `configCacheEntry` 一起构建并复用同一版本，配置保存/外部修改后整体替换。`ConfigFromObj` 与 `SnapshotObj` 是显式标注的配置 map 边界，未知键仍由原始快照保留；鉴权、`/health`、诊断、通知、扫描与任务只读路径已迁到类型化快照，不再为只读请求深拷贝整份配置。`Config` 只读，修改配置仍走 `LoadConfig` 副本与现有补丁/保存流程。
- `Config` 是类型化读取视图而非领域生效配置的唯一实现：store 只对自身直接消费的字段补齐默认值（`artist_alias_seed`、`jobs.max_parallel`、`auto_scrape.max_batch`）；`notify`/`organize` 的默认值与范围钳制仍由对应领域配置构建器处理。`NotifyConfig` 保留 `EmailTLSSet` / `NotifySet`、`NetConfig` 保留 `PreferIPv4Set` 表达“显式设置/未设置”，`notify.ConfigFromSnapshot` 与仅测试保留的 `configFromMap` 参照实现保持同一口径并有对比测试；生产代码不再暴露原始 map 的 `notify.ConfigFrom`。`OrganizeConfig` 同样保留 `OrganizeSet` / `AutoIngestDelaySet` / `ReuseAlbumDirSet`、`RegionsSet` / `EnabledSet` / `ModeSet` / `MaleSet` 等显式设置标记，`organize.ConfigFromSnapshot` 统一完成整理域的模板默认值、延迟钳制、地区规则清洗与分类补全，并以与仅测试保留的 `configFromMap` 的逐字段对比测试锁定旧口径；生产代码不再暴露原始 map 的 `organize.ConfigFrom`。
- 配置补丁经 `SanitizeConfigPatch` → `MergeObj` 合并，并由 `ConfigPatch`（`config_patch_types.go`）提供指针字段语义：区分“本次未提交”与“显式提交空值/零值”，统一 `Validate(current *Config)` 校验音乐目录更新、监听端口范围、整理根目录与软链白名单；根目录合法性复用 `validateConfigRootPath`，配置恢复与设置页补丁共用同一套“绝对路径/禁卷根/可解析目录”规则，恢复错误码由调用方翻译。未知字段仍由清洗白名单控制，不进入可落盘补丁。

## 约束

- 禁止向缓存外返回内部 `map`、`[]any` 或 `[]string` 引用；需要可变或跨 goroutine 序列化的容器必须由调用方复制（如 `AutoScrapeConfig.ClonedLastSummaryParts`），类型化快照字段只读。
- 新增只读字段优先加入类型化 `Config` / 领域配置构建器，不再新增按字符串路径取值的通用 `Config*` 访问器。
- 类型化 `Config` 已作为只读快照接入，保留 `LoadConfig`/`UpdateConfig` 门面；`ConfigPatch` 指针字段与统一 `Validate` 已落地，继续把剩余只读调用点迁到 `LoadConfigSnapshot()`，迁移以现有测试和配置恢复兼容为边界。

## 后果

正面：鉴权白名单、保存前目录校验等高频只读路径不再每请求深拷贝整份配置；缓存快照的不可变约束清晰，可用 `ConfigSnapshotVersion` 做派生缓存失效。

代价：完整类型化配置与 Patch 迁移仍按调用点渐进推进，不一次性替换 `Obj`；领域默认值由 `organize.ConfigFromSnapshot` / `notify.ConfigFromSnapshot` 唯一实现，`store.Config` 字段仍只代表原始配置值，调用方必须经领域构建器取得生效配置；`httpapi`/`jobs` 中少量仍以 `map` 传递运行时配置的内部入口暂经 `store.ConfigFromObj` 转快照衔接，后续随任务请求参数类型化继续收敛。剩余生产 `LoadConfig()` 仅限写配置/启动鉴权/恢复边界与 `LoadRootPolicy`/快照构建的缓存回退，不再作为只读业务入口。


## 从窄访问器收敛到类型化快照

- 原先并存的 11 个按字符串路径读取的 `ConfigStringList/ConfigString/ConfigBool/ConfigInt/...At/Or/ClonedAt` 访问器已删除，26 处生产调用点改为直接读取 `LoadConfigSnapshot()` 字段或领域配置构建器。
- `AutoScrapeSnapshot` 从类型化快照取字段，仅通过 `ClonedLastSummaryParts` 克隆 `last_summary_parts` 列表；`scan` 的歌手别名/种子开关、`rename_audio_with_lrc`、封面缓存上限、任务并行度、FFmpeg 路径和通知配置也走类型化快照。
- `notify.ConfigFromSnapshot` 与测试保留的 `configFromMap` 参照实现共用同一套默认值口径，避免为了发送通知深拷贝整份配置 map；通知测试接口的未保存表单先经 `store.ConfigFromObj` 转类型化快照再构造通知配置；`/api/config` 保存前目录校验等只读路径也不再调用已删除的字符串访问器。

## 校验与路径策略收口

- `store.ValidateMusicDirsUpdate(current, next)` 成为音乐目录变更的唯一校验入口：只校验新增目录、已有目录时拒绝提交空列表、结构化错误码与参数都在配置层决定；HTTP handler 只做 `RequestBody` 到 `[]string` 的解析和 `ConfigValidationError` 到 HTTP 错误的翻译，CLI/脚本复用同一规则。
- `Config.RootPolicyForRoots(roots)` 用同一份类型化快照里的 `AllowedSymlinkDirs` 编译临时根集合的路径策略；CUE 列表/分割/补标签等只读入口已改为 `LoadConfigSnapshot()`，不再为一次路径白名单判断深拷贝整份配置。
- 入库账本撤销/改路径/改标签的根集合与路径策略、整理命名风格读取、批量标签待整理目录解析，以及歌词落库复检配置都改走类型化快照；实时监听触发自动刮削在关闭状态下直接读 `Config.AutoScrape.Enabled` 返回，仅在真正启动任务时才回退克隆完整配置给兼容边界。
- 自动刮削周期与监听主循环在无候选/关闭状态下不克隆完整配置；配置保存的「新增宽根」告警只取快照中的 `MusicDirs` / `AllowedSymlinkDirs`；`/api/config` 读写响应在一次性副本上原地脱敏投影，避免再深拷贝一遍。
- 端口范围（`1..65535`）收口到 `core.ValidPort` / `core.MinPort` / `core.MaxPort`：命令行与环境变量、监听端口设置与首设写入、配置补丁 `email_port`、SMTP 通知端口共用同一判定。
- `store.UpdateConfigWithResult` 在保存成功后把本次已持有的一次性配置副本返回给调用方；`/api/config` POST 响应用它直接做脱敏投影，不再在保存后重新 `LoadConfig()` 读盘并深拷贝。
- `Config.MusicRoots()` 统一空白过滤口径，`OrganizeConfig.VerifyIntegritySet` 保留「未显式设置」语义；单曲手动入库从类型化快照直接构造命令配置与完整性设置，不再回退整份 map。
- 整理域新增 `organize.ConfigFromSnapshot`：地区页视图、入库统计分类器与缓存键（改用 `ConfigSnapshotVersion` 不再每请求 JSON 序列化配置）、预览、整理/自动入库/地区识别任务及手动入库兼容入口全部改走类型化快照；`organize.ConfigFrom` 降为仅测试使用的 `configFromMap`，类型边界基线再减少一项。
- 只读业务层迁移收尾：登录/改密校验改读类型化快照（`Config.AuthCredentials` / `PasswordOK` / `PasswordHashNeedsUpgrade`），配置响应、平台状态/探测、诊断、歌词候选保存、专辑元数据、匹配缓存、歌词替换、任务配置边界与目录体检全部改用 `LoadConfigSnapshot()` 或其显式 `SnapshotObj()` 边界；生产 `LoadConfig()` 只剩写配置/启动鉴权/恢复与 `LoadRootPolicy`/快照缓存的内部回退。
- `ConfigPatch` 落地：设置页 POST `/api/config` 统一先 `NewConfigPatch(body)` 再 `Validate(LoadConfigSnapshot())`，handler 不再自行解析 `music_dirs` 与 `listen_port`；恢复校验与补丁校验共用 `validateConfigRootPath`，保留恢复流程既有错误码与离线目录兼容语义。

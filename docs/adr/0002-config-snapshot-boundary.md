# ADR 0002：配置读取边界与不可变缓存快照

## 背景

配置以 JSON 对象持久化，历史调用方通过 `LoadConfig() Obj` 读取。缓存命中时返回深拷贝可以防止调用方就地修改污染缓存，但权限校验、配置校验等每请求只读路径也要复制整份嵌套配置；同时，如果直接把缓存中的 `Obj` 暴露给调用方，又会出现 map/slice 被就地改写的问题。

## 决策

- `Obj` / `map[string]any` 只作为 JSON 与配置边界容器；领域逻辑使用强类型参数或窄接口读取需要的字段，不把整份动态配置继续向领域层传递。
- 配置缓存条目（`configCacheEntry`）内部持有的 `cfg` 视为不可变快照：只在读盘/保存/恢复时整体替换，绝不在原对象上修改；写操作统一经 `cfgMu` 下的 `UpdateConfig` / `SaveConfig`。
- `LoadConfig()` 保持“返回可写深拷贝”的契约，兼容既有调用方；只读热路径使用窄访问器，不克隆整份配置：
  - `LoadRootPolicy()`：复用缓存快照与白名单版本，直接返回路径策略；
  - `ConfigStringList(key)`：只读取一个列表字段并返回独立切片副本，调用方修改返回值不会污染缓存；
  - `ConfigString(key)` / `ConfigBool(key)` / `ConfigInt(key)` / `ConfigIntAt(path...)` / `ConfigIntOr(path, def)`：只读取单个标量字段或嵌套整数路径，供鉴权、监听、任务并行度与封面缓存上限等只读路径使用；
  - `AuthEnabled()` / `ConfigMustChangePassword()`：基于同一快照一次性判断鉴权/改密状态，避免每个请求克隆整份配置；
  - `ConfigSnapshotVersion()` / `ConfigFileChanged()`：前者在配置保存、恢复、外部改文件或白名单变更时递增；后者只做一次 stat 签名比较。目录监听每 30 秒巡检通过二者在配置未变时跳过 `LoadConfig()` 整份深拷贝，仍能发现内存保存与外部手改配置。
- 只有明确的名单/根目录等简单只读字段使用窄访问器；需要多处关联字段或可能修改配置的调用方仍使用 `LoadConfig()` 或 `UpdateConfig`，避免把“只读约定”变成隐式共享 map。
- 类型化快照（`config_types.go`）：`type Config struct` 按 schema 建模顶层与 `net`/`jobs`/`auto_scrape`/`watch`/`organize`（含分类与地区）/`notify` 等只读字段；`LoadConfigSnapshot()` 随 `configCacheEntry` 一起构建并复用同一版本，配置保存/外部修改后整体替换。`ConfigFromObj` 与 `SnapshotObj` 是显式标注的配置 map 边界，未知键仍由原始快照保留；鉴权、`/health` 与诊断路径已迁到类型化快照，不再为只读请求深拷贝整份配置。`Config` 只读，修改配置仍走 `LoadConfig` 副本与现有补丁/保存流程。
- 配置补丁继续经 `SanitizeConfigPatch` → `MergeObj` 合并，未知字段保留；校验入口逐步收口到配置保存/恢复流程，不在各 handler 重复实现同一规则。

## 约束

- 禁止向缓存外返回内部 `map`、`[]any` 或 `[]string` 引用；窄访问器返回的切片必须复制。
- 新增只读高频字段优先增加对应的窄访问器或类型化视图，不新增“调用 LoadConfig 后只读”的热点路径。
- 类型化 `Config` 已作为只读快照接入，保留 `LoadConfig`/`UpdateConfig` 门面；下一步补 `Patch` 指针字段表达“未提交/显式清空”与统一 `Validate`，并继续把最高频只读调用点迁到 `LoadConfigSnapshot()`，迁移以现有测试和配置恢复兼容为边界。

## 后果

正面：鉴权白名单、保存前目录校验等高频只读路径不再每请求深拷贝整份配置；缓存快照的不可变约束清晰，可用 `ConfigSnapshotVersion` 做派生缓存失效。

代价：只读访问器需要逐个补充并保持与 `LoadConfig` 相同的回退语义（读失败时仍走 `lastGoodOrFallback`）；完整类型化配置与 Patch 迁移仍按调用点渐进推进，不一次性替换 `Obj`。


## 窄访问器扩展（嵌套与列表）

- 新增 `ConfigStringAt`、`ConfigBoolAt`、`ConfigBoolOr`、`ConfigStringListAt`、`ConfigListClonedAt`：按路径读取嵌套标量、列表或列表深拷贝，未命中缓存时才回退 `LoadConfig()`。
- `AutoScrapeSnapshot` 每秒轮询所需的字段改为逐项读取，只克隆 `last_summary_parts` 列表，不再深拷贝整份配置；`scan` 的歌手别名/种子开关与 `rename_audio_with_lrc` 读取也改为窄访问器。
- 约定：需要返回可变容器或跨 goroutine 序列化的列表必须走 `ConfigListClonedAt`，不能把缓存内部容器直接交给调用方。

## 校验与路径策略收口

- `store.ValidateMusicDirsUpdate(current, next)` 成为音乐目录变更的唯一校验入口：只校验新增目录、已有目录时拒绝提交空列表、结构化错误码与参数都在配置层决定；HTTP handler 只做 `RequestBody` 到 `[]string` 的解析和 `ConfigValidationError` 到 HTTP 错误的翻译，CLI/脚本复用同一规则。
- `Config.RootPolicyForRoots(roots)` 用同一份类型化快照里的 `AllowedSymlinkDirs` 编译临时根集合的路径策略；CUE 列表/分割/补标签等只读入口已改为 `LoadConfigSnapshot()`，不再为一次路径白名单判断深拷贝整份配置。
- 入库账本撤销/改路径/改标签的根集合与路径策略、整理命名风格读取、批量标签待整理目录解析，以及歌词落库复检配置都改走类型化快照；实时监听触发自动刮削在关闭状态下直接读 `Config.AutoScrape.Enabled` 返回，仅在真正启动任务时才回退克隆完整配置给兼容边界。
- 自动刮削周期与监听主循环在无候选/关闭状态下不克隆完整配置；配置保存的「新增宽根」告警只取快照中的 `MusicDirs` / `AllowedSymlinkDirs`；`/api/config` 读写响应在一次性副本上原地脱敏投影，避免再深拷贝一遍。
- 端口范围（`1..65535`）收口到 `core.ValidPort` / `core.MinPort` / `core.MaxPort`：命令行与环境变量、监听端口设置与首设写入、配置补丁 `email_port`、SMTP 通知端口共用同一判定。
- `store.UpdateConfigWithResult` 在保存成功后把本次已持有的一次性配置副本返回给调用方；`/api/config` POST 响应用它直接做脱敏投影，不再在保存后重新 `LoadConfig()` 读盘并深拷贝。
- `Config.MusicRoots()` 统一空白过滤口径，`OrganizeConfig.VerifyIntegritySet` 保留「未显式设置」语义；单曲手动入库从类型化快照直接构造命令配置与完整性设置，不再回退整份 map。

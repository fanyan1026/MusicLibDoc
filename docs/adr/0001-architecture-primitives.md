# ADR 0001：以六个核心原语收口跨包不变量

> 状态：已落地。本文只记录决策；当前实施状态、验证基线与逐文件例外以 [REFACTORING.md](../REFACTORING.md) 和 [MODULES.md](../MODULES.md) 为准。

## 背景

项目里真正反复出错、反复打补丁的地方不是单个函数太长，而是同一类不变量散落在多个模块：路径根校验、目录遍历、文件写入事务、任务资源租约、配置校验、音频格式处理。每修一个边界就要同步改多处，行为容易漂移。

## 决策

按以下顺序推进渐进式重构，每一类规则只保留一个实现点，其它包只调用：

| 原语 | 唯一实现点 | 说明 |
|---|---|---|
| 路径 | `internal/store` 的 `RootPolicy` / 根状态分类 | 读、写、建、删意图共用同一份判定；批量任务复用同一策略快照 |
| 遍历 | `internal/fswalk` | 扫描、监听、体检、整理收集与曲库重定位共用；目录身份去重与 `DirEntry.Type()` 惰性取信息 |
| 文件事务 | `internal/filetx` + `internal/atomicfs` | staging、校验、留底、发布、回滚与崩溃恢复由原语负责 |
| 任务运行时 | `internal/jobruntime` + `internal/jobs` | 通用原语（槽位、fencing lease、TTL/排队租约、心跳集合、状态迁移表、看门狗策略）在 `jobruntime`；持久化 `Job` 状态、队列与 `Task` 接口由唯一消费方 `jobs` 持有 |
| 配置 | 类型化配置与补丁/校验/恢复入口 | 未知字段保留在边界容器，未知字段不得在类型转换中丢失 |
| 音频格式 | `internal/media` 的 `audioCodecs` / `tagio` 能力表 | 新增格式只登记读/写前/回退钩子与能力，不在管线里继续加格式分支 |

传输层拆成两个辅助面：`internal/httpkit` 负责 JSON 响应与统一错误响应体等协议工具，`internal/httpapi` 保留路由、鉴权、网关与业务 handler；`internal/provider` 统一 HTTP 重试、限流、Cookie 降级与错误分类，平台文件只做协议与字段映射。

## 约束

- 不改变外部契约与现有功能；每阶段独立提交、独立验证，不做大爆炸式重写。
- 依赖方向以 `tools/check_module_deps.py` 为准；动态 `map[string]any` 只留在配置、JSON 与迁移边界，并受 `check_typed_boundaries.py` 约束。
- 已收口原语不能回流：`tools/check_legacy_path_calls.py` 禁止新增旧路径接口，`tools/check_primitive_calls.py` 限制 `os.Rename`、`fsnotify` 与 `filepath.EvalSymlinks` 的散落调用。
- 不引入 ORM、DI 容器、通用 `utils` 或微服务；复杂度留在明确的原语里，而不是换个地方隐藏。

## 迁移顺序与状态

1. 配置与路径：`RootPolicy` 已统一，旧 `SafeInside*` 仅保留兼容层；带配置快照的入口通过 `RootPolicyForConfig` / `RootPolicyForRoots` 编译策略，批量循环（入库账本、待整理批量改标签、CUE 同目录查找）复用单份策略。配置缓存快照保持不可变，只读热路径统一通过 `LoadConfigSnapshot()`、`LoadRootPolicy` 与 `ConfigSnapshotVersion` 读取，不复制整份配置（见 ADR 0002）。
2. 遍历与文件事务：`fswalk`、`filetx` 已落地并迁入主要调用点（见 ADR 0003），`fswalk.Options` 只保留生产实际使用的回调，未使用的 `OnLinkDenied`/`SkipEntry` 已删除；扫描跳过原因已改为显式分类字段，不再比较错误字符串。
3. 任务运行时：槽位、租约、状态迁移表、TTL/排队租约、心跳集合与 `WatchdogPolicy` 在 `jobruntime`（仅依赖标准库，见 ADR 0005）；持久化 `jobs.Job` 保留状态/进度/日志/摘要/事件等字段及锁、闭包与运行时凭证，`jobs.JobState` 仅作为 `jobruntime.State` 的状态枚举别名，不再把业务 DTO 搬进原语包；待执行队列 `jobQueue` 与 `Task` 接口由唯一消费方 `jobs.Manager` 直接持有，不再保留泛型包装。
4. 媒体与 Provider：`audioCodecs` 注册表与 HTTP 重试/降级已统一（媒体边界见 ADR 0004）；QQ 与网易云平台文件已按检索、专辑、歌词/译文、Cookie 体检与入口配置拆分，单文件保持在结构预算内，已建立 `provider.Client` 统一 HTTP 入口（`NewClient(cfg)` 承载传输、重试、限流与 Cookie 降级），平台适配层统一通过它发请求，包级函数只保留兼容入口；完整 `Codec` 管线按 ADR 0004 不引入更重接口。
5. HTTP 与标准化：`httpkit` 已承接响应编码、统一错误响应体、ETag 与可缓存 JSON 响应（LRU + 条件 304）以及返回值式 handler 适配（`Handle`/`HandlerError`，平台状态、曲库/专辑/曲目、曲目分页、曲库统计、目录列表及任务查询等只读接口已迁移，可缓存响应通过 `Response.CacheKey` 接入统一 ETag/304 流程（键由 `httpkit.NewCacheKey(namespace, parts...)` 构造，强制带命名空间，曲库/曲目视图的版本、投影、访客与用户维度有守护测试）；曲目标记、任务重试/继续/取消、扫描、修复、下载、核对、全自动、通知测试、歌手地区、无损检测、歌词候选检索/保存、专辑版本/预览/改名/取消匹配、自动整理执行/单条入库/标签编辑、入库撤销/忽略/标记/移动、专辑元数据编辑、按目录批量标签编辑、专辑标签预览、歌词保存/偏移、歌词读取/编辑/试听预览、频谱曲线/全曲谱面、目录体检查询/触发/取消、网络探测、音频诊断、日志、健康检查、状态、扫描诊断清单、地区列表、别名建议、入库最近记录、整理预览/命名风格、CUE 列表、自动刮削状态/触发、审计列表、播放缓存状态/清理、封面缓存清理及其状态、Cookie 体检、CUE 分割/补标签、登录提交/改密与系统配置保存/损坏配置恢复入口也已迁移（登录 GET 跳转保留在包装层），曲目级 Access/ACL 校验统一为返回值式 `trackByIDError`（旧 `trackByIDChecked` 包装已移除），请求体解码、布尔字段校验、写权限判定与手动写入槽位/租约校验返回结构化 `HandlerError`，旧的 `ReadBodyOrReject` / `requireBoolFields` / `RequireWrite` 写回包装已移除）；`/api/` 路由方法分类已改为单一 `apiRouteTable` 派生 `postOnlyAPIs`/`getOnlyAPIs`/`apiDualMethodAPIs`；曲目级 `withTrack` 的“取曲目 + 路径边界 + ACL”语义已由返回值式 `trackByIDError` 统一收口，不再保留重复包装。
6. 性能可观测性：新增仅 `MUSICLIB_PPROF=1` 时挂载、仅本机回环/管理员可访问的 `/debug/pprof/` 与 `/debug/metrics`（进程内存/协程、探测缓存命中与失败、扫描耗时/曲目数、监听订阅计数、SQLite Load/Save/SaveChange/TrackPage 耗时、JSON 视图与静态资源的条件请求/304 计数）；监听配置变更已支持音乐根增量订阅，首次全树订阅在后台 goroutine 中按批限速，inotify 上限不足会给出可执行日志提示。

## 后果

正面：新增格式、平台或任务类型只需改一个实现点；路径/事务/租约类修复不再跨包同步；门禁阻止旧模式回流。

代价：重构期间保留少量兼容包装层，需要按调用点逐步迁移并在每阶段补不变量测试。
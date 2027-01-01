# 重构状态跟踪 · MusicLibDoc 2.3.21

> 性质：本文是重构实施状态、验证基线与剩余交付项的**单一来源**；模块规范和门禁口径见 [MODULES.md](MODULES.md)，运行时分层见 [ARCHITECTURE.md](ARCHITECTURE.md)，应用入口与依赖见 [APP_API.md](APP_API.md)，决策记录见 `docs/adr/0001`–`0005`，历史版本记录与安全审计见 `docs/archive/`，仅作追溯，不作为当前任务清单。
>
> 当前基线：`main` 分支（2027-01-01 收尾，含最终审核修复）。结构规范化（阶段 1–6）已完成，后续停止继续拆包或新增抽象层；本文只记录已落地事实、交付剩余项和明确的非目标，不在其它文档重复维护同一份状态数字。

## 1. 总结论

按“六类核心不变量各有唯一实现点，构建、全量测试、race 与门禁全部通过”的标准，**核心原语收口已经完成**。

按“领域层公开面不再收发 raw map”的标准，**已完成**：此前显示 `domain 0` 是分类口径错误（部分理由含糊为“按调用频率评估是否类型化”的函数被归入 `json`）。`internal/fix` 的 23 项、`internal/match` 的 7 项、`internal/scan` 的 20 项、`internal/albummeta` 的 6 项与 `internal/provider` 的 6 项迁移已完成（match 另 1 项联网别名建议结果识别为 job summary/API JSON 载荷）；随后再次审计剩余 `json` 条目，把 `core` 的 6 个歌词/匹配 raw-map helper 与 `model.AlbumMetaFields` 重新如实归类为 `domain` 债务；`core` 6 项已迁到 `core.TrackMeta` 参数（`model.Track.Meta()` 显式投影），`model.AlbumMetaFields` 已删除并由现有 `model.Album` 承载（动态字段留在 `Extra`），专辑编辑、迁移与清理流程统一走类型化记录。当前门禁基线为 **domain 0 项 + boundary 78 项**（json 62 / config 7 / error 9，共 78 项）。`scan` 包级钩子与 `albummeta` manual 负载已迁到 `model.Track` / `model.Manual`，装配层旧 raw 适配器已删除（见 §4.1）。

结构规范化阶段**已收口**，停止继续拆包和新增抽象层；“零动态 map、所有遍历与 rename 形式统一”不是目标，明确保留的边界见 §5。最终 FPK 打包/升级回滚验证与默认 `balanced` 档 fnOS 实测已完成；当前剩余仅为推送 `origin/main`、远端 CI 和最终提交上的 `run_go_coverage.py --strict` 复核。

| 验收维度 | 状态 |
|---|---|
| 核心原语与不变量唯一实现点 | 已完成 |
| 构建、全量测试、静态检查、仓库门禁 | 已通过（2027-01-01 基线；改动包 `-race` 通过，全量 `-race` 以 Linux CI 为准，见 §3） |
| 领域类型化（typed-boundary） | `domain` 债务归零、`boundary` 78 项；`fix`、`match`、`scan`、`albummeta`、`provider`、`core` 与 `model.AlbumMetaFields` 历史债务均已完成；`scan` 包级钩子与 `albummeta` manual 负载已迁到 `model.Track` / `model.Manual` |
| 外围统一（大包 / 所有遍历与 rename） | 有意保留部分边界，不追求形式统一 |
| 交付验证 | fnOS 测试虚拟机回归、10 万首基准、浏览器 10 页验收、Samba/CIFS 只读挂载、最终 FPK 打包/升级回滚验证与默认 `balanced` 档实测已完成；推送/远端 CI 与最终 strict coverage 待完成 |

## 2. 已落地的核心不变量

| 类别 | 当前唯一实现点 / 边界 | 已落地状态 |
|---|---|---|
| 路径 | `internal/store` 的 `RootPolicy`，经 `RootPolicyForConfig` / `RootPolicyForRoots` / `Config.RootPolicyForRoots` 编译 | 生产代码 `SafeInside*` 调用已清零；读写在策略快照上判定，批量任务复用单份策略；`check_legacy_path_calls.py` 阻止旧入口回流 |
| 配置 | `store.Config` 类型化快照 + `LoadConfigSnapshot()`；`ConfigFromObj` 统一默认值与钳制；`provider.Runtime`、`scan.Config`、`organize.ConfigFromSnapshot`、`notify.ConfigFromSnapshot` 消费同一快照 | `SnapshotObj` 已删除；`RawView()` 仅用于 `/api/config` 顶层投影且脱敏逐段复制；`WithOrganizeOverride` / `WithNotifyOverride` 只合并目标子树；配置补丁先 `ValidateConfigPatch` 再 `SanitizeConfigPatch` 单一管线；`LoadConfig()` 仅剩写配置、启动鉴权、恢复与缓存回退等边界入口 |
| 遍历 | `internal/fswalk` + `atomicfs.DirVisitSet` | 扫描、目录监听、`store/dirprobe`、`organize/collect`、`library/relocate` 共用；CUE 限深/ACL 遍历与独立诊断 CLI 作为逐文件例外保留；目录身份去重、`DirEntry.Type()` 惰性取信息、显式跳过原因分类 |
| 文件事务 | `internal/filetx` + `internal/atomicfs` | organize、cue（标记/恢复）、media、store 的主要提交/覆盖路径走 `filetx`/`TxWrite`；CUE 分轨备份与恢复清单状态机、缓存、端口文件、损坏账本留档等按 §4.4 保留既有改名语义与逐文件例外，不强制迁移；覆盖留底与回滚收口到 `OverwriteTx`；`atomicfs` 独占底层原子写、no-replace/覆盖发布与目录 fsync；`check_primitive_calls.py` 限制 `os.Rename`、`fsnotify`、`filepath.EvalSymlinks` 的散落调用 |
| 任务运行时 | `internal/jobruntime` + `internal/jobs` | `Slot` / `Lease` / `NewTimedSlot` / `HeartbeatSet` / `State` / `CanTransition` / `WatchdogPolicy` 在 `jobruntime`（仅依赖标准库）；持久化 `jobs.Job`、`jobQueue` 与 `Task` 接口由唯一消费方 `jobs` 持有；`jobs.JobState` 仅为 `jobruntime.State` 别名；旧 `Holds*` 布尔忙标志已清零 |
| 媒体格式 | `internal/tagio.Caps` + `internal/media` 的 `audioCodecs` 钩子 | 能力表是扩展名/可写字段的唯一事实来源；codec 只登记 `read` / `prepareWrite` / `repairWrite`，通用管线统一 staging、回读校验、`filetx` 发布；不引入更重的通用 `Codec` 接口（见 ADR 0004） |
| Provider | `provider.Runtime` + `provider.Client` | 运行时从类型化配置快照构造；任务取消上下文、检索预算与诊断通过 `WithContext` / `WithSearchBudget` / `WithDiag` 浅拷贝派生；删除 `__mld_request_ctx` / `_diag` 魔法键与全局注册表；平台文件按检索、专辑、歌词、Cookie 体检等拆分 |
| HTTP | `internal/httpkit` + 路由元数据表 | 返回值式 `Handle` / `HandlerError`、统一错误响应体、ETag/304 与 `NewCacheKey(namespace, parts...)` 已接入主要接口；`apiRouteTable` 派生 method 分类；曲目级 `trackByIDError` 统一取曲目、路径边界与 ACL；旧 `WriteErrC` 仅剩少量兼容调用 |

## 3. 当前验证基线

以下为 2027-01-01 当前 `main` 分支实际跑过的检查，后续提交需保持通过：

- 2026-12-30 app 入口/readmodel 收口；2027-01-01 审核修复后复核：`internal/app` 8 个窄服务共 93 个公开方法、`httpapi` 生产代码直接依赖 22 个内部包，入口与依赖清单见 [APP_API.md](APP_API.md)
- Go：`gofmt -l cmd internal`、`go vet ./cmd/... ./internal/...`、`go build -trimpath ./...`、`staticcheck ./cmd/... ./internal/...`、`gosec -quiet ./cmd/... ./internal/...`、`govulncheck ./cmd/... ./internal/...` 干净；`go test -count=1 ./cmd/... ./internal/...` 55 个包全部通过；本轮涉及的 `internal/fix`、`internal/filetx`、`internal/store` 已单独通过 `go test -race -count=1`
- 全量 `-race` 以 Linux CI 为准：本轮 Windows 本机并发运行全量 `-race` 时出现过 ffprobe/Windows 软链等无关用例超时，未作为通过记录；Windows 上部分符号链接用例在缺少权限的环境会 skip，Linux CI 需实际执行并保持通过
- 仓库 Python 门禁：除需要新覆盖率报告的 `check_coverage.py` 外，`check_module_deps.py`、`check_typed_boundaries.py --strict`（domain 0 / boundary 78）、`check_structure.py --strict`、`check_docs.py`、`check_errkind.py`、`check_i18n.py`、`check_legacy_path_calls.py`、`check_primitive_calls.py`、`check_dead_exports.py`、`check_hardcode.py`、`check_version.py`、`release_notes.py --check`，以及 `python -m unittest discover -s tools -p 'test_*.py'`（42 个辅助测试）全部通过；最终提交上仍需重跑 `tools/run_go_coverage.py --strict`
- 前端 `npm test`（50 个测试文件、335 个用例）、`npm run typecheck`、`npm run coverage`（行/语句 96%、分支 85%、函数 73%）通过；`App.shell.test.tsx` 的抽屉移除断言改用 `waitForElementToBeRemoved`，coverage 插桩下连续 3 次通过
- fnOS 测试虚拟机验证通过：官方 E2E 39/39、API 回归（访客搜索脱敏、访客写接口 403、配置白名单、共享根 ACL）、浏览器 10 个页面与专辑详情/搜索验收（0 控制台错误/异常/失败请求）、Samba + CIFS 只读挂载测试
- 10 万首曲库基准（全速档）：扫描 97.51s（约 1025.5 首/秒），峰值 RSS 约 1260.3 MB；默认 `balanced` 档在 fnOS 测试虚拟机 6085 首合成库实测：6085 首耗时 76.0s、80.1 首/秒，脚本墙钟 81.16s，峰值 RSS 176.5 MB，扫描期间平均 CPU 6.0%
- 2027-01-01 扫描优先级修复（`b704fff`）：修正 Linux `getpriority` 原始值（`20 - nice`）被当成 nice 基线的问题；Windows 全量 `go test ./...` 与仓库门禁通过，Linux 交叉编译测试在 fnOS 虚拟机以普通账号和 root 分别通过（root 恢复基线、普通账号保持 nice 10 并如实告警）
- 最终签名 FPK 验证（`b704fff`，2.3.21 amd64）：fnOS Web UI 从 2.3.21 升级到修复代码的 2.3.22 临时测试包成功；按平台不支持原位降级的约束，卸载测试版后安装最终 2.3.21 包完成回滚，配置与曲库数据保留（46 首），网关 Web UI 页面正常打开

## 4. 已落地边界与明确保留项

2026-12-30 至 2027-01-01 已按 [TRACK_OWNERSHIP.md](TRACK_OWNERSHIP.md)、[TRACK_CODEC_CONTRACT.md](TRACK_CODEC_CONTRACT.md) 完成阶段 1–6 与 §4.7–§4.9 收口，期间保持 JSON/SQLite/前端协议与判定结果不变；后续停止继续拆包和新增抽象层，只处理明确缺陷与交付收尾。

### 4.1 动态 map 与类型边界

- `typed-boundary` 门禁基线 **78 项**：`domain` **0 项**，`boundary` 78 项（`json` 62、`config` 7、`error` 9）。5 个包级 `Obj` 别名（`scan`/`match`/`fix`/`albummeta`/`provider`）已移除，`model` 的旧记录 map 转换已集中到独立包 `internal/model/codec`（仅作 `tracks.json`/SQLite/旧接口 codec 边界，原 `internal/model/codec.go` 已删除）；`fix` 的 23 项、`match` 的 7 项、`scan` 的 20 项、`albummeta` 的 6 项、`provider` 的 6 项、`core` 的 6 项与 `model.AlbumMetaFields` 均已完成类型化，`domain` 项只减不增且已归零。`model.AlbumMetaFields` 已移除，专辑元数据编辑/匹配/清理接口统一改用现有 `model.Album`（显式字段 + `Extra` 保留动态字段），`SaveAlbumMeta` 在值拷贝上更新 `UpdatedAt` 后经既有 `SetAlbum` codec 落库，不改变 JSON/SQLite 字段与外部接口；同时清除了非 `domain` 条目上的“按调用频率评估是否类型化”等含糊理由，`check_typed_boundaries.py` 已把这类措辞一并纳入拒绝列表。
- 已完成 `fix` 包的 23 项：导出接口统一改为 `*model.Track` / `model.Issue` / typed `Manual` / `RenamePlanResult`（如 `SetFlag`、`ApplyManual`、`PlanRenameAction`、`RunActionWithOptions`、`ActReplaceLyric`），`app`/`jobs` 生产调用方已同步迁到 typed 曲目模型。`model.Manual` 已上移到 `internal/model/manual.go`，`fix.Manual` 保留为类型别名；`fix.ManualOf` / `fix.ApplyManual` 直接使用 `*model.Manual`。
- 已完成 `match` 包的 7 项：`AlbumTracks` / `AlbumMetaFor` / `AlbumPerfect` / `SlotForTrack` / `AnalyzeDirectLyric` / `PickLyric` / `ChooseForTrack` 与包内钩子统一改为 `model.Track`、`map[string]model.Album`、`match.AlbumMeta`、`*match.Slot` 等类型化签名；`albummeta.LoadAlbumMetaTyped()` 已合并为 `LoadAlbumMeta()` 返回 `map[string]model.Album`，`jobs/preview`、`fix/fix_audio`、`albummeta/metadata_scrape` 已同步迁到 typed 读取。`matchTrackSlotMap` 现在只做 `match.AlbumMeta` 到 `model.Album` 的投影并调用 typed `albummeta.TrackSlotMap`。`SuggestOnlineArtistAliasesWithCfg` 的返回值是 jobs 任务 `SetSummary` 后由 `/api/job` 直接下发的 JSON 载荷，如实归为 `json` 边界而非领域实体。
- 已完成 `scan` 包的 20 项：`IssueList` / `SetIssues` / `GetExtra` / `DropIssue` / `AddIssue` / `RecomputeStatus` / `DropFailedEmbeddedCovers` / `InspectTrackWithHint` / `AudioReadFailed` / `ClearAudioReadError` 与 `AlbumArtistOf` / `AlbumDirOf` / `AlbumGroupInfoOf` / `NormalizeFallbackAlbumNames` / `CoverURL` / `CoverFromEmbedded` / `CoverHashOfTrack` / `LrcSigArrCached` / `AudioRenameTarget` / `MigrateAutoBaselines` 统一改为 `model.Track` / `model.Issue` / 显式 `InspectHint` 等类型化签名；`httpapi`/`jobs`/`fix` 调用方同步迁到 typed 曲目模型。包级钩子 `ManualOf` / `ApplyManual` / `ApplyVerdict` / `ApplyCompare` / `TrackList` / `TrackListReadOnly` / `LoadAlbumMeta` 也已改为 `model.Track` / `model.Manual` / `model.Album`。扫描内部主链（单曲分析 `inspectCtx`、复用/旧记录查询、封面定位、播放列表指纹、断点记录、并发池 worker、结果收口与统计、曲库/骨架视图构建）已全部以 `model.Track` 为唯一领域表示，删除未导出 raw helper 与 `TrackFromObj`/`Obj` 往返；`ApplyVerdict`/`ApplyCompare` 钩子改为接收 `*model.Track`，避免按值修改局部副本导致 issue 回传丢失。`scan` 中剩余的 `map[string]any` 只用于 JSON/前端视图投影（`visibleIssues`、`trackView`、专辑视图、统计与进度参数）以及签名/扩展字段兼容边界。
- 已完成 `albummeta` 包的 6 项：`LoadAlbumMeta` 返回 `map[string]model.Album`（删除重复的 `LoadAlbumMetaTyped`），`MergeResolvedAlbumChanges` / `ResolveAlbums` / `ResolveAlbumsEx` 改用 `model.Album` 与 typed 结果（失败项为 `model.NoteParams`），`TrackSlotMap` 新增 `TrackSlot` 结构并接收 `[]model.Track` / `model.Album`，`ScrapeAudioTagsRange` 接收 `[]model.Track` 与 typed 回调；`albummeta` 包级钩子（`TrackList` / `TrackByID` / `SaveTrackBatch` / `ApplyManual` / `ManualOf`）同步改为 `model.Track`，其中 `ApplyManual` / `ManualOf` 直接使用 `*model.Manual`，装配层不再做 raw map 转换。
- 已完成 `provider` 包的 6 项：`SearchAll` / `SearchAllOnly` / `Source.Search` / `SearchNetease` / `SearchQQ` / `PlatformAlbumCoverURL` 统一改用 `model.Track` / `model.Album`；同构的内部检索入口 `searchKugou` / `searchKuwo` / `searchLRCLIB` / `qqLegacySearch` 一并迁到 `model.Track`。`albummeta.probeForCandidates` 返回 `model.Track`，`metadata_scrape`、`match`、`jobs`、`httpapi` 调用方直接传 typed 曲目或专辑；`provider` 内部通过 `track.Meta()` 调用 `core` 的类型化 scoring helper（`TitleVariants` / `ScoreCandidatePy`），调用方公开签名已无 raw map。
- 原 72 项“待后续类型化”中，确认属于前端/HTTP/i18n/job summary 载荷而保留 `json` 的 10 项：`albummeta.AlbumVersionsForAPI`、`albummeta.CandidatesPayload`、`albummeta.TrackMatchCandidates`、`provider.ListSources`、`provider.DiagItems`、`provider.DiagSnapshotAndClear`、`provider.CookieHealth.Params`、`scan.Progress.Params`、`scan.ScanResult.Stats`、`match.SuggestOnlineArtistAliasesWithCfg`；这些条目的 `reason` 已改为具体协议边界，不再使用“待后续类型化”措辞。
- 已完成 `model.Track` 的历史扩展字段类型化：原 `Track.Extra` 中所有有业务含义的稳定键（专辑/歌手归组、标签与封面缓存、扫描签名、自动刮削、人工标记、歌词复核、比对与无损结论等）全部提升为 `Track` 显式字段；`Manual` 与 `TrackCompare`/`TrackLossless` 的已知键同样结构体化，未知历史/插件键继续在各自的 `Extra` 中原样透传。`Track.Extra` 只保留未知字段透传职责，旧的 `Track.SetExtra`/`DeleteExtra` 写入口已移除；读音频失败标记改为进程内瞬时不落库字段。codec 通过出现位保持历史空值键的 JSON/SQLite 往返形状，对外字段、协议与判定结果不变。
- 规则：**不新增跨层未类型化参数**；`domain` 项只减不增，`json`/`config`/`error` 边界必须有具体理由，且 `check_typed_boundaries.py` 会拒绝在非 `domain` 条目上使用“待类型化/待迁移/评估是否类型化”措辞；确需新增边界时写明理由并标注或登记完整元数据。
- 迁移顺序：`fix`、`match`、`scan`、`albummeta`、`provider`、`core`、`model` 的门禁登记项均已完成；`model` 的 `Obj`/`ObjExact`/`*FromObj`/`*ToObj` 继续只作为显式 codec 边界，`core` 的 `FinalizeLyricText` / `AnalyzeLyric` / `EnrichCandidates` / `ScoreCandidatePy` / `TitleVariants` / `TrackSearchVariants` 已改为接收 `core.TrackMeta` 类型化参数，生产调用方统一由 `model.Track.Meta()` 投影，不再为算法调用走 `Track.Obj()`；测试与 parity 夹具同步改用 `core.TrackMeta`。专辑元数据流程统一使用 `model.Album`（`Clone`/`SetExtra`/`IsEmpty`），动态字段保存在 `Extra`，`AlbumMetaFields` 类型已删除；真实 JSON/配置/错误协议边界保留，不追求清零。`scan` 包级 raw 钩子与 `albummeta` manual 负载适配已清理完毕，后续若继续清理，按新出现的具体边界单独立项，不为了形式统一扩大改造范围。

### 4.2 大包

- `internal/store/repo` 已从 `internal/store` 拆出：迁入 `repo*.go`、`db.go`、`db_state.go` 与 `tracks_typed.go` 及其仓储测试；`store` 保留 `Repo`/`Change`/`SQLiteStats` 等类型别名与 `OpenRepo`、`DbRead`、`DbChange`、`TrackPage`、扫描断点、`RepairLibraryDB` 门面，曲库路径、日志、原子写与损坏留档命名由 `store` 通过 `repo.Hooks` 注入。子包禁止反向 import `store`，原有导出入口、行为与 JSON/SQLite 契约不变。
- `internal/store/path` 已从 `internal/store` 拆出：迁入 `root_policy.go`、`safe_path.go`、`safe_finalpath_*.go` 与路径策略测试；`store` 保留 `RootClass`/`RootPolicy`/`PathRelation` 等类型别名、常量与公开函数门面，以及读取配置快照的 `RootPolicyForConfig`/`RootPolicyForRoots`。白名单快照与版本由 `path` 子包持有，只依赖 `core`/`atomicfs`，禁止反向 import `store`；配置同步后由 `store` 递增 `ConfigSnapshotVersion`，原有判定与调用入口不变。
- `internal/store` 的 `config*` 与 `authorized.go` 暂不拆，等出现独立依赖或测试节奏后再评估；不为凑足五个子包硬拆。
- `internal/jobs` 暂不搬任务族（`watch*.go` 与 `Manager`/`Job`、槽位、自动刮削、通知、入库账本共变），也不预造任务上下文/调度器接口：任务核心逻辑直接使用 `*Job`，提交经 `Manager.SubmitTask`，避免单实现接口增加转发样板。新增任务族优先独立类型/文件族，不向 `jobs_manager.go` 堆调度逻辑；仍不把 `*jobs.Job` 全部字段变成跨包公共面，出现独立依赖、独立测试节奏和独立变更频率后再评估 `jobs/tasks/xxx`。
- `internal/httpapi` 保持单包，继续按域文件组织并减少 `WriteErrC` 样板，只有出现独立依赖与独立测试节奏的域才评估拆子包；规范化阶段按 `§4.6` 把业务用例下沉到 `app` 的窄服务，`httpapi` 只保留鉴权、解码、调用用例、错误映射与响应编码/流式传输。
- 拆分边界纪律：依赖单向（子域不得反向 import `store`/`jobs`）；公共面克制（新增导出 API 要有明确消费者，不为拆包先造接口）；文件族纪律（`config*`、`repo*`、路径族只走公开入口，不互相调用未导出 helper）；先搬已有自然接口的模块（`store/repo` 已有 `Repo` 接口），无接口的 `jobs` 任务族先留缝不搬。

### 4.3 遍历

已迁入 `fswalk` 的遍历：

- `internal/organize/collect.go`（扫待整理目录：隐藏项、系统目录、写入事务残留、软链根逻辑前缀与嵌套软链跳过均由 `fswalk` 统一处理）
- `internal/library/relocate.go`（扫音乐根建索引：软链根逻辑前缀、嵌套软链文件/目录跳过由 `fswalk` 统一处理）

两处均补了 `fswalk` 行为夹具测试，覆盖过滤/递归与软链边界。

保留专用语义、不强制迁移的位置：

- `internal/httpapi/server_cue.go`（限深 3 层、逐目录 ACL、软链不跟随）
- `cmd/losslessprobe/main.go`（独立诊断 CLI）

门禁规则：`filepath.Walk` / `filepath.WalkDir` 只允许 `internal/fswalk/` 与 `tools/primitive_calls_allowlist.json` 中的逐文件例外；每条例外必须带 `owner/reason/review_after`。新增代码若需要与扫描/监听相同的软链、隐藏项、排除与目录去重语义，统一走 `fswalk`。

### 4.4 未走 `filetx` 的原子改名

`fix`、`intake`、`cue`、`jobs`、`media`、`playback`、`httpapi`、`store` 中仍有直接调用 `atomicfs.Rename*` 的路径。

- `atomicfs.RenameRetry` 只允许 `internal/filetx/` 与 `tools/primitive_calls_allowlist.json` 中的逐文件例外；现有例外按 `domain-recovery`（CUE/账本/曲库恢复）、`metadata`（配置/日志/端口/入库账本）、`cache`（封面/试听缓存）逐条写明理由，不强制迁移。
- `RenameNoReplace` 单步原子改名（如 `fix/fix_audio`、`cue` 恢复）保留，不要求走 `filetx`。
- 真正的边界是：**覆盖已有用户文件且需要 staging、备份、回滚时强制走 `filetx`**；已有 `organize`、`media/write_tags` 已走该路径，新增覆盖写不得绕过。

### 4.5 低风险后续项

- 已完成：`internal/httpapi/server_diag.go` 的 `cookieCheck` 创建 `provider.Runtime` 时绑定 `r.Context()`，客户端断开立即中断平台探测；`internal/fix/fix_audio.go` 的 `ActReplaceLyric` 通过 `RunActionWithOptions(ctx, ...)` 接收任务上下文并绑定到平台检索运行时，任务取消不再等待 20 秒检索预算；两项均已补回归测试（`TestCookieCheckBindsRequestContext`、`TestReplaceLyricBoundsSearchByContext`）。
- 已完成：仅测试使用的旧 map 解析辅助函数已移出生产文件（`jobs_integrity.go` 的 `integrityConfigFromOrg` 移到 `integrity_metadata_test.go`，`organize/region_config.go` 与 `notify/config.go` 的 `configFromMap` 及配套旧口径解析移到对应 `_test.go`），`internal/store/config_patch_types_test.go` 已更名为 `config_patch_validate_test.go`。第 4.5 节已无剩余低风险项。

### 4.6 规范化结构收口（2026-12-30 起）

> 契约：字段所有权与读模型边界见 [TRACK_OWNERSHIP.md](TRACK_OWNERSHIP.md)；codec 包与兼容测试契约见 [TRACK_CODEC_CONTRACT.md](TRACK_CODEC_CONTRACT.md)。本阶段以“彻底规范化、后续维护方便、便于加功能”为首要目标，门禁脚本只是护栏，不能反过来决定设计；外部 JSON/SQLite/前端协议与判定结果保持不变。
>
> 记录口径：阶段 1–6 为项目自有的实施阶段编号（阶段 2 分 2-1、2-2、2-3）；ADR 0001–0005 对应 `docs/adr/` 下项目自己的决策记录，审核修复按提交哈希与事实记录，不再沿用外部方案或审核报告的临时字母代号。

| 阶段 | 内容 | 状态 |
|---|---|---|
| 阶段 1 · 契约文档 | 仓库内契约文档：所有权矩阵（28 持久化领域 + 48 上下文/派生 + 3 codec/瞬时）、codec/read-model 契约、文档同步 | 已落地文档；`docs/TRACK_OWNERSHIP.md`、`docs/TRACK_CODEC_CONTRACT.md`、`ARCHITECTURE.md`/`MODULES.md`/`REFACTORING.md` 已更新 |
| 阶段 2-1 · 编解码合并 | 建立 `internal/model/codec`，迁入 `Track` 三方合并；`library.MergeTrackSave` 保留薄兼容入口委托；新增合并契约测试 | 已完成（本地验证 `go test ./internal/model/codec ./internal/library` 通过）；不修改 300 处 `model.Track{...}` 字面量 |
| 阶段 2-2 · 持久化聚合 | `TrackRecord` 持久化聚合、`present` 出现位、`Obj/FromObj`、`MarshalJSON`、`Clone` 迁入 codec；仓储 JSON/SQLite 往返切换并通过黄金/往返契约测试 | 已完成（2026-12-30，本地 `go test ./... -count=1` 通过）：Track/Album/Library/Issue 编解码迁入 `internal/model/codec`，`internal/model/codec.go` 删除；出现位定义下沉 `model/presence` 并经 `presence_bridge.go` 共享；仓储 JSON/SQLite 边界统一调用 `codec.Obj/TrackFromObj`；新增 `track_codec_test.go` 黄金/嵌套空值/快路径契约测试。物理字段分组与状态拆分留阶段 2-3/5，`model.Track.Clone` 暂留作领域 helper |
| 阶段 2-3 · 状态与出现位 | 状态 setter 与出现位分离，补 `Lossless` 等统一状态 helper；清理 `model` 根包旧 codec 入口（确认无调用方后删除） | 已完成（2026-12-30，本地 `go test ./... -count=1` 通过）：出现位读写集中到 `model/presence_bridge.go`，状态 setter 只调用 `mark/clear/copyPresence` 意图方法；新增 `Track.SetVerify/ClearVerify`、`SetCompare/ClearCompare`、`SetLossless/ClearLossless`，`jobs`/`scan` 的直接赋值收口到 helper 并补契约测试；旧 `model/codec.go` 已在阶段 2-2 删除。`model.Track.Clone` 保留为领域值深拷贝 helper |
| 阶段 3 · HTTP 业务下沉 | HTTP 业务下沉为 `app` 窄用例服务（按域提交）；全局状态/`init()` 函数钩子改显式装配（`bootstrap.Deps`/组件构造参数，按组件注入、不造 mega Runtime）；文件写入继续走 `filetx`/repo 事务 | 已完成（2026-12-30 完成主体迁移，入口形态由 §4.7/§4.8 收口；下文历史步骤名中的 app 包级函数均已收为服务方法或未导出 helper）：① 已迁出批量标签编辑用例 `Service.EditTracksTags`（选目标、写盘、重算 `album_id`、保存索引、迁移专辑元数据与 pin 生命周期）及 `Service.SaveAlbumMetaEdit`；HTTP handler 只做解码、租约适配与响应映射；标签编辑/专辑重算测试迁入 `app`。② 已迁出专辑元数据编辑用例 `Service.EditAlbumMeta`（写前租约校验、写盘、部分完成判定、重算 `album_id` 与保存）、`Service.AlbumTracksForMetaEdit` 与专辑标签预览 `Service.AlbumTagPreview`；对应 HTTP handler 仅保留参数解码/校验、租约适配与响应映射。③ 已迁出曲库统计只读聚合与版本缓存 `Service.LibraryStats`（地区分类、状态/问题/歌手/格式/时长统计）；HTTP `libraryStats` 仅做响应映射。④ 已把 `cmd/musiclibdoc/bootstrap.go` 的隐式 `init()` 改为显式 `wireBootstrapHooks()`（`main` 与 cmd `TestMain` 分别调用）。⑤ 已迁出平台状态快照与连通性探测 `app.SourcesSnapshot`/`app.SourcesProbe`（注册表清单、关闭状态、并发探测与 45 秒总超时），`httpapi` 仅做方法校验与响应映射。⑥ 已迁出专辑匹配元数据写入 `Service.SaveAlbumName`/`Service.UnmatchAlbums`，HTTP 仅解析提交字段与错误映射。⑦ 已把入库账本后台维护 `IntakeMaintenance` 从 `httpapi` 迁到 `app`（过期归档、已落位且已入库记录推进到 scanned），`cmd` 定时入口直接调用。⑧ 已把手动写入扫描槽位租约收口到 `jobs.Manager.BeginManualWrite`/`jobs.ManualWriteLease`（整理/自动任务互斥、等待与取消、心跳租约、有效性/释放），HTTP 仅映射错误与传递 `Valid`/`Alive`，不再直接拼槽位 token 或操作 `ClaimScanSlot`/`ReleaseScanSlot`。⑨ 已把整理改标签后的曲库索引同步下沉为 `app.Service.SyncLibraryIndexAfterOrganizeTag`（按当前标签重建记录、重算 `album_id`、迁移专辑元数据），标签重读由 HTTP 以回调注入 `jobs.RecheckTrack`。⑩ 清理重复的日志全局钩子：`httpapi` 与 `jobs` 直接调用 `store.Logf`，`bootstrap` 不再注入 `httpapi.Logf`/`jobs.Logf`；保留仍有测试或跨层封装需求的 `notify.Logf`、`jobs.JobLogf`、`scan`/`fix.Logf` 钩子。⑪ 已把歌手地区列表、手工归类与缓存忘记下沉到 `app`（`Service.Regions`/`SetRegionManual`/`ForgetRegion`，含地区视图口径、配置写入和 skip 记录），HTTP 只做鉴权、参数解码与响应/错误映射；地区识别任务启动仍由 HTTP 编排。⑫ 已把配置保存用例下沉到 `app.Service.SaveConfig`（补丁校验/清洗、旧根快照、fnOS 宽根告警、端口临时文件预检与原子提交、`scan` 缓存失效）；`app.WritePortValue` 同时收敛首设端口写入，`httpapi` 只保留鉴权、运行时端口告警与脱敏响应。⑬ 已把平台 Cookie 体检与歌词源网络探测下沉到 `app.Service.CookieCheck`/`NetProbe`（返回类型迁为 `app.CookieCheckItem`、`app.NetProbeResponse` 等），HTTP 只保留方法/权限与响应映射。⑭ 已把目录权限体检快照/告警消费、启动/取消与失败清单文本下沉到 `app.Service`（`DirProbeSnapshot`/`RefreshDirProbe`/`CancelDirProbe`/`DirProbeFailedReport`），HTTP 保留访客校验、方法与下载响应头。⑮ 已把 `/api/status` 的曲库状态统计与版本缓存下沉到 `app.Service.StatusStats`（`StatusStats` 类型、`trackHasInfo` 判定），HTTP 只做任务快照与访客隔离。⑯ 删除已无生产调用的 `albummeta.Logf` 全局函数变量与对应装配/测试覆盖。⑰ 已把运行日志尾读（`LogsText`）与整库问题清单 CSV 流式导出（`WriteReportCSV`、CSV 公式注入转义、日志切尾）下沉到 `app`，HTTP 只保留权限、方法与下载响应头。⑱ 已把配置损坏恢复下沉到 `app.Service.RestoreCorruptConfig`（损坏状态校验、选择备份、审计补写），HTTP 只保留方法/来源/CSRF 校验与错误映射。⑲ 已把封面管线诊断文本报告（`album_dir`/新老封面字段覆盖率、按专辑抽样查找/内嵌/最终封面）下沉为 `app.Service.WriteDiagCoverReport`，HTTP 只保留访客校验与 `text/plain` 响应头。⑳ 已把通知测试用例下沉为 `app.Service.SendNotifyTest`（表单 `notify` 值覆盖、只写凭据沿用已保存值、通道选择），HTTP 只做请求体解码与响应。㉑ 艺人分组归一化下沉到叶子包 `internal/artistkey`（`Key`/`GroupKey`），`provider` 直接调用该包，删除 `provider.ArtistNormKey` 函数变量、`ArtistNormKeySafe` 兜底与 `bootstrap` 注入，`scan.ArtistNormKey` 保留为包内/调用方兼容包装。㉒ 清理剩余日志全局注入：`notify`/`fix`/`scan`/`jobs` 的日志默认出口直接指向 `store.Logf`/`store.LogfJob`（包级变量收为同包测试钩子），`app` 改为直接调用 `store.Logf`；`bootstrap` 删除四项日志赋值。㉓ 把音频试听诊断（`/api/diag/audio` 的 stat、ffprobe、转码判定、FLAC 修复缓存与 open 分段）下沉为 `app.Service.DiagAudio`，ACL/探测/修复缓存通过 `app.DiagAudioDeps` 窄回调传入；`DiagnoseStatFailure` 同步归 app，HTTP 保留兼容包装。㉔ 专辑规范名读取实现迁到 `store.LoadAlbumMeta`（兼容 `albums`/旧 `album_meta` 合并），`albummeta.LoadAlbumMeta` 保留包装；`scan`/`match` 默认直接读 store 并将变量收为同包测试钩子，删除 `bootstrap` 两处注入。㉕ 专辑包曲目读取/按 id 查找/批量保存/人工标记读取默认直连 `library.Tracks` 与 `model.Track.LoadManual`（变量收为同包测试钩子），删除 `bootstrap` 四项注入；仅保留仍需外层注入的 `RecheckTrack`/`ApplyManual`。㉖ `scan`/`match` 曲目列表读取默认直连 `library.Tracks.Each`（合并只读/完整视图注入为单一 `trackList` 同包测试钩子），删除 `bootstrap` 三处 TrackList 注入与 `trackListTyped` 装配函数。㉗ 单曲复检 `RecheckTrack` 与封面落盘失败兜底迁入 `fix` 作为唯一实现（`jobs.RecheckTrack` 保留委托包装），`albummeta` 默认直连 `fix.RecheckTrack`/`fix.ApplyManual`，`scan.ManualOf` 默认直接读取 `model.Track.LoadManual`，删除 `bootstrap` 三项注入并同步迁移相关测试。㉘ 把单段频谱缓存/整形与全曲时频谱计算下沉到 `app.Service.TrackSpectrum`/`TrackFullSpectrum`（`SpectrumResponse`/`FullSpectrumResponse` 字段与 JSON 协议不变），HTTP 只保留曲目 ACL、ffmpeg 路径解析与错误/中止映射，相关测试迁入 `app`。㉙ 把 CUE 列表遍历/解析/访客路径脱敏与分割、补标签前置校验下沉到 `app.Service.CueList`/`CueSplitPlan`/`CueTagPlan`，HTTP 仅保留参数解码、任务启动与错误映射；CUE 单测迁入 `app`。㉚ 把手动封面缓存清理（槽位互斥/损坏保护/租约续租与中止/结果文案）和状态长轮询下沉到 `app.Service.CoverGC`/`CoverGCStatus`，HTTP 仅保留访客/方法门禁与响应映射；封面 GC 租约单测迁入 `app`。㉛ 抽取叶子包 `internal/albumslot` 承载专辑槽位映射算法，`albummeta.TrackSlotMap` 保留包装，`match.TrackSlotMap` 默认直连 `albumslot` 转换函数并删除 `matchTrackSlotMap` 装配钩子，匹配适配测试迁入 `match`。㉜ 把无损检测启动（互斥检查、参数归一、任务启动）与缓存统计/试听缓存清空下沉到 `app.Service.LosslessStart`/`MediaCache`/`ClearPlayCache`，`httpapi` 仅保留方法/写权限、参数解码、槽位与启动回调、审计登记和响应映射。㉝ 抽取叶子包 `internal/albumdetail` 承载跨平台专辑详情解析与缓存（`AlbumDetailFor`/`AlbumDetailNetease`/`DetailCached`），`match` 专辑曲目表回退默认直连 `albumdetail.AlbumDetailFor`，删除 `match.AlbumSongsMeta` 与 `bootstrap.albumSongsMeta` 注入；`albummeta` 保留兼容包装，详情缓存测试断言同步到新包。㉞ 抽取静态平台配置键目录 `internal/providerkeys`，`store` 直接读取平台键/Cookie 键/缺键即关键，删除 `store.SetProviderKeys` 与可变包级注入状态；`provider.Names/CookieKeys/OptInKeys` 共用同一目录，bootstrap 删除平台清单注入，并用 provider 包测试钉住注册表与目录一致。㉟ 把人工标记重挂 `ApplyManual`、联网核对 `ApplyVerdict`、歌词比对 `ApplyCompare` 与歌词问题清理实现迁入 `internal/scan`（直接复用扫描的问题列表/状态重算/占位歌词写入），删除 `scan.ApplyManual/ApplyVerdict/ApplyCompare/ManualOf` 全局钩子、`bootstrap.wireBootstrapHooks` 与 cmd 的 TestMain 装配；`fix` 保留同名兼容包装，扫描内部只留同包测试缝隙。㊱ 把歌词编辑器读取/预览、保存（默认预检、留底写入、复检入库）与整体偏移（范围校验、读取折算、错误映射）下沉到 `app.Service.LyricsEdit`/`LyricsPreview`/`SaveLyrics`/`OffsetLyrics`；`jobs.CommitLyrics` 通过 `LyricsCommitFunc` 窄回调注入，HTTP 仅保留曲目 ACL/访客判定、参数解码与响应映射。㊲ 把歌词候选定位（优先采用前端带回正文，否则按 source+id/title 重新检索）下沉为 `app.Service.PickLyricCandidate`，HTTP 候选保存只保留曲目 ACL、参数解码与任务入队；对应测试改走 app 用例。㊳ 把待整理预览收集缓存迁入 `app.Service.CollectOrganizePreview`/`InvalidateOrganizePreview`，HTTP 只保留请求身份/配置版本缓存 key 拼装、ACL、脱敏与错误映射；缓存命中/过期/失效测试迁入 `app`。㊴ 把待整理预览的响应结构、规划条目/汇总投影与访客脱敏（`BuildOrganizePreview`/`MaskOrganizePreviewItems`/`MaskOrganizePreviewWarnings`）收口到 `app`，HTTP 仅负责 ACL、参数与错误映射；视图脱敏测试改走 app；其余域用例已由 §4.7/§4.8 收口 |
| 阶段 4 · 读模型 | 读模型落地：HTTP/任务页用 `readmodel.TrackView`/`LibraryRawView`，scan 只产出数据、不构建展示视图；视图构建与缓存留在 app，纯投影/脱敏在 `internal/readmodel` | 已完成（2026-12-30 完成投影下沉；①–④ 先下沉到 app，随后按 §4.7 将纯投影/脱敏文件迁入 `internal/readmodel`，视图构建与缓存留在 app；其余由 §4.7/§4.8 收口）：① 已把访客任务快照读模型（`ViewerJobSnapshot`/`ViewerJobList`/`ViewerJobSnapshotView`，剥离日志/结果/事件/路径字段且不修改入参）下沉到 `app`，`httpapi` 任务路由只调用模型取快照并编码响应。② `app` 读模型/写用例直接访问 `store.LibraryCache()`，删除 `scan.LibraryCache` 别名（scan 只保留视图构建回调注入）。③ 配置客户端/访客脱敏投影与自动刮削递归脱敏搬到 `app/config_projection.go`（`ProjectClientConfig`/`ProjectViewerConfig`/`MaskAutoScrapeValue`/`MaskAutoScrapeParts`），路径脱敏规则与跨平台 `PathBaseName` 搬到 `app/viewer_text.go`；HTTP 保留原函数名薄包装与本包进程端口/请求访客判定。④ 最近入库读模型下沉到 `app/intake_view.go`（`Service.IntakeRecent`、`BuildIntakeItem`、`IntakeRecentView`/`IntakeItemView`/`IntakeNotePartView`、分页与专辑归并），`app/viewer_projection.go` 收口访客路径裁剪、专辑键哈希、备注递归脱敏、访客错误参数与路径视图副本投影；HTTP 只解析查询参数、判定访客并保留测试兼容包装。⑤ 曲库展示视图构建与缓存装配迁到 `app`（`library_view_build.go`/`library_view_rows.go`/`library_title_view.go`/`library_view_builders.go`），删除 `scan` 视图构建与 `librarycache.go init()` 注入；`app.InstallLibraryViewBuilders` 由 `cmd/musiclibdoc/serve.go` 组合根显式调用，视图测试迁入 `app`，排序/名称/艺人等数据辅助随后由步骤⑥–⑫继续迁出，最终 app 生产代码不再依赖 scan。⑥ 专辑目录/分盘判定的纯命名规则（`LooksLikeAlbumFolder`/`SplitDisc`/`LooksLikeAlbumAsArtist`/`InferArtistFromAlbumDir`）下沉到 `naming`，`app` 视图直接调用 `naming`，`scan` 仅保留同包薄包装供扫描流程与测试使用并从 `scan_view_exports.go` 删除对外转发。⑦ 歌手解析、别名归一、专辑艺人投票、专辑分组元数据与回退专辑名归并迁入 `internal/artistmeta`（层3，仅依赖 core/artistkey/model/seed/store）；`app` 的标签编辑、曲目重算与曲库视图直接调用 `artistmeta`，`scan` 保留薄包装与包内测试入口，删除 `scan_view_exports` 中对应导出。⑧ 音频名归一/判重（`AudioNameKey`/`SameAudioName`）、版本后缀剥离、专辑展示名与回退专辑标记剥离迁入 `naming`；`app` 读模型与标签编辑直接调用 `naming`，`scan` 保留扫描与包内测试薄包装。⑨ 曲目排序与单曲专辑判定迁入 `internal/albumview`（层1，仅依赖 core/model），`app` 曲库视图直接调用 `albumview`，`scan` 保留薄包装和包内测试入口。⑩ 曲目问题列表读写、问题码标签映射、状态重算、重命名开关缓存与问题增删迁入 `internal/trackissue`（层2，依赖 model/store）；`app` 读模型、状态统计和配置保存直接调用 `trackissue`，`scan` 保留扫描/修复流程薄包装，清理 `scan_view_exports` 中问题标签与重命名导出。⑪ 封面目录查找缓存、封面内容寻址哈希/容量配置、封面 URL 构建、旧库封面引用批写与内嵌封面路径选择/已落盘缓存迁入 `internal/coverlib`（层3，依赖 model/media/store）；`app` 读模型、诊断与缓存统计、专辑标签编辑、`httpapi` 封面路由与 `albummeta` 刮削直接调用 `coverlib`，`scan` 保留扫描流程薄包装并删除已清空的 `scan_view_exports.go`；`app` 生产代码已不再依赖 `internal/scan`（并由模块依赖门禁锁定）。⑫ 已把封面引用统计/GC、专辑封面哈希与定位、内嵌封面按需补读/负缓存全部迁入 `internal/coverlib`；HTTP 封面路由与 `jobs` 自动 GC 直接调用 `coverlib`；新增叶子包 `internal/scanstats` 承接扫描运行累计计数，HTTP `/debug/metrics` 只读 `scanstats.Stats()`。`httpapi` 生产代码已不再依赖 `internal/scan`；读模型与访客脱敏投影均已收口 |
| 阶段 5 · Track 字段分组 | `model.Track` 字段分组/收窄（仅在出现独立生命周期/写入方时做），状态物理类型落叶子包 `model/state` 并按组匿名嵌入，流程包保留类型别名与状态变更入口 | 已完成（2026-12-30，本地全量 `go test ./... -count=1 -p 1` 通过）：新增 `internal/model/state` 叶子包承载 `NoteParams`/`Issue`/`Verify`/`Compare`/`Lossless`/`Manual` 及 Clone/NoteParams/出现位/失效标记方法，定义匿名嵌入分组 `Display`/`Scan`/`Review`/`ManualFlags`/`Auto`/`Cover`/`LosslessState`；`model.Track` 保留核心身份/路径/歌词/标签/文件字段、`Extra`、`present`、`audioReadFailed`，其余状态字段按组嵌入，旧类型名与 `NewTrackVerify`/`CloneValue`/`WriteManual` 保留兼容入口；含状态字段的 `Track` 字面量改为嵌套分组写法（22 文件）；`codec` 新增显式 `trackJSON`/`trackJSONOf` 维持历史字段顺序/类型/`omitempty` 与快路径 JSON，`mergeTrackTyped` 改为按匿名嵌入分组叶子递归三方合并，避免整组覆盖并补组内独立字段合并测试；对外 JSON/SQLite/前端/判定契约不变 |
| 阶段 6 · 依赖与边界收口 | `scan` 跨族边界、`store` cache/dirprobe、`jobs` 窄依赖与最终依赖收口（含依赖门禁按新边界同步） | 已完成（2026-12-30 结构与质量门禁闭环；2027-01-01 已完成 fnOS 测试虚拟机回归、浏览器 10 页验收、Samba/CIFS 只读挂载与 9000/10 万级曲库基准；最终交付剩余项见 §6）：① 签名纯函数与旧秒级签名兼容迁入 `internal/tracksig`，删除 `scan/scan_sig_legacy.go`，`scan`/`jobs` 签名调用收口；② 自动刮削基线迁移实现迁入 `internal/jobs/auto_baseline.go`，`scan_analyzer.reuseOldTrack` 不再写 `AutoSig/AutoTrySig`，只更新签名并按旧签名标记脏；③ `jobs` 问题增删与签名匹配改用 `trackissue`/`tracksig`，生产剩余 `scan` 依赖限于任务编排执行、配置/路径辅助与扫描结果；④ `naming` 承接 `TitleFromStem`/`TrackID`/`InstrumentalLrc`/`NormTrackNo`，`albummeta`/`match` 直接调用 `naming`/`artistmeta`，`AudioRenameTarget` 归 `fix`，`internal/trackstate` 承接 `ApplyManual`/`ApplyVerdict`/`ApplyCompare`/歌词问题清理与占位歌词写入，`scan`/`fix` 共用；`albummeta` 与 `match` 生产代码不再依赖 `scan`，`fix` 仅复检路径保留扫描检测依赖；⑤ `store` 曲库缓存删除包级 `LibraryBuilder`/`SkeletonLibraryBuilder` 变量，构建器收为 `LibraryCacheT` 实例状态并由 `SetBuilders`/`SetLibraryBuilder`/`SetSkeletonBuilder` 显式安装（组合根 `InstallLibraryViewBuilders` 调用），测试通过返回旧值恢复；⑥ 目录探测引擎抽到 `internal/dirprobe`（`Options` 显式注入根/排除/软链白名单/日志/取消/进度），`store` 保留状态机、配置适配与兼容类型别名；⑦ 分层门禁与架构表登记 `model/state`、`tracksig`、`trackstate`、`dirprobe`，`match` 分层依赖更新。最终交付剩余项见 §6（推送、远端 CI、最终 FPK 打包/升级回滚、默认 balanced 档实测） |


验收要求（不得以门禁替代）：Track JSON 黄金测试（空值/缺失键/未知键/数值字符串混用/嵌套形状/`disc_no`）、SQLite 旧数据往返、`present`/merge/`MarshalJSON` 契约测试、HTTP 路由/响应快照、文件写入事务/回滚/并发测试、10 万级曲库扫描与编解码/首屏性能基准；fnOS 测试虚拟机回归、浏览器 10 页验收、Samba/CIFS 只读挂载与全速档基准已完成，最终交付项见 §6。

### 4.7 app 服务入口与 readmodel 收口（2026-12-30）

- **app 入口：** 新增 `IntakeService`；整理/CUE/标签/入库/配置/诊断域的命令方法全部收回到对应窄服务。包级导出函数从 78 降到 3（`New`、`NewWithTracks`、`InstallLibraryViewBuilders`），组合根持有 8 个服务、93 个公开用例方法；`httpapi` 生产代码中 `app.<命令函数>` 调用为 0，只保留 `app.New`/`app.NewWithTracks`、服务方法与必要 DTO。完整归属/调用方/保留理由见 [APP_API.md](APP_API.md)。
- **读模型分包：** `view_types.go`、`viewer.go`、`viewer_text.go`、`viewer_projection.go`、`viewer_job.go`、`config_projection.go` 及 `LibraryRawView` 从 `app` 迁到 `internal/readmodel`；视图构建与缓存仍在 `app`。`readmodel` 只依赖 `core`/`model`/`model/codec`/`intake`/`provider` 与标准库，依赖门禁登记为层 5 并禁止回引 `app`/`httpapi`/`jobs`/`store`/`scan`。对外 JSON/SQLite/HTTP 协议不变。
- **httpapi 依赖复核：** 当前直接 import 22 个内部包（含 `pathguard`）；`store` 只承担会话/认证、配置快照与补丁、路径 ACL/根策略、日志审计、数据目录/版本、诊断快照及分页查询协议 DTO，不直接调用曲库业务读写方法；分类保留/收缩清单见 [APP_API.md](APP_API.md)。
- **测试补齐：** 新增 `internal/model/track_contract_test.go`（`Track.Clone` 深拷贝/出现位/人工标记/Library 排序与深拷贝）、`internal/readmodel/readmodel_contract_test.go`（`LibraryRawView` JSON、`TrackForViewer` 不改入参、配置脱敏投影）、`internal/app/service_usecases_test.go`（8 个服务各一组成功与主要失败分支直接用例）；`viewer_test.go`/`viewer_job_test.go` 随迁到 readmodel。
- **门禁同步：** `typed-boundaries` 基线把旧 `internal/app/view*`/`config_projection.go` 路径迁到 `internal/readmodel` 并登记 9 个新的 JSON 投影边界，当前 78 项（`domain` 0、`json` 62、`config` 7、`error` 9）；`check_module_deps.py` 增加 readmodel 层 5 与禁止依赖；本地全量 `go test`、改动包 `go test -race`、gofmt、staticcheck、go vet 与全部 Python 门禁通过。
- **后续验收：** §4.7 收口时的交付项已在 2027-01-01 的 fnOS 测试虚拟机回归中完成（结果见 §3/§6）；本地提交仍未推送 GitHub，最终 FPK 打包与远端 CI 见 §6。

### 4.8 httpapi 生产请求路径依赖注入一致性（2026-12-31）

- **收敛范围：** 删除 `httpapi` 生产代码中通过 `app.New()` 绕过 `Server.App` 的兼容/测试 wrapper（`diagnoseStatFailure`、`tagDetail`、`decodeCoverRaw`、`outcomeResponse`、`intakeAlbumKey`/`intakePage`/`intakeItem`/`intakeTagTarget`/`repathedSidecars`、`firstSetupWritePort` 等），包内复用的解码/错误处理 helper 改为 `*Server` 方法并统一走 `s.appSvc().<Service>.<Method>`；`cmd/musiclibdoc` 后台维护改为启动时构造一次服务复用。
- **注入规则：** `app.New()` 仅允许出现在 `httpapi.NewServer` 构造、`appSvc()` 零值默认回退、进程启动/后台维护入口和测试入口；`app.NewWithTracks` 仅用于测试入口。`httpapi` 生产请求路径不再构造服务实例，生产直接 import `app` 的文件数从 20 降到 16。
- **仓储单源：** `app.Service` 新增 `TrackRepository()` 只读访问器，`httpapi.Server.repo()` 直接委托 `s.appSvc().TrackRepository()`；删除 `Server.tracks` 字段，替换 `Server.App` 后只读查询与用例写入共享同一注入仓储，不会出现两个仓储源。
- **测试同步：** `httpapi` 测试中旧 wrapper 调用改为测试入口直接调用 `app.New().<Service>.<Method>`，`buildOrganizeOneResponse` 测试同步传入 `OutcomeResponse`；`TestSyncLibraryIndexAfterOrganizeTagsRefreshesRecord` 改为通过 `/api/organize/tags` 生产 handler + 注入的仓储 spy 验证同步闭包确实走 `Server.App` 并刷新索引，新增 `TestServerRepoFollowsInjectedApp` 覆盖 `Server.repo()` 跟随注入仓储；完整测试/门禁结果见本地提交记录。结构与依赖方向未变化，不扩大为本轮结构重构。


### 4.9 审核修复与最终收口（2026-12-31–2027-01-01）

- 阶段 6 之后完成多轮全量审核修复（`f14cb4e`、`925a805`、`e3ccb44`、`a252536`、`b7b893f`），不改外部 JSON/SQLite/HTTP 协议：专辑详情缓存改为有界 LRU + singleflight 并修复 panic 时同键等待者收尾；入库来源键缓存改为 LRU（满载只淘汰最久未用一项）；预写日志/落位恢复补哈希传递并统一 pending settle 入参；整理覆盖、CUE 分组发布与恢复、扫描封面提交失败清理、入库指纹采样与回退判定同步收口。
- 路径与访客安全：歌词写入 `WriteTextVerified` 对非 `fs.ErrNotExist` 的读取错误（含软链/非普通文件、读取期间被替换、超限）一律中止并返回 `lrc_write_io`；`filetx.NewBackup` 用 `Lstat` + 打开后 `SameFile`/普通文件校验拒绝软链/目录，避免库外文件落入留底；修复专辑刮削/移除、占位歌词等路径软链边界与访客搜索/配置脱敏中的泄漏（`a252536`）。
- 门禁与验证：`.github/workflows/audit.yml` 的 Go 版本改为 `go-version-file: go.mod`，覆盖率门禁补 `--targets --strict`；前端 `App.shell.test.tsx` 改用 `waitForElementToBeRemoved` 消除调度 flake；`WriteTextVerified` 软链拒绝与 `filetx.NewBackup` 增加回归测试。最终验证结果见 §3，fnOS 虚拟机回归与 10 万基准见 §6。

## 5. 明确不做

- 不追求 `Obj` / `map[string]any` 数量归零；只守住“领域内部不再扩散动态 map”的边界。
- 不为行数硬拆 `store` / `jobs` / `httpapi`；`store/repo` 与 `store/path` 按独立模块边界拆分并保留门面，不引入通用 Repository、DI、`utils` 或微服务。
- 不为统一而把所有遍历塞进 `fswalk`、把所有 rename 塞进 `filetx`；以语义是否需要同一套不变量为准。
- 不新增更重的 `Codec` 接口或任务调度框架；现有注册表与 `jobruntime` 原语够用。
- 不为了性能或简化删掉路径、事务、ACL 与并发校验；先测量，再优化实现。
- 不为结构指标继续拆包或新增抽象层：结构规范化已在阶段 1–6 收口，后续只处理明确缺陷与交付问题。

## 6. 交付收尾清单

正式收官前完成以下事项，并在完成后更新本文状态：

- [x] 第 4.3 节两处遍历已迁 `fswalk`，`primitive_calls_allowlist.json` 中的 walk 例外从 4 条降为 2 条（CUE 与诊断 CLI）
- [x] `internal/store/doc.go` 包契约已补齐，门禁、全量测试、`store/...` 竞态测试已在本地通过
- [x] `internal/store/repo` 已拆出（保留 store 类型别名/门面与 Hooks 注入），全量测试、`store/...` 竞态测试、门禁已在本地通过
- [x] `internal/store/path` 已拆出（`RootPolicy`、`safe_*` 与白名单；保留 store 类型别名/门面，白名单版本联动配置快照），全量测试、`store/...` 竞态测试、门禁已在本地通过
- [x] 已回退 `internal/jobs` 的 `TaskContext`/`Scheduler` 单实现接口与 `scheduleTask` 包装：任务直接使用 `*Job`，提交走 `Manager.SubmitTask`，保留 `Task`/`TaskFunc`；任务族仍留 `jobs` 包，待出现独立依赖/测试节奏/变更频率证据再评估 `jobs/tasks/xxx`
- [x] fnOS 测试虚拟机回归：官方 E2E 39/39、API 回归（访客搜索脱敏/写接口 403/配置白名单/共享根 ACL）、浏览器 10 页与专辑详情/搜索验收、Samba + CIFS 只读挂载测试通过
- [x] 10 万首曲库基准（全速档）：扫描 97.51s（约 1025.5 首/秒），峰值 RSS 约 1260.3 MB
- [x] 默认 `balanced` 扫描节流档在 fnOS 测试环境实测（6085 首，76.0s，80.1 首/秒）
- [x] 基于最终提交重新打包 FPK 并验证升级/回滚（2.3.21 → 2.3.22 升级，卸载测试版后安装最终 2.3.21 回滚，数据保留）
- [ ] 将本地提交推送到 `origin/main`，确认远端 CI 通过
- [ ] 在最终提交上重跑 `tools/run_go_coverage.py --strict` 并确认覆盖率门禁通过
- [x] 第 4.5 节两个上下文绑定项已处理（`cookieCheck` 绑定请求上下文、`ActReplaceLyric` 绑定任务上下文），并补对应回归测试
- [ ] 完成最终交付验证并推送后，把本文“交付收尾清单”更新为已完成，并在版本说明中标记本轮重构收官

## 7. 维护规则

- 新原语或边界决策写 ADR；实施状态、剩余项、验证基线更新本文。
- 历史版本记录与安全审计保留在 `docs/archive/`，只作追溯，不反向变成长期 TODO；审核报告不再单独跟踪。
- 新增任务或评审先对照第 2 节“唯一实现点”和第 5 节“明确不做”，避免重新长出平行实现或多余抽象。



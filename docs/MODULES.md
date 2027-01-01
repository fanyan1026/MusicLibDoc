# 模块规范

> 文档分工：本文是模块规范、门禁口径与当前模块清单的单一来源；运行时分层与数据流见 [ARCHITECTURE.md](ARCHITECTURE.md)；重构状态、验证基线与已知例外见 [REFACTORING.md](REFACTORING.md)；ADR 只记录决策，不再重复维护实施状态。

这份文档定义“什么样的模块算合格”，以及仓库里的自动门禁分别代表什么。
它优先于单个文件的行数、覆盖率数字，也优先于“先拆出来再说”的临时做法。

> 规范化契约与维护声明（阶段 1–6 已完成）：`Track` 字段所有权、单一持久化聚合 `TrackRecord`、核心 `model.Track`（嵌入 `model/state` 状态组）、读模型与 HTTP 按用例下沉以 [TRACK_OWNERSHIP.md](TRACK_OWNERSHIP.md)、[TRACK_CODEC_CONTRACT.md](TRACK_CODEC_CONTRACT.md) 及 `REFACTORING.md` §4 为准。本文与门禁脚本作为维护期护栏；硬安全门禁与对外兼容契约继续守住，不再以结构指标为由继续拆包或新增抽象层。

## 1. 门禁是谁定的

仓库里的数字约束都是**项目自定预算**，不是 Go 语言、fnOS 或 CI 平台的要求：

- 结构护栏：单文件 1200 行、单函数 200 行、单包 200 个非测试文件（只需防碎片化，不要求为预算硬拆职责单一的代码）；
- 新包覆盖率下限 40%，已有包按基线 ratchet（默认容差 0.5 个百分点）；
- 前端单文件 1000 行。

这些数字来自当前代码分布，作用是**拦住增量退化**，不是衡量模块好坏的标准。
一个 700 行但只做一件事的文件，通常比三个 250 行、互相转发的文件更好维护。

真正不可妥协的是下面两类：

| 类别 | 内容 | 超限怎么办 |
|---|---|---|
| 安全硬门禁 | 路径边界、no-replace 改名、`os.Rename`/`fsnotify`/`EvalSymlinks` 原语边界、CSV 公式注入、凭据不落日志、访客数据裁剪、鉴权与 ACL | 必须修，不开放逐文件例外 |
| 正确性硬门禁 | `go build`、`go test`、`go vet`、`-race`（状态/并发包）、`check_module_deps.py`、状态机与三条不变量测试 | 必须修 |
| 发布质量硬门禁 | 版本/文档/发布说明一致性、`check_hardcode.py`、前端 dead exports、i18n 词典/静态 key/服务端码双向一致（AST 门禁） | 必须修；这些是发布质量，不是模块形状 |
| 结构软门禁（ratchet） | 行数/文件数、typed-boundary 的 `domain` 项、遍历重复、`atomicfs.RenameRetry` 场景 | CI 严格模式拦住新增退化和登记项增长；已有例外需写清 `owner/reason/review_after`，有理由的长期边界允许保留，不按行数硬拆 |
| 覆盖率 | 按包 ratchet、零测试包、基线包消失 | CI 阻断；跨环境基线按最小值维护 |
| 评审提示 | `check_i18n.py` 白名单条目（有意保留中文的 UI 词条、模板占位符示例）、覆盖率 target、白名单过期条目 | 当次评审处理，不阻塞 |

硬门禁是安全底线，不能靠基线或注释绕过。结构软门禁默认按严格模式运行，拦的是新增退化和无理由扩张；已有例外必须进入清单并带 `owner/reason/review_after`，没有理由的例外不允许登记。
行数/文件数是症状而不是拆分依据：超限先判断职责，职责单一就带理由调预算或登记复核期限，不为了数字硬拆。
发版前用 `python tools/run_go_coverage.py --strict` 和 `python tools/check_structure.py --strict` 复核。

## 2. 一个合格模块的六条标准

1. **一句话职责**：能用一句不含“以及”的话说清它负责什么；说不清就是职责混杂。
2. **最小公开面**：只导出其它模块真正调用的符号；内部 helper 不导出，不建 `utils` / `common` / `helpers` 垃圾场。
3. **单向依赖**：只依赖同层或更底层；出现环、或底层反向 import 编排层，先改设计，不在业务函数里加分支绕过。
4. **状态集中**：复杂流程用显式状态机；不用多个布尔值拼状态，不让调用方猜当前处于哪一步。
5. **失败有语义**：错误带稳定 code / 分类，文件写入可回滚或清理半成品；跨盘、离线、只读要和普通失败区分。
6. **不变量有测试**：模块的关键约束写成测试，而不是只写在注释里；修 Bug 先有失败用例。

每个包必须有标准包注释 `// Package <name> ...`，写清职责、公开入口、允许依赖、明确不做什么；`tools/check_docs.py` 会检查包注释与架构分层表是否覆盖所有 `internal` 包。
`app.DiagService` 负责运行日志尾读与整库问题 CSV 流式导出（含公式注入转义）；`httpapi` 只做权限检查和下载响应头，不复制业务或转义逻辑。

## 3. 目录与接口约定

```text
internal/<module>/
  doc.go            职责、公开入口、依赖边界
  <domain>.go       领域实现
  <domain>_test.go  行为与不变量测试
```

- 包名用业务名，不用 `base`、`misc`、`shared`。
- 不新增 `compat_*.go`；确有兼容需要时，文件头必须写清删除条件。
- 跨模块优先通过导出函数/接口/值对象注入依赖；进程级单例（任务槽位、自动刮削单飞、扫描诊断、监听队列等）必须加锁、可重置，测试可隔离。
- HTTP handler 只做参数解析、鉴权、错误码映射、响应写出；业务规则放 `app` / `jobs` / 领域包。
- 任务编排只做状态迁移、并发、重试和进度；单曲分析、文件遍历、持久化各自在下层。

大包按文件族与模块边界管理：用 `<domain>*.go` 与对应 `<domain>*_test.go` 划分职责，并在 `doc.go` 写清允许依赖、公共不变量和跨族调用边界。只有同时满足“变更独立、公共接口自然、测试可独立失败”三条件时才拆子包；不以行数作为拆分依据，也不为拆分预造接口。`store` 已将曲库仓储拆为 `internal/store/repo`（`store` 保留类型别名与 `OpenRepo` 等门面，曲库路径/日志/原子写/损坏留档经 `Hooks` 注入），将路径策略拆为 `internal/store/path`（`store` 保留类型别名、常量与公开门面；白名单快照与版本由子包持有，配置同步后由 `store` 递增快照版本），契约见 `internal/store/doc.go`；`config*` 与 `authorized.go` 暂不拆；`jobs` 暂不搬任务族，也不预造任务上下文/调度器接口：任务直接使用 `*Job` 与 `*Manager`，`Task` 保留 `Run(*Job)`，等出现独立依赖、独立测试节奏和独立变更频率后再评估拆包；`httpapi` 保持单包。

## 4. 当前模块清单

| 模块 | 一句话职责 | 代表公开入口 | 关键边界 |
|---|---|---|---|
| `core` | 与 IO/网络无关的歌词、匹配、通用取值算法 | `CfgStr`、`CfgInt`、候选打分 | 仅标准库；不读配置、不碰库 |
| `naming` | 专辑名、数字、艺人名的字符串归一 | `CleanAlbumName`、`NumeralToDigits`、`NormArtistKey` | 依赖 `core`、`artistkey` |
| `artistkey` | 艺人分组归一化（繁转简、乐队后缀、英文冠词与分组键），供扫描与平台适配共享 | `Key`、`GroupKey` | 依赖 `core`；不读配置、不碰库 |
| `atomicfs` | 文件系统原子原语与目录去重 | `RenameNoReplace`、`DirVisitSet` | 仅标准库/平台包 |
| `fswalk` | 音乐库目录遍历原语（目录软链、去重、跳过回调） | `Walk`、`Options`、`Entry` | 依赖 `atomicfs`；不读业务规则与文件内容 |
| `pathguard` | 路径真实路径解析原语（唯一允许直接调用 `filepath.EvalSymlinks` 的叶子层入口） | `ResolveSymlinks`、`CaseInsensitive` | 仅标准库/平台包；不读配置、不碰业务状态 |
| `filetx` | 同目录文件事务原语：staged 写入、流式写入、接管已有 staging、留底还原、非覆盖/覆盖/交换发布策略 | `WriteFile`、`WriteStream`、`Staged`、`Adopt`、`Backup`、`PublishNoReplace`、`PublishOverwrite` | 依赖 `atomicfs`/`core`；不做跨目录事务与长期备份 |
| `jobruntime` | 后台任务运行时原语：命名独占槽位、fencing lease、TTL/排队租约、心跳集合、状态迁移表与看门狗策略 | `Slot`、`Lease`、`NewSlot`、`NewTimedSlot`、`HeartbeatSet`、`State`、`CanTransition` | 仅标准库；不含队列、Job 状态载体、锁与任务闭包 |
| `auditmeta` | 操作审计动作码与中文展示文案 | 动作码表、`ActionLabel` | 仅标准库 |
| `envkeys` | 运行环境变量名常量 | `TRIM_PKGVAR` 等常量 | 仅常量，无业务逻辑 |
| `sysids` | 试听诊断用的 Unix 文件/进程属主信息 | 属主查询 | 仅平台包；不参与业务判断 |
| `tagio` | 音频格式能力表与标签字段约定 | 格式能力表 | 纯数据/规则 |
| `trimapi` | 飞牛开放 API 最小后端客户端 | `CheckUserACL` | 仅 `TRIM_API_TOKEN` 与 Unix Socket；不下发凭据 |
| `model` | 跨模块领域类型与值对象；核心字段与匿名嵌入的状态组，不持有持久化编解码实现，旧记录转换统一走 `model/codec`（见 [TRACK_CODEC_CONTRACT.md](TRACK_CODEC_CONTRACT.md)） | `Track`、`Issue`、`Album`、`Library`、`Manual`、`NewTrackVerify` | 依赖 `core` 与叶子包 `model/presence`、`model/state`；不依赖 `model/codec`；旧 `codec.go` 入口已删除 |
| `model/presence` | 历史记录出现位常量叶子包，供 `model` 状态 setter 与 `model/codec` 编解码共享，不落库/不输出 JSON | 出现位常量 | 标准库；不依赖任何业务包 |
| `model/state` | 曲目上下文/派生状态值类型与匿名嵌入分组（Display/Scan/Review/ManualFlags/Auto/Cover/LosslessState 等） | 各状态结构体 | 依赖 `core`、`model/presence`；不持有 Track 身份/路径，不反向依赖 `model` |
| `model/codec` | 曲目持久化聚合与旧记录编解码边界：`TrackRecord`、出现位、`Extra`、JSON/SQLite 形状、三方合并 | `TrackRecord`、`TrackFromObj`、`TrackObj`、`Obj`、`MarshalTrack`、`UnmarshalTrack`、`MergeTrack` | 实际依赖 `core`/`model`/`model/presence`；不依赖 `scan`/`lyrics`/`jobs`/`httpapi` 等流程编排包；`model` 不反向依赖本包 |
| `storage` | 目录可用性、离线/只读分类、跨盘 no-replace 搬移 | `Probe`、`CheckDirAccess`、`MoveNoReplace`、`LibraryFS` | 只接收路径；不读配置、不碰曲库 |
| `avio` | ffmpeg/ffprobe 路径发现、命令构造与带超时执行 | 外部工具适配 | 不读业务配置 |
| `seed` | 内置歌手/别名清单 | `SeedArtists`、`SeedAliasCandidates` | 依赖 `naming` |
| `store` | 配置、会话、审计、缓存、锁与路径/仓储门面；包契约见 `internal/store/doc.go` | `LoadConfig`、`RootPolicyForRoots`、`OpenRepo`、`DbRead`、`DbChange`、`TxWrite`、`AppendAudit` | 不依赖 `scan`/`jobs`/`httpapi`；曲库持久化与路径策略分别拆为 `internal/store/repo`、`internal/store/path` 子包，门面兼容原入口 |
| `store/path` | 音乐根分类、真实路径边界、RootPolicy 与软链白名单 | `ClassifyRoot`、`RootPolicy`、`NewRootPolicyWithSymlinks`、`SafeInside`、`ResolveWalkRoot`、`Relate` | 不反向 import `store`；实际依赖 `atomicfs`、`pathguard`；配置快照便捷入口留在 `store` |
| `store/repo` | 曲库持久化：JSON/SQLite 仓储、迁移、分页检索、扫描断点与坏行修复 | `OpenRepo`、`DbRead`、`DbChange`、`TrackPage`、`RepairSQLite` | 不反向 import `store`；宿主路径/日志/原子写经 `Hooks` 注入 |
| `dirprobe` | 目录可读/可写探测引擎：遍历、探测与失败归类；无全局状态 | `ProbeRootFull`、`Options`、`Result` | 依赖 `atomicfs`、`fswalk`、`storage`、`pathguard`；回调/取消/进度经 Options 注入 |
| `library` | 曲目仓储与试听路径自愈 | `Tracks`、`TrackRepository`、`MergeTrackSave`、`DefaultRelocator` | 不依赖 `scan`/`jobs`/`httpapi` |
| `intake` | 入库账本，追踪扫描、整理与撤销来源 | 入库事件记录 | 不依赖扫描/任务层 |
| `media` | 标签读写（`audioCodecs` 统一格式入口与写前/回退钩子）、内嵌封面、M4A box | `ReadAudio`、`WriteAudioTagsWithCover`、封面缓存 | 依赖 `core`/`store`/`tagio`；新增格式先登记 `audioCodecs` |
| `lyrics` | LRC 读取、摘要、保存目标、偏移、双语合并 | `Read`、`Summarize`、`TargetPath`、`CheckOffset` | 依赖 `core`；不写库、不写 HTTP |
| `playback` | 探测、选源、FLAC 去封面、M4A faststart、试听缓存 | `Prober`、`Prepare`、`Cache` | 不依赖 `store`/`scan`/`jobs`/`httpapi` |
| `provider` | 各平台检索、歌词、封面、Cookie 能力；`Runtime` 由 `store` 类型化配置快照构造并承载任务上下文、检索预算与每轮诊断 | `Source`、`Registry`、`Runtime`、`SearchAll`、`CheckExternalURL` | 不依赖 `scan`；不收动态配置 map，检索/封面入口使用 `model.Track` / `model.Album`；平台键来自 `providerkeys` |
| `providerkeys` | 在线平台配置键静态目录（顺序、Cookie 键、缺键即关标记） | `Names`、`CookieKeys`、`OptInKeys` | 仅标准库；不依赖 `store`/`provider` |
| `match` | 候选打分、槽位、在线别名；对外使用 `model.Track` / `AlbumMeta` / `Slot` 类型化接口 | `ChooseForTrack`、`PickLyric` | 依赖 `core`/`store`/`provider`/`artistmeta`/`albumdetail`/`albumslot`/`library`；不依赖 `scan` |
| `scan` | 目录遍历、歌词配对、并发池、单曲分析、结果收口；`Config` 由 `store` 类型化配置快照投影，不接收原始配置 map；主链内部与导出接口统一使用 `model.Track` / `model.Issue`，raw map 仅作 JSON/前端视图与签名兼容边界 | `Config`、`Walker`、`Pairer`、`scanPool`、`scanWriter` | 不依赖 `organize`；不构建前端曲库视图 |
| `albumslot` | 专辑槽位映射算法（本地曲目对齐平台曲目表、按时长精修） | `TrackSlot`、`TrackSlotMap` | 依赖 `core`、`model`、`naming`；不访问网络/存储 |
| `albumview` | 专辑展示纯规则：曲目按碟号/曲号/文件名排序、单曲专辑判定 | `SortTracks`、`IsSingleAlbum` | 依赖 `model`、`naming`；不访问存储 |
| `albumdetail` | 跨平台专辑详情解析与有界 LRU + singleflight 缓存 | `AlbumDetailFor`、`DetailCached` | 依赖 `core`、`provider`；不依赖 `match`/`albummeta` |
| `artistmeta` | 歌手解析、别名归一、专辑艺人投票、专辑分组与回退专辑名归并 | `ArtistMainOf`、`ArtistFeatOf`、`AlbumArtistOf`、`NormalizeFallbackAlbumNames` | 依赖 `core`/`artistkey`/`model`/`seed`/`store`；不访问媒体文件 |
| `coverlib` | 封面目录查找缓存、内容寻址哈希与容量配置、封面 URL、内嵌封面路径选择与封面 GC | `FindCover`、`CoverCached`、`CoverStore`、`CoverClear` | 依赖 `albumview`/`core`/`media`/`model`/`store`；不直接读配置 map |
| `scanstats` | 扫描运行累计计数与最近一次摘要（原子计数快照） | `RuntimeStats`、`Record`、`Stats` | 仅标准库；不读配置 |
| `trackissue` | 曲目问题列表读写、问题码标签、状态重算与重命名开关缓存 | `List`、`Set`、`RecomputeStatus`、`Drop` | 依赖 `model`/`store`；不依赖扫描/HTTP |
| `tracksig` | 扫描签名、存储签名匹配与旧秒级签名迁移纯函数 | `SigMatchesStored`、`SameSig`、`LegacySecondsSig` | 依赖 `core`；不访问文件 |
| `trackstate` | 人工标记/联网核对/歌词比对结论写回曲目与占位歌词处理 | `ApplyManual`、`ApplyVerdict`、`ApplyCompare` | 依赖 `core`/`model`/`naming`/`store`/`trackissue`/`tracksig`；不依赖 HTTP |
| `intent` | 跨介质多步写入的意图记账与启动只读核对 | `Open`、`Journal`、`Reconcile` | 依赖 `core`/`filetx`/`store`；只记账，不自动补写账本/索引 |
| `albummeta` | 平台专辑搜索/详情、匹配结果组装、标签刮削；对外使用 `model.Track` / `model.Album` / `TrackSlot` 类型化接口 | `ResolveAlbums`、`TrackSlotMap`、`ScrapeAudioTagsRange` | 依赖下层，不反向 |
| `fix` | 歌词/标签/改名的本地修复动作 | `ActFixTags`、`ActRenameAudio` | 依赖下层，不反向 |
| `lossless` | PCM 判据、频谱分析与真假无损判定 | `Analyze`、`SpectrumAt` | 不读文件、不调 ffmpeg 的部分可单测 |
| `cue` | CUE 分轨表解析、标签与 ffmpeg 切轨 | 分轨规划与执行 | 不改源文件，产物进待整理目录 |
| `organize` | 待整理曲目的规划、校验与落位执行 | 预览与落位任务入口 | 依赖下层，不反向 |
| `notify` | 邮件/企业微信通知与开关 | `SendEmail`、`SendWecom` | 依赖 `core`/`store` |
| `jobs` | 任务状态机、扫描槽位 lease、队列与任务族（`jobs.Job` 持有持久化状态字段与私有控制字段） | `Manager`、`Job`、`Task`、`JobState`、`ScanJob` | 不依赖 `httpapi`；任务族暂不拆子包 |
| `readmodel` | 曲库/专辑/曲目视图 DTO、JSON 视图转换、访客路径与备注脱敏、配置/任务快照投影（纯函数，不访问存储） | `TrackView`、`LibraryView`、`LibraryRawView`、`ProjectViewerConfig` | 依赖 `core`/`model`/`model/codec`/`intake`/`provider`；不得依赖 `app`/`httpapi`/`jobs`/`store`/`scan` |
| `app` | 应用组合根 + 8 个按用例拆分服务（Catalog/Tracks/Lyrics/Organize/Intake/Media/Config/Diag）：读模型构建/缓存（纯投影与脱敏在 `readmodel`）、标签/歌词/整理/入库/媒体/配置/诊断用例 | `Service`、`New`、`NewWithTracks`、`InstallLibraryViewBuilders` | 低层 + `library` + `readmodel`；不依赖 `jobs`；不造 26 依赖的 god Service；入口与依赖清单见 [APP_API.md](APP_API.md) |
| `httpkit` | HTTP 协议工具：JSON 响应编码、统一错误响应体（含标签编辑失败详情映射）、ETag 与可缓存 JSON 响应（小容量 LRU + 条件 304）、返回值式 handler 适配 | `WriteJSON`、`WriteJSONCacheable`、`WriteErrC`、`WriteErrE`、`Handle`、`HandlerError` | 依赖 `app` 错误详情 DTO、`core`、`model`；不读写业务状态、不做鉴权/路由/请求体解析 |
| `httpapi` | 路由、鉴权、网关、静态资源、试听响应；按用例调用 app 服务 | `Server`、`Routes`、`HandlerWithManager` | 只做传输层与协议适配，不直接写库/写文件/序列化 `TrackRecord`；剩余直接依赖分类见 [APP_API.md](APP_API.md) |

类型边界规则：核心实体、任务状态、扫描结果与稳定 HTTP 协议使用 struct/DTO；历史 JSON、配置快照、持久化 codec 与 `Extra/raw` 边界保留显式 `map[string]any`；未知字段不得在类型转换中丢失。持久化/旧记录转换的唯一目标边界是 `internal/model/codec`（契约见 [TRACK_CODEC_CONTRACT.md](TRACK_CODEC_CONTRACT.md)）；`internal/model/codec.go` 已删除，不得恢复旧入口或复制第二套转换，业务代码优先使用实体字段、状态 helper、`Clone` 与带类型的方法。`model.Track` 的已知历史字段（含 `manual`/`compare`/`lossless` 的已知键）均已显式建模，`Extra` 只透传未知历史/插件字段。兼容/排障入口 `/api/track`、`/api/diag/audio`、`/api/cover/gc/status` 保留为薄层，分别复用 `app.Track`、`sysids` 与 `jobs.ScanSlotHeld`。

依赖方向以 `docs/ARCHITECTURE.md` 为准；`tools/check_module_deps.py` 用 `LAYERS` 声明每个包的层级，只允许依赖同层或更低层，新包未声明层会失败。
`tools/check_typed_boundaries.py` 扫描 `internal` 业务包的导出函数/方法/字段与类型别名，禁止公开面新增未登记的动态 map（同时识别 `map[string]any`、`map[string]interface{}` 与 `core.Obj`）。历史边界登记在 `tools/typed_boundaries_allowlist.json`，按语义分两类：
- `kind=domain`：领域适配器、别名、`Obj`/`FromObj`/`ToObj` 转换，以及直接收发领域对象 raw map 的函数/字段；是真实类型化债务，只减不增，迁完后同步删除条目。
- `kind=json|config|error`：JSON/配置/错误协议等明确保留的边界，允许长期存在，但必须有 `owner/reason/review_after`，且理由必须写清具体协议边界，不得用“待类型化/待迁移/评估是否类型化”等债务措辞登记（`check_typed_boundaries.py` 会拒绝）。
门禁输出按 domain 与 boundary 分类统计，目标不是把所有边界项归零，而是 `domain` 项只减不增直至归零（当前 `domain` 0 项、`boundary` 78 项：json 62 / config 7 / error 9；历史 domain 项已完成清零，分布见 [REFACTORING.md](REFACTORING.md)）、`boundary` 项有名字有理由；具体基线数字以 `python tools/check_typed_boundaries.py --strict` 的输出和 [REFACTORING.md](REFACTORING.md) 为准。重构把既有符号搬到同包其它文件按「包 + 符号」自动认可；新增导出面优先用 struct/DTO；确属 JSON、配置、迁移或序列化边界时，用 `// typed-boundary: <理由>` 显式标注并在清单登记元数据。

`tools/check_primitive_calls.py` 的硬规则（`os.Rename`、`fsnotify`、`EvalSymlinks`）不开放例外；目录遍历只允许 `internal/fswalk/` 与 `tools/primitive_calls_allowlist.json` 中逐文件登记的例外（`organize/collect`、`library/relocate` 已迁 `fswalk`；保留 CUE 限深/ACL 遍历与独立 CLI 两处例外）；`atomicfs.RenameRetry` 只允许 `internal/filetx/` 与逐文件例外，缓存、端口文件、恢复协议里的既有改名保留。只有覆盖已有用户文件且需要 staging、备份、回滚时才强制走 `filetx`。例外清单每条必须写 `owner/reason/review_after`，无理由不放行；门禁脚本自身有 fixture 测试。

## 5. 三条全局不变量

扫描/任务层改动必须先检查：

1. **同一个文件不能被两个 worker 同时处理**：文件归属在进入池前确定，池内不重复投递；取消/重试不能放出第二个 owner。
2. **扫描期间文件变化必须标记为待重扫**：签名比较要覆盖大小、mtime、歌词内容/路径；复用旧记录不能吃掉“已变化”的信号。
3. **NAS/网络盘离线不能导致任务队列永久阻塞**：目录探测要能分类离线/只读/权限；槽位 lease 必须可释放或过期，不能靠进程重启恢复。

这三条不变量优先于吞吐和新功能。对应测试分别在 `internal/scan`、`internal/jobs`、`internal/storage`。

## 6. 改动分类

| 情况 | 处理方式 | 例子 |
|---|---|---|
| 局部实现错误，影响范围小 | 最小补丁 + 回归测试 | 边界判断、错误码映射、空值处理 |
| 同类问题反复出现，抽象开始漏水 | 重构模块，先定接口再迁移调用点 | 目录探测散落在 store/jobs/fix；试听逻辑散落在 httpapi |
| 核心状态模型或模块边界错误 | 重写单个模块，保留外部行为测试 | 任务状态用布尔值拼、扫描槽位无 fencing |

同一模块第三次修复同类问题时，不直接提交补丁：先写根因、状态模型和设计调整方案，再决定补丁/重构/重写。

## 7. 预算调整规则

预算不是不能改，但不能静默改：

1. 先确认超限文件/函数是否真的只有一个职责；职责混杂就按领域拆，不按行数平均拆。
2. 职责单一但确实超限：在 PR 说明里写清“为什么不能再拆”，再调整 `tools/structure_whitelist.json` 或 `LIMITS`。
3. 不允许用 `part1.go` / `part2.go`、纯转发层、空包来骗过文件数或行数。
4. 覆盖率基线只在测试确实覆盖了新行为时上调；不要为了数字写无断言测试。
5. 新包没有测试是硬失败；“新包 40%”只是防止零测试进主干的底线，不是目标覆盖率。

## 8. 包准入规则

新建包必须至少满足一条，否则代码留在消费方包内：

1. **两个以上包消费**：不是“以后可能复用”，而是当前已有第二个调用方；
2. **真实边界**：操作系统/文件系统、网络、持久化、外部进程等需要隔离的边界；
3. **状态/不变量隔离**：包内要独立测试并发、状态机或资源生命周期，放在调用方会污染测试。

不满足时，优先在当前包内按领域分文件，不建 `utils`、`common`、`shared`、`base` 这类包。
一个包只有一个消费者、又只是几个纯函数时，视为“微包”，应并回消费方。

## 9. 变更验收

- 依赖方向不变，`python tools/check_module_deps.py` 通过；
- 现有测试保持通过，行为变更补回归测试；
- 门禁改动同步跑 `python -m unittest discover -s tools -p 'test_*.py'`；
- `compat_*.go` 不新增，`part1.go` / `part2.go` 式拆分不做；
- 发版前跑 `python tools/run_go_coverage.py --strict` 与 `python tools/check_structure.py --strict`。

禁止清单：

- `part1.go` / `part2.go` 式拆分；
- 纯转发层、空包、只有一个消费者的微包；
- 为了降低文件数把不同职责并成巨型文件；
- 新代码继续调用兼容层；
- 用导出符号做包内调用（应改小写）。

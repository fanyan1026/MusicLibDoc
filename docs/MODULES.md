# 模块规范

这份文档定义“什么样的模块算合格”，以及仓库里的自动门禁分别代表什么。
它优先于单个文件的行数、覆盖率数字，也优先于“先拆出来再说”的临时做法。

## 1. 门禁是谁定的

仓库里的数字约束都是**项目自定预算**，不是 Go 语言、fnOS 或 CI 平台的要求：

- 单文件 600 行、单函数 60 行、单包 40 个非测试文件；
- 新包覆盖率下限 40%，已有包按基线 ratchet（默认容差 0.5 个百分点）；
- 前端单文件 800 行。

这些数字来自当前代码分布，作用是**拦住增量退化**，不是衡量模块好坏的标准。
一个 700 行但只做一件事的文件，通常比三个 250 行、互相转发的文件更好维护。

真正不可妥协的是下面两类：

| 类别 | 内容 | 超限怎么办 |
|---|---|---|
| 正确性硬门禁 | `go build`、`go test`、`go vet`、`-race`（状态/并发包）、`check_module_deps.py`、`check_typed_boundaries.py`、状态机与三条不变量测试 | 必须修，不能用白名单绕过 |
| 安全硬门禁 | 路径边界、no-replace 改名、CSV 公式注入、凭据不落日志、访客数据裁剪 | 必须修 |
| 发布质量硬门禁 | 版本/文档/发布说明一致性、`check_hardcode.py`、前端 dead exports、i18n 词典重复 key | 必须修；这些是发布质量，不是模块形状 |
| 工程预算 | 行数、文件数、前端文件大小 | CI 只提示；先判断职责，职责单一就带理由调预算，不硬拆 |
| 覆盖率 | 按包 ratchet、零测试包、基线包消失 | CI 阻断；跨环境基线按最小值维护 |
| 评审提示 | `check_i18n.py` 的英文残留中文/组件中文缺兜底告警、覆盖率 target、白名单过期条目 | 当次评审处理，不阻塞 |

行数/文件数预算默认只提示，不再因为数字阻塞合并；覆盖率 ratchet 已恢复为 CI 阻断（零测试包和基线包消失也失败）。
真正阻塞的仍是正确性、安全、依赖方向和覆盖率。预算超限时，第一步是看职责，不是看怎么拆文件。
发版前用 `python tools/run_go_coverage.py --strict` 和 `python tools/check_structure.py --strict` 复核。

## 2. 一个合格模块的六条标准

1. **一句话职责**：能用一句不含“以及”的话说清它负责什么；说不清就是职责混杂。
2. **最小公开面**：只导出其它模块真正调用的符号；内部 helper 不导出，不建 `utils` / `common` / `helpers` 垃圾场。
3. **单向依赖**：只依赖同层或更底层；出现环、或底层反向 import 编排层，先改设计，不在业务函数里加分支绕过。
4. **状态集中**：复杂流程用显式状态机；不用多个布尔值拼状态，不让调用方猜当前处于哪一步。
5. **失败有语义**：错误带稳定 code / 分类，文件写入可回滚或清理半成品；跨盘、离线、只读要和普通失败区分。
6. **不变量有测试**：模块的关键约束写成测试，而不是只写在注释里；修 Bug 先有失败用例。

每个包必须有标准包注释 `// Package <name> ...`，写清职责、公开入口、允许依赖、明确不做什么；`tools/check_docs.py` 会检查包注释与架构分层表是否覆盖所有 `internal` 包。
`httpapi` 里的日志尾读/CSV 转义 helper 是边界内的纯函数：只接收路径和 writer，不读配置、不写业务状态。

## 3. 目录与接口约定

```text
internal/<module>/
  doc.go            职责、公开入口、依赖边界
  <domain>.go       领域实现
  <domain>_test.go  行为与不变量测试
```

- 包名用业务名，不用 `base`、`misc`、`shared`。
- `compat_*.go` 已清零；后续不再新增。迁移期确有需要时，文件头必须写清删除条件。
- 跨模块优先通过导出函数/接口/值对象注入依赖；进程级单例（任务槽位、自动刮削单飞、扫描诊断、监听队列等）必须加锁、可重置，测试可隔离。
- HTTP handler 只做参数解析、鉴权、错误码映射、响应写出；业务规则放 `app` / `jobs` / 领域包。
- 任务编排只做状态迁移、并发、重试和进度；单曲分析、文件遍历、持久化各自在下层。

## 4. 当前模块清单

| 模块 | 一句话职责 | 代表公开入口 | 关键边界 |
|---|---|---|---|
| `core` | 与 IO/网络无关的歌词、匹配、通用取值算法 | `CfgStr`、`CfgInt`、候选打分 | 仅标准库；不读配置、不碰库 |
| `naming` | 专辑名、数字、艺人名的字符串归一 | `CleanAlbumName`、`NumeralToDigits`、`NormArtistKey` | 仅标准库 |
| `atomicfs` | 文件系统原子原语 | `RenameNoReplace` | 仅标准库/平台包 |
| `auditmeta` | 操作审计动作码与中文展示文案 | 动作码表、`ActionLabel` | 仅标准库 |
| `envkeys` | 运行环境变量名常量 | `TRIM_PKGVAR` 等常量 | 仅常量，无业务逻辑 |
| `sysids` | 试听诊断用的 Unix 文件/进程属主信息 | 属主查询 | 仅平台包；不参与业务判断 |
| `tagio` | 音频格式能力表与标签字段约定 | 格式能力表 | 纯数据/规则 |
| `trimapi` | 飞牛开放 API 最小后端客户端 | `CheckUserACL` | 仅 `TRIM_API_TOKEN` 与 Unix Socket；不下发凭据 |
| `model` | 跨模块类型化实体与边界转换 | `Track`、`Issue`、`Album`、`Library` | 仅依赖 `core`；边界用 FromObj/Obj/ObjExact |
| `storage` | 目录可用性、离线/只读分类、跨盘 no-replace 搬移 | `Probe`、`CheckDirAccess`、`MoveNoReplace`、`LibraryFS` | 只接收路径；不读配置、不碰曲库 |
| `avio` | ffmpeg/ffprobe 路径发现、命令构造与带超时执行 | 外部工具适配 | 不读业务配置 |
| `seed` | 内置歌手/别名清单 | `SeedArtists`、`SeedAliasCandidates` | 依赖 `naming` |
| `store` | 配置、曲库文件、会话、审计、备份、缓存与锁 | `LoadConfig`、`TxWrite`、`AppendAudit` | 不依赖 `scan`/`jobs`/`httpapi` |
| `library` | 曲目仓储与试听路径自愈 | `Tracks`、`TrackRepository`、`MergeTrackSave`、`DefaultRelocator` | 不依赖 `scan`/`jobs`/`httpapi` |
| `intake` | 入库账本，追踪扫描、整理与撤销来源 | 入库事件记录 | 不依赖扫描/任务层 |
| `media` | 标签读写、内嵌封面、M4A box | `ReadTags`、`WriteTags`、封面缓存 | 依赖 `core`/`store`/`tagio` |
| `lyrics` | LRC 读取、摘要、保存目标、偏移、双语合并 | `Read`、`Summarize`、`TargetPath`、`CheckOffset` | 依赖 `core`；不写库、不写 HTTP |
| `playback` | 探测、选源、FLAC 去封面、M4A faststart、试听缓存 | `Prober`、`Prepare`、`Cache` | 不依赖 `store`/`scan`/`jobs`/`httpapi` |
| `provider` | 各平台检索、歌词、封面、Cookie 能力 | `Source`、`Registry`、`CheckExternalURL` | 不依赖 `scan` |
| `match` | 候选打分、槽位、在线别名 | `ChooseForTrack`、`PickLyric` | 依赖 `core`/`store`/`provider`/`scan` |
| `scan` | 遍历、配对、并发池、单曲分析、结果收口 | `Walker`、`Pairer`、`scanPool`、`scanWriter` | 不依赖 `organize` |
| `albummeta` | 平台专辑搜索/详情、匹配结果组装、标签刮削 | `ResolveAlbums`、`BuildAlbumNameMeta` | 依赖下层，不反向 |
| `fix` | 歌词/标签/改名的本地修复动作 | `ActFixTags`、`ActRenameAudio` | 依赖下层，不反向 |
| `lossless` | PCM 判据、频谱分析与真假无损判定 | `Analyze`、`SpectrumAt` | 不读文件、不调 ffmpeg 的部分可单测 |
| `cue` | CUE 分轨表解析、标签与 ffmpeg 切轨 | 分轨规划与执行 | 不改源文件，产物进待整理目录 |
| `organize` | 待整理曲目的规划、校验与落位执行 | 预览与落位任务入口 | 依赖下层，不反向 |
| `notify` | 邮件/企业微信通知与开关 | `SendEmail`、`SendWecom` | 依赖 `core`/`store` |
| `jobs` | 任务状态机、扫描槽位 lease、队列与任务族 | `Manager`、`JobState`、`ScanJob` | 不依赖 `httpapi` |
| `app` | 读模型缓存、视图投影、单曲/批量标记写入 | `Service`、`New` | 不依赖 `jobs` |
| `httpapi` | 路由、鉴权、网关、静态资源、试听响应 | `Server`、`Routes`、`HandlerWithManager` | 只做传输层 |

类型边界规则：核心实体、任务状态、扫描结果与稳定 HTTP 协议使用 struct/DTO；历史 JSON、配置快照、持久化 codec 与 `Extra/raw` 边界保留显式 `map[string]any`；未知字段不得在类型转换中丢失。兼容/排障入口 `/api/track`、`/api/diag/audio`、`/api/cover/gc/status` 保留为薄层，分别复用 `app.Track`、`sysids` 与 `jobs.ScanJobBusy`。

依赖方向以 `docs/ARCHITECTURE.md` 为准；`tools/check_module_deps.py` 用 `LAYERS` 声明每个包的层级，只允许依赖同层或更低层，新包未声明层会失败。
`tools/check_typed_boundaries.py` 扫描 `internal` 业务包的导出函数/方法/字段与类型别名，禁止公开面新增未登记的动态 map（同时识别 `map[string]any`、`map[string]interface{}` 与已删除的 `core.Obj`）。现有 62 项历史边界登记在 `tools/typed_boundaries_allowlist.json`，基线只减不增；新增导出面必须用 struct/DTO，确属配置、迁移或序列化边界时先评审并说明理由再登记。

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

## 8. 当前迁移状态

已完成收口：

- 曲目仓储：`jobs`/`app`/`httpapi` 统一走 `library.Tracks`；
- 文件系统边界：目录探测与跨盘搬移统一走 `storage`；
- 扫描流水线：`Walker` → `Pairer` → `Pool` → `Analyzer` → `Writer`；
- 任务状态：`JobState` 状态机 + 扫描槽位 lease/fencing；
- 试听：`playback.Prober` / `Prepare` / `Cache`；
- 歌词：`lyrics.Document` / 编辑规则；
- 试听自愈：`library.Relocator`；
- 诊断日志尾读/CSV 转义：`httpapi` 包内 helper（`readTail`/`tailText`/`csvCell`/`writeCSVRow`）；
- 公开面第一轮：`jobs` 123→96（含新增 `CommitLyrics`），`scan` 84→76；Walker/Pairer/WriterInput 等阶段类型改为包内小写；
- 歌词写入收口：`jobs.CommitLyrics` 统一“复检 → 人工标记合并 → `library.Tracks.SaveTracks` → 缓存失效”，HTTP 保存/偏移与任务候选保存共用；
- 标签/专辑元信息收口：逐首标签/封面写入、失败记账、字段回填、专辑 meta 构建/迁移移到 `app`；`server_album_tags.go` 524→326 行，`server_album_meta.go` 427→137 行；
- 入库账本命令化：撤销、忽略、确认、改路径移到 `app`；`server_intake.go` 563→253 行；
- 整理批量标签/配置/路径规则收口：`server_organize.go` 565→267 行；手动入库校验/落位/账本移到 `app.ApplyOrganizeOne`，`server_organize_one.go` 247→70 行；
- Runtime 第一小步：`app.Service` 持有可注入的 `TrackRepository`，`NewWithTracks` 供后续 Runtime/测试隔离使用；
- 类型化主链第一段：曲目仓储提供 `model.Track` 视图（后续已统一为 `TrackRepository` 的 typed 方法），`jobs.CommitLyrics` 直接走 typed 落库；JSON 形状不变；
- Runtime 第二小步：`httpapi.Server` 持有可注入的 `TrackRepository`，歌词/媒体路由优先用 `s.repo()`；
- 类型化生产者：`scanAnalyzer`/`scanJob` 的单曲结果改为 `model.Track`，writer 再转回 Obj，`ScanResult` 边界暂不变；
- 扫描结果 typed：`ScanResult.Tracks` 改为 `[]model.Track`，并删除 `ObjTracks()` 兼容入口；旧接口边界统一用 `model.TracksToObj` 转换；
- store typed 曲目边界：`store.TrackModels` 提供 `[]model.Track` 快照，`store.DbTracksChange` + `Change.SetTrack` 提供 typed 写入；自动刮削的候选选择和基线写入已改用该边界；
- SQLite 曲目变更集 typed：`store.Change.Tracks` 改为 `map[string]*model.Track`，`SetTrack` 直接接收 `model.Track` 并保留显式存储键，旧 `core.Obj` 与 `SetTrackModel` 双入口已删除；全量/自动/watch 扫描合并统一走 typed 版 `mergeScanWithCurrentFiles`（`[]model.Track`，去掉了 `Models` 后缀）；旧 map 版 `mergeScanWithCurrentFiles`/`preserveSkippedRecords`/`suspiciousEmptyRootsWithAliases`/`mergeAlbumMeta` 及 watch 侧 map facade（`mergeWatchScanTracks`/`recordIntakeOnScan`/`advancePlacedIntake`/`triggerWatchAutoScrape`）已删除，`store.ReplaceDBWithMergeChange`/`ReplaceDBWithMergeForFullScanChange` 仅测试用的导出包装也已删除；

- `model.Track.ObjExact` / `Album.ObjExact` 表达 typed 字段清空，JSON/SQLite 落盘与深拷贝统一走 exact 视图，避免已清空字段从 raw 里复活；`model.JobSnapshot` 作为任务快照协议类型保留（`queue_pos`/`full` 用指针保留可选省略语义）；此前零引用的 `model.Candidate`、`model.ScanResult` 已删除；

- Runtime 注入收口：`cmd/musiclibdoc/serve.go` 创建独立 `jobs.NewManager()`，经 `httpapi.HandlerWithManager` 注入 HTTP；`handleCandidatesSave`/`handleAutoScrape`/HTTP 任务接口全部走 `s.manager()` 或 `s.repo()`，生产路径不再直接抓 `jobs.Default`；
- 任务族方法化：扫描/修复/下载/自动/无损/CUE/整理/地区/元数据/重试/继续入口全部是 `(*Manager)` 方法；`jobs` 包级 `Start*`/`NewJob`/`ResumeJob`/`RetryFailedJob`/`AutoScrapeSnapshot` 兼容包装已删除；
- 任务运行链方法化：`StartQuickFix`/watch 扫描/`triggerWatchAutoScrape` 全部用接收者或任务 owner 的 Manager；监听运行标记 `watchRunning` 移入 `Manager`，不同 Manager 互不串状态；`RunAutoScrapeCycle`/自动任务启动/超时 markZombie 走同一 Manager；
- watcher/自动入库入口：`StartMusicWatcher`、`StartAutoIngest` 以 `Manager` 方法暴露，`serve.go` 复用同一个 `jobsManager`；`AutoScrapeSnapshot` 保留为 Manager 方法查询进程级单飞状态；
- typed 边界收口（第三批）：曲目仓储直读 typed 快照（后续已移除单独的 `TypedTrackRepository` 接口）；`jobs.CommitLyrics` 接收注入仓储；`scan` 上一份快照与 `trackAnalyzer.prev` 改 typed；SQLite `Load` 与内存回退查询直接用 typed 曲目；`model.Track.Clone` 供 `Library.Clone` 使用，不再走 `ObjExact` 往返；
- 测试结构：31 个原先放在 `cmd/musiclibdoc`、只测 `internal` 包的测试已迁回对应包的 `<pkg>_test`（jobs/core/media/scan/fix/playback/provider）；保留在 `cmd/musiclibdoc` 的 11 个文件只测入口装配、生命周期、鉴权/安全与真实启动流程；
- 文档与门禁：所有 `internal` 包补齐标准 `// Package` 注释（`check_docs.py` 校验）；`check_structure.py` 的 `pkgs` 白名单也应用 10% 容差；`cmd/musiclibdoc/aliases.go` 与测试别名已删除，直接使用 `map[string]any` / `core.Version`；
- 兼容面：`jobs` 包级兼容包装、`model` 旧重复类型与无前端调用的兼容 HTTP 入口（`/api/track`、`/api/cover/gc/status`、`/api/diag/audio`）均已删除；保留仍在使用的 `/api/diag/cover`、`/api/track/spectrum`、`/api/track/fullspectrum`；旧 map 合并函数仅测试/dry-run 使用，不在生产扫描路径。

## 9. 包准入规则

新建包必须至少满足一条，否则代码留在消费方包内：

1. **两个以上包消费**：不是“以后可能复用”，而是当前已有第二个调用方；
2. **真实边界**：操作系统/文件系统、网络、持久化、外部进程等需要隔离的边界；
3. **状态/不变量隔离**：包内要独立测试并发、状态机或资源生命周期，放在调用方会污染测试。

不满足时，优先在当前包内按领域分文件，不建 `utils`、`common`、`shared`、`base` 这类包。
一个包只有一个消费者、又只是几个纯函数时，默认视为“微包”，应并回消费方；上一轮的 `diag` 已按这条规则并回 `httpapi`。

## 10. 当前调整队列

按“先减法、再契约、最后按需拆”的顺序，不再新增包来模块化。

| 顺序 | 动作 | 当前证据 | 完成标准 |
|---|---|---|---|
| 1 | 删除 `jobs/library_compat.go` | 已完成：转发函数清零，占位文件已删除 | 调用点直调 `library.Tracks`；不再有转发函数 |
| 2 | 删除 `httpapi/playback_compat.go`、`playback_cache_compat.go` | 已完成：handler/测试直调 `playback`，占位文件已删除 | `playCache`/`playbackLogf` 已移入 `server_serve_audio.go` |
| 3 | 删除 `organize/seed_compat.go` | 已完成：直接 import `internal/seed`；`organize` 16→15 | 别名/薄包装删除 |
| 4 | 合并 `internal/diag` | 已完成：并回 `server_diag_logs.go`；`internal` 包共 30 个 | 无单消费者微包 |
| 5 | 审计 `jobs` 公开面 | 已完成：包级兼容 `Start*`/`NewJob` 包装清零，统一为 `(*Manager)` 方法，接收者/owner 贯穿任务链 | 公开面只保留实际调用方需要的符号 |
| 6 | 复核 `jobs_core.go` | 505 行，承接原 `jobs.go` 的状态/Job 定义 | 只有确认“状态机”和“Manager”是两个职责时才拆；不为行数拆 |
| 7 | 复核 `httpapi` 路由文件 | 当前 38 个生产文件（占位文件已删除） | 只按真实路由域拆；不再为文件数新增 `partN.go` |
| 8 | store 顶层整库快照 typed | 已完成（第二批）：`currentDB`/`DbRead`/`DbChange`/`Repo.Load/Save`/`Change.Albums` 改为 `model.Library`/`model.Album`；JSON/SQLite codec 仅在边界 `LibraryFromObj`/`Obj()` 转换；生产调用点与全部测试已迁移 | 引入 typed 顶层快照并迁移调用点与 JSON/SQLite codec |
| 9 | 上层 typed 边界收口 | 已完成（第三批）：曲目仓储直读 typed 快照（后续已移除单独的 `TypedTrackRepository` 接口）；`jobs.CommitLyrics` 走注入仓储；`scan` 上一份快照参数与 `trackAnalyzer.prev` 改 typed；SQLite `Load` 与内存回退查询直接用 typed 曲目；新增 `model.Track.Clone` | 生产主链不再在每一层做 `Obj`↔`model.Track` 往返 |

`scan`、`store`、`media` 当前先不动结构：它们文件多但职责集中，先做公开面审计，不为了文件数拆。

## 11. 执行与验收

每一批都按同一节奏：

```text
改调用点 → gofmt → go test ./... → go vet → go test -race（受影响包）
→ check_module_deps → 人工检查 diff 只做移动/改名，不改行为
```

硬性完成条件：

- 依赖方向不变，`tools/check_module_deps.py` 通过；
- 行为不变：现有测试不改断言，只改调用名；
- 包数、文件数只减不增；
- 不新增 `compat_*.go`；
- 发版前跑 `python tools/run_go_coverage.py --strict` 与 `python tools/check_structure.py --strict`。

禁止清单：

- `part1.go` / `part2.go` 式拆分；
- 纯转发层、空包、只有一个消费者的微包；
- 为了降低文件数把不同职责并成巨型文件；
- 新代码继续调用兼容层；
- 用导出符号做包内调用（应改小写）。

# app 应用入口与 HTTP 依赖清单

> 口径：`2027-01-01`（最终审核修复后）。本文记录 `internal/app` 对外导出的入口、`internal/readmodel` 的读模型边界，以及 `internal/httpapi` 仍直接依赖的内部包与保留理由。协议形状（JSON/SQLite/HTTP）不变；这里约束的是 Go 侧入口与依赖方向。

## 1. 规则

1. **命令类包级函数不再作为 HTTP 入口，生产请求路径也不构造服务。** `httpapi` 生产代码中 `app.<命令函数>(` 为 `0`；请求路径统一为 `s.appSvc().<Service>.<Method>(cmd)`，仅在包内复用的解码/转换/错误处理 helper 写成 `*Server` 方法，不再保留内部调用 `app.New()` 的兼容 wrapper。
2. **只允许四类调用面：** 构造器 `app.New` / `app.NewWithTracks`、`Service` 字段上的用例方法、必要的命令/视图 DTO、以及进程启动/组合根的显式装配；`app.InstallLibraryViewBuilders` 只由组合根 `cmd/musiclibdoc/serve.go` 调用一次。`app.New()` 只允许出现在 `Server` 构造（`httpapi.NewServer`）、`appSvc()` 零值默认回退、进程启动/后台维护入口（`cmd/musiclibdoc/main.go` 一次性构造）和测试入口；`app.NewWithTracks` 只用于测试注入仓储。
3. **`app` 只保留 3 个包级导出函数：** `New`、`NewWithTracks`、`InstallLibraryViewBuilders`。其余包级函数全部收为服务方法或未导出 helper。
4. **`app.Service` 是组合根，不是 god 对象。** 它只持有 8 个按域拆分的窄服务与共享 `serviceCore`；领域逻辑在子服务内，跨服务只通过字段组合（`TracksService` 持有 `CatalogService` 以刷新视图缓存）。
5. **读模型在 `internal/readmodel`。** `app`、`httpapi`、测试都从该包取视图 DTO 与脱敏投影；`readmodel` 不得 import `app`/`httpapi`/`jobs`/`store`/`scan`，只允许 `model`/`core`/`codec`/`intake`/`organize`/`provider` 与标准库。
6. **不改外部契约：** 移动入口/DTO 只改变 Go 包位置与调用方式，HTTP 路由、JSON 字段、SQLite 读写与前端缓存键保持原样。

## 2. app 包级导出

| 符号 | 定义 | 归属 | 调用方 | 保留理由 |
|---|---|---|---|---|
| `New` | `service.go` | 组合根 | `httpapi.NewServer` 默认构造、`appSvc()` 零值回退、`cmd/musiclibdoc` 后台维护启动装配、测试入口 | 默认依赖的唯一无参构造入口；不进入 HTTP 请求路径 |
| `NewWithTracks` | `service.go` | 组合根 | `app`/`httpapi` 测试入口 | 用指定 `library.TrackRepository` 隔离测试/注入仓储；生产请求路径已不再调用 |
| `InstallLibraryViewBuilders` | `library_view_builders.go` | 组合根装配 | `cmd/musiclibdoc/serve.go` | 显式把视图构建器装入 `store` 缓存，替代旧 `init()` 注入 |

包级导出常量：`MaxOrganizeTagBatch = 500`（`organize_tags.go`，归属 `Organize`；`httpapi/server_organize.go` 的兼容上限别名与整理标签请求校验、测试使用；保留理由为整理批量改标签的协议上限常量）。

`Service` 组合根（`service.go`）字段：

| 字段 | 类型 | 职责 |
|---|---|---|
| `Catalog` | `*CatalogService` | 曲库/专辑/曲目读模型、统计、视图缓存与失效 |
| `Tracks` | `*TracksService` | 标记、标签编辑、专辑元数据写入与预览 |
| `Lyrics` | `*LyricsService` | 歌词预览/编辑/保存/偏移/候选选择 |
| `Organize` | `*OrganizeService` | CUE、整理预览缓存、整理落位与整理后索引同步 |
| `Intake` | `*IntakeService` | 最近入库、撤销/忽略/确认/移动、入库维护与整理标签目标 |
| `Media` | `*MediaService` | 封面 GC、播放缓存、无损检测与频谱 |
| `Config` | `*ConfigService` | 配置保存/恢复、端口写入、地区规则、通知测试 |
| `Diag` | `*DiagService` | 音频/目录/日志/Cookie/网络/平台诊断 |

`Service` 还提供只读访问器 `TrackRepository()`（`service.go`）：返回构造时注入的共享 `library.TrackRepository`；`httpapi.Server.repo()` 直接委托它，`Server` 不再另存 `tracks` 字段，外部替换 `Server.App` 后，HTTP 只读查询与用例写入始终使用同一仓储源。

## 3. 服务方法与调用面

### 3.1 `CatalogService`（11 方法）

| 方法 | 定义 | 主要调用方 | 收口职责 |
|---|---|---|---|
| `LibrarySnapshot` | `library.go` | `httpapi` 兼容测试、app 测试 | 取曲库类型化快照（可带访问者/骨架/紧凑标志） |
| `LibraryRaw` | `library.go` | `httpapi/server_library.go` | 取曲库原始投影给 HTTP 序列化，保 `/api/library` 形状 |
| `Album` | `library.go` | `httpapi/server_library.go` | 按 id 取专辑视图，拒绝越界/不存在 |
| `Tracks` | `library.go` | `httpapi/server_library.go` | 取曲目视图列表 |
| `Track` | `library.go` | `httpapi/server_library.go` | 按 id 取单曲视图 |
| `TracksPage` | `library.go` | `httpapi/server_tracks_page.go` | 曲库分页查询（目录/搜索/无损筛选/排序下推） |
| `LibraryStats` | `library_stats.go` | `httpapi/server_library_stats.go` | 曲库统计聚合与缓存 |
| `LibraryRevision` | `service.go` | `httpapi/server_library.go` | 当前曲库视图版本（ETag/缓存键） |
| `InvalidateLibrary` | `service.go` | app 内部写入后/测试 | 使曲库投影缓存失效 |
| `StatusStats` | `status_stats.go` | `httpapi/server_system.go` | `/api/status` 的曲库状态统计快照 |
| `TopDirs` | `topdirs.go` | `httpapi/server_regions.go` | 顶部分区/目录统计 |

### 3.2 `TracksService`（17 方法）

| 方法 | 定义 | 主要调用方 | 收口职责 |
|---|---|---|---|
| `SaveAlbumMeta` | `album_meta.go` | app 内部/测试 | 保存专辑元数据并刷新缓存 |
| `DecodeCoverRaw` | `album_meta.go` | `httpapi/server_album_tags.go`、测试 | 解码封面 data URL 为字节与 MIME |
| `AlbumMetaUpdates` | `album_meta.go` | app/httpapi 测试 | 把封面覆写等操作投影成元数据更新 |
| `ApplyOverrideMetaFallback` | `album_meta.go` | 测试/内部调用 | 应用封面覆写后的字段回退 |
| `ApplyAlbumTagLock` | `album_meta.go` | 测试/内部调用 | 应用专辑标签锁定字段 |
| `AlbumMetaTargetID` | `album_meta.go` | 测试/内部调用 | 解析专辑元数据写入目标 id |
| `SaveAlbumName` | `album_name.go` | `httpapi/server_album_routes.go` | 人工保存专辑名并重挂专辑 |
| `UnmatchAlbums` | `album_name.go` | `httpapi/server_album_routes.go` | 取消专辑匹配 |
| `AlbumTagPreview` | `album_preview.go` | `httpapi/server_album_tags.go` | 专辑批量标签修改预览 |
| `AlbumTagPreviewACL` | `album_preview.go` | `httpapi/server_album_tags.go` | 按访客 ACL 过滤曲目后生成专辑批量标签修改预览 |
| `TagDetail` | `album_tags.go` | app/httpapi 测试 | 把标签错误映射为 HTTP 失败参数 |
| `FlagTrack` | `tracks.go` | `httpapi/server_library.go` | 单曲人工标记 |
| `FlagTracks` | `tracks.go` | `httpapi/server_library.go` | 批量人工标记（含跳过项） |
| `EditTracksTags` | `tracks_tags_edit.go` | `httpapi/server_album_tags.go` | 批量标签编辑（写盘/重算/保存索引） |
| `EditAlbumMeta` | `tracks_tags_edit.go` | `httpapi/server_album_meta.go` | 专辑元数据编辑（租约/写盘/部分完成判定） |
| `AlbumTracksForMetaEdit` | `tracks_tags_edit.go` | `httpapi/server_album_meta.go` | 取专辑下用于元数据编辑的曲目集合 |
| `SaveAlbumMetaEdit` | `tracks_tags_edit.go` | app 测试/内部 | 保存编辑后的专辑元数据 |

### 3.3 `LyricsService`（6 方法）

| 方法 | 定义 | 主要调用方 | 收口职责 |
|---|---|---|---|
| `PickLyricCandidate` | `lyric_candidate.go` | `httpapi/server_album_routes.go` | 选择保存歌词候选（前端正文优先，否则重查） |
| `LyricsEdit` | `lyrics_edit.go` | `httpapi/server_lyrics.go` | 读歌词编辑视图 |
| `LyricsPreview` | `lyrics_edit.go` | `httpapi/server_lyrics.go` | 预览歌词编辑/匹配结果 |
| `SaveLyrics` | `lyrics_edit.go` | `httpapi/server_lyrics.go` | 保存歌词（预检/留底/复检入库） |
| `ParseOffsetMS` | `lyrics_edit.go` | `httpapi/server_lyrics.go` | 解析并校验歌词整体偏移毫秒数 |
| `OffsetLyrics` | `lyrics_edit.go` | `httpapi/server_lyrics.go` | 应用整体偏移并写回 |

### 3.4 `OrganizeService`（18 方法）

| 方法 | 定义 | 主要调用方 | 收口职责 |
|---|---|---|---|
| `CueList` | `cue.go` | `httpapi/server_cue.go` | CUE 列表遍历/解析与访客脱敏 |
| `CueSplitPlan` | `cue.go` | `httpapi/server_cue.go` | CUE 分轨前置校验与计划 |
| `CueTagPlan` | `cue.go` | `httpapi/server_cue.go` | CUE 补标签计划 |
| `PreviewItems` | `organize.go` | 测试/内部 | 整理预览条目投影 |
| `PreviewSummary` | `organize.go` | 测试/内部 | 整理预览汇总投影 |
| `Style` | `organize.go` | `httpapi/server_organize.go` | 当前整理命名风格 |
| `SyncLibraryIndexAfterOrganizeTag` | `organize_index.go` | `httpapi/server_organize.go` 回调 | 整理改标签后重建索引、重算专辑并迁移元数据 |
| `SourceAllowed` | `organize_one.go` | `httpapi/server_organize_one.go`、测试 | 整理源路径边界校验 |
| `ApplyOne` | `organize_one.go` | `httpapi/server_organize_one.go` | 单曲整理落位 |
| `BuildPreview` | `organize_preview.go` | `httpapi/server_organize.go` | 整理预览响应构建与脱敏 |
| `MaskPreviewWarnings` | `organize_preview.go` | app 测试/内部 | 访客模式清理预览告警路径 |
| `MaskPreviewItems` | `organize_preview.go` | `httpapi` 视图测试/内部 | 访客模式清理预览条目路径 |
| `CollectOrganizePreview` | `organize_preview.go` | `httpapi/server_organize.go` | 收集/缓存待整理预览 |
| `InvalidateOrganizePreview` | `organize_preview.go` | `httpapi/server_organize.go`、入库/单曲整理 | 使整理预览缓存失效 |
| `TagBatchList` | `organize_tags.go` | `httpapi/server_organize.go` | 待整理标签批次列表 |
| `TagBatchFrom` | `organize_tags.go` | `httpapi/server_organize.go` | 从请求字段构造标签批次 |
| `ApplyTagBatch` | `organize_tags.go` | `httpapi/server_organize.go` | 批量整理改标签 |
| `ApplyTag` | `organize_tags.go` | `httpapi/server_organize.go` | 单批次整理改标签（含索引同步回调） |

### 3.5 `IntakeService`（13 方法）

| 方法 | 定义 | 主要调用方 | 收口职责 |
|---|---|---|---|
| `Revert` | `intake.go` | `httpapi/server_intake.go` | 撤销入库（支持 legacy/活跃任务校验） |
| `Forget` | `intake.go` | `httpapi/server_intake.go` | 忽略入库记录 |
| `Mark` | `intake.go` | `httpapi/server_intake.go` | 确认/标记入库复核状态 |
| `Move` | `intake.go` | `httpapi/server_intake.go` | 移动入库落位文件并同步记录/旁文件 |
| `RepathedSidecars` | `intake.go` | `httpapi` 测试 | 计算移动后旁文件路径，供撤销/响应复用 |
| `PathWithin` | `intake.go` | app/httpapi 测试 | 入库路径归属判断 |
| `OutcomeResponse` | `intake.go` | `httpapi/server_organize_one.go` | 构造整理/入库结果响应 DTO |
| `Maintenance` | `intake_maintenance.go` | `cmd/musiclibdoc/main.go`、测试 | 入库账本后台维护（过期归档/推进 scanned） |
| `AlbumKey` | `intake_view.go` | `httpapi` 测试 | 计算最近入库专辑归并键 |
| `Page` | `intake_view.go` | `httpapi` 测试 | 最近入库分页 |
| `Recent` | `intake_view.go` | `httpapi/server_intake.go` | 最近入库聚合视图 |
| `BuildItem` | `intake_view.go` | `httpapi` 测试 | 单条入库记录转视图/访客脱敏 |
| `TagTarget` | `organize.go`、`intake.go` | `httpapi` 测试 | 判断整理改标签目标是否为入库记录 |

### 3.6 `MediaService`（7 方法）

| 方法 | 定义 | 主要调用方 | 收口职责 |
|---|---|---|---|
| `CoverGC` | `cover_gc.go` | `httpapi/server_media_routes.go` | 手动封面缓存清理（互斥/租约/中止） |
| `CoverGCStatus` | `cover_gc.go` | `httpapi/server_media_routes.go` | 封面 GC 状态长轮询快照 |
| `LosslessStart` | `lossless.go` | `httpapi/server_lossless.go` | 无损检测启动（互斥/参数归一/任务入队） |
| `MediaCache` | `media_cache.go` | `httpapi/server_media_routes.go` | 媒体缓存统计 |
| `ClearPlayCache` | `media_cache.go` | `httpapi/server_media_routes.go` | 清空试听缓存 |
| `TrackSpectrum` | `spectrum.go` | `httpapi/server_lossless.go` | 单段频谱缓存与整形 |
| `TrackFullSpectrum` | `spectrum.go` | `httpapi/server_spectrogram.go` | 全曲时频谱计算与响应 |

### 3.7 `ConfigService`（8 方法）

| 方法 | 定义 | 主要调用方 | 收口职责 |
|---|---|---|---|
| `RestoreCorruptConfig` | `config_restore.go` | `httpapi/server_system.go` | 配置损坏时从备份恢复并审计 |
| `SaveConfig` | `config_save.go` | `httpapi/server_system.go` | 配置补丁校验/清洗/原子提交 |
| `WritePortValue` | `config_save.go` | `httpapi/server_login.go` | 首次设置写入运行时端口文件 |
| `BroadMusicDirWarnings` | `config_save.go` | `httpapi/server_login.go` | 生成宽根音乐目录告警 |
| `Regions` | `regions.go` | `httpapi/server_regions.go` | 歌手地区列表/视图口径 |
| `SetRegionManual` | `regions.go` | `httpapi/server_regions.go` | 手工归类歌手地区并写配置 |
| `ForgetRegion` | `regions.go` | `httpapi/server_regions.go` | 忘记地区判断缓存 |
| `SendNotifyTest` | `system_notify.go` | `httpapi/server_jobs_routes.go` | 通知测试（表单覆盖/凭据沿用/通道选择） |

### 3.8 `DiagService`（13 方法）

| 方法 | 定义 | 主要调用方 | 收口职责 |
|---|---|---|---|
| `DiagAudio` | `diag_audio.go` | `httpapi/server_diag.go` | 音频试听诊断（stat/ffprobe/转码/修复缓存） |
| `DiagnoseStatFailure` | `diag_audio.go` | `httpapi/server_media_routes.go`（`writeAudioStatError`） | 把 stat 失败转成用户可读诊断步骤 |
| `WriteDiagCoverReport` | `diag_cover.go` | `httpapi/server_diag.go` | 封面管线诊断文本报告 |
| `DirProbeSnapshot` | `diag_dirprobe.go` | `httpapi/server_diag.go` | 目录权限体检快照 |
| `RefreshDirProbe` | `diag_dirprobe.go` | `httpapi/server_diag.go` | 启动/刷新目录探测 |
| `CancelDirProbe` | `diag_dirprobe.go` | `httpapi/server_diag.go` | 取消目录探测 |
| `DirProbeFailedReport` | `diag_dirprobe.go` | `httpapi/server_diag.go` | 目录探测失败清单文本 |
| `LogsText` | `diag_logs.go` | `httpapi/server_diag_logs.go` | 运行日志尾读 |
| `WriteReportCSV` | `diag_logs.go` | `httpapi/server_diag_logs.go` | 整库问题清单 CSV 流式导出（含公式注入转义） |
| `CookieCheck` | `diag_probe.go` | `httpapi/server_diag.go` | 平台 Cookie 体检 |
| `NetProbe` | `diag_probe.go` | `httpapi/server_diag.go` | 歌词源网络探测 |
| `SourcesSnapshot` | `sources.go` | `httpapi/server_sources.go` | 平台状态快照（注册表/关闭状态） |
| `SourcesProbe` | `sources.go` | `httpapi/server_sources.go` | 平台并发连通性探测 |

## 4. app 导出命令、视图与错误符号

下面按归属服务列出全部其余导出类型/变量；调用方为 `httpapi` 请求解码或响应编码（以及对应 app/httpapi 测试），保留理由都是「服务入参/响应/错误协议 DTO」——不承担跨层业务逻辑。服务类型本身见 §2。

| 归属 | 导出类型（owner 均为对应服务） | 调用方与保留理由 |
|---|---|---|
| 无（组合根/共享） | `Service` | `httpapi.Server`、cmd/测试；组合根，持有 8 个服务 |
| `Catalog` | `TrackPageView`、`CountRow`、`IssueStatRow`、`LibraryStats`、`StatusStats` | `httpapi` 曲库统计/分页与 `/api/status` 响应投影 |
| `Tracks` | `AlbumTrackOverride`、`AlbumMetaEditRequest`、`AlbumMetaEditResult`、`AlbumMetaOneOut`、`AlbumMetaSaveOptions`、`AlbumNameInput`、`AlbumTagPreviewAlbum`、`AlbumTagPreviewTrack`、`AlbumTagPreview`、`TagTrackEdit`、`TagEditRequest`、`TagEditFail`、`TagEditFailParams`、`TagEditFailureItem`、`TagEditResult`、`TagPins`、`FlagBatchParams`、`FlagSkipped`、`FlagBatch`、`TracksTagsEditCommand`、`TracksTagsEditOutcome`、`AlbumMetaEditCommand`、`AlbumMetaEditOutcome` | `httpapi` 标记/标签/专辑元数据 handler 与测试；命令/结果/失败明细 DTO |
| `Lyrics` | `LrcInfoView`、`LrcStatsView`、`LyricsTrackNameView`、`LyricsPreviewTrackView`、`LrcEditResponse`、`LrcSaveResponse`、`LyricsOffsetMessageParams`、`LrcOffsetResponse`、`LyricsPreviewResponse`、`LyricsCommitFunc` | `httpapi` 歌词编辑接口与 jobs 注入回调；响应/提交 DTO |
| `Organize` | `UseCaseError`、`CueListInput`、`CueItemView`、`CueListResponse`、`CueSplitInput`、`CueSplitPlan`、`OrganizePreviewItem`、`OrganizePreviewSummaryView`、`OrganizeStyleView`、`OrganizeOneConfig`、`IngestIntegrityWarning`、`IngestIntegrityResult`、`OrganizeOneCommand`、`OrganizeOneResult`、`OrganizeOneFail`、`OrganizePreviewResponse`、`OrganizeTagBatch`、`OrganizeTagBatchResult`、`OrganizeTagBatchErrorItem`、`OrganizeTagBatchInput`、`OrganizeTagCommand`、`OrganizeTagApplyResult` | `httpapi` CUE/整理预览/单曲整理/批量标签 handler 与测试；命令/结果 DTO |
| `Intake` | `IntakeError`、`IntakeRevertResult`、`OutcomeNotePart`、`OutcomeReply`、`IntakeMoveResult`、`IntakeRevertCommand`、`IntakeMarkCommand`、`IntakeMoveCommand`、`IntakeListQuery`、`IntakeItemView`、`IntakeRecentView` | `httpapi` 入库列表/撤销/移动 handler 与测试；命令/结果 DTO |
| `Media` | `CoverGCStatusResponse`、`CoverGCResponse`、`CoverStoreGCRunner`、`CoverGCDeps`、`LosslessStartDeps`、`MediaCacheResponse`、`CacheClearResponse`、`MediaCacheDeps`、`SpectrumResponse`、`FullSpectrumResponse` | `httpapi` 封面 GC/缓存/无损/频谱 handler 与测试；响应及窄回调依赖 DTO |
| `Config` | `ConfigSaveCommand`、`ConfigSaveOutcome`、`ConfigSaveFailure`、`RegionCatView`、`RegionRow`、`RegionList`、`RegionFailure`、`RegionManualCommand`、`ForgetRegionCommand`、`ForgetRegionOutcome`、`NotifyTestCommand` | `httpapi` 配置/地区/通知测试 handler 与测试；命令/结果 DTO |
| `Diag` | `DiagAudioProbeView`、`DiagAudioDeps`、`DirProbeResponse`、`DirProbeRefreshResponse`、`CookieCheckItem`、`NetProbeCell`、`NetProbeRow`、`NetProbeVerdictParams`、`NetProbeResponse`、`SourceStateView`、`ProbeSample`、`SourcesSnapshotView` | `httpapi` 诊断/Cookie/网络/平台状态 handler 与测试；响应及窄回调依赖 DTO |

包级错误变量（定义在 app，供 httpapi 错误映射与测试断言）：

| 符号 | 定义 | 归属 | 调用方 | 理由 |
|---|---|---|---|---|
| `ErrConfigNotCorrupt` | `config_restore.go` | `Config` | `httpapi/server_system.go` 错误映射 | 区分“配置未损坏”与恢复失败 |
| `ErrUnsupportedFlag` | `tracks.go` | `Tracks` | `httpapi/server_library.go` 错误映射 | 不支持的人工标记值 |
| `ErrTrackNotFound` | `tracks.go` | `Tracks` | `httpapi/server_library.go` 错误映射 | 曲目不存在的统一错误 |

## 5. `httpapi` 剩余直接依赖（2027-01-01 复核）

当前 `httpapi` 生产代码直接 import **22 个内部包**（不追求归零）。分类与处理如下：

| 分类 | 内部包（生产文件数/用途） | 处理 | 原因 |
|---|---|---|---|
| 协议/序列化 | `httpkit`（27 文件）、`readmodel`（7）、`model`（21）、`core`（19）、`auditmeta`（3） | 保留 | 统一 JSON/错误/ETag 响应、视图 DTO 与访客脱敏、请求/响应模型类型、审计标签 |
| 应用用例 | `app`（16 文件） | 保留 | 只通过 `s.appSvc()` 调用服务方法与 DTO；`app.<命令函数>` 调用为 0；请求路径不再用 `app.New`/`app.NewWithTracks` 构造服务 |
| 存储/基础设施 | `store`（18 文件） | 收缩后保留（仅协议基础设施，见 §5.1） | 认证会话/登录锁、配置快照与保存、路径 ACL/根策略、操作审计、日志、数据目录/版本、SQLite 诊断快照、分页查询 DTO；不直接调用业务读写仓储方法 |
| 任务 | `jobs`（16 文件） | 保留 | `HandlerWithManager` 注入、手动写租约适配、任务入队/查询/取消/快照、通知与周期任务 |
| 领域/只读辅助 | `intake`（3）、`library`（2）、`playback`（3） | 保留 | 入库/整理状态常量与类型；`library.TrackRepository` 只用于默认/注入装配；试听路径与转码判定 |
| 领域/单点辅助 | `avio`（1）、`coverlib`（1）、`envkeys`（1）、`lyrics`（1）、`media`（1）、`model/codec`（1）、`organize`（1）、`pathguard`（1）、`provider`（1）、`scanstats`（1）、`trimapi`（1） | 保留 | 试听文件范围读取、封面 URL/路径、环境键名、歌词常量、媒体类型、曲库缓存 JSON 编解码、整理缓存版本、共享根 ACL 的真实路径解析、运行时/凭据类型、`/debug/metrics`、fnOS 网关身份头 |

> 复核重点：`httpapi` 对 `store` 的直接 import **不承担曲库业务读写**——没有直接调用曲目/专辑/配置业务写入用例；所有业务读写都经 `app` 子服务。剩余直接使用面如下。

### 5.1 `httpapi` 对 `store` 的直接使用清单

| 类别 | 使用的 `store` 符号 | 分布 | 保留理由 |
|---|---|---|---|
| 会话/认证 | `AuthOf`、`AuthEnabled`、`PasswordOK`、`PasswordHashNeedsUpgrade`、`MustChangePassword`、`ConfigMustChangePassword`、`SetPassword`、`SetupCodeOK`、`RemoveInitialPasswordFile`、`RemoveSetupCodeFile`、`InitialPasswordPath`、`InitialPassword` | `server_auth.go`、`server_login.go`、`server_identity.go`、`server_gateway_auth.go` | HTTP 登录/登出/首次设置与网关鉴权协议 |
| 配置 | `LoadConfigSnapshot`、`Config`、`UpdateConfig`、`SanitizeConfigPatch`、`ConfigReadFailed`、`ConfigReadError`、`ConfigCorrupt`、`ConfigRestoreCandidate`、`MarkMusicDirsUserSet`、`ValidMusicDir`、`ConfigSnapshotVersion`、`AtomicWriteMode` | `server_auth.go`、`server_login.go`、`server_system.go`、`server_runtime.go`、`server_organize.go`、`server_lyrics.go` | 读取类型化配置快照做权限/路由判定；配置补丁边缘校验与损坏状态展示（写配置主用例在 `app.Config.SaveConfig`） |
| 路径/ACL | `DataDir`、`LoadRootPolicy`、`NewRootPolicy`、`RootPolicy`、`AuthorizedPaths`、`PathInside`、`PathSame`、`Relate`、`DBCorrupt`、`DataDirACLResetCommand` | `server_acl.go`、`server_media_routes.go`、`server_serve_audio.go`、`server_static.go`、`server_runtime.go`、`server_lyrics.go`、`server_organize.go`、`server_organize_one.go` | 请求级文件 ACL、路径归属/展示与静态资源/试听路径边界 |
| 日志/审计/诊断 | `Logf`、`AppendAudit`、`AuditEntry`、`ListAudit`、`RecoverLog`、`SQLiteStats`、`SQLiteStatsSnapshot`、`DataVersion` | `server_acl.go`、`server_auth.go`、`server_login.go`、`server_jobs_routes.go`、`server_runtime.go`、`server_library.go`、`server_tracks_page.go` | 审计记录、错误日志、`/api/audits` 只读、`/debug` SQLite 快照与视图缓存版本 |
| 分页查询协议 | `TrackPageQuery`、`LosslessCounts` | `server_tracks_page.go`；`TrackPageQuery` 同时被 `app.Catalog.TracksPage` 接收 | 仅作为 HTTP 参数解码/响应字段的协议 DTO；实际 SQLite 查询在 `app.Catalog.TracksPage` 内，不在 `httpapi` 直连仓储 |

### 5.2 仍保留的边界与后续观察点

- `httpapi` 仍直接调用 `jobs` 做租约/任务编排适配；任务执行与状态机仍归 `jobs`，不把整块任务管理搬进 HTTP。
- `httpapi` 生产请求路径不再保留 `intakeAlbumKey`、`intakePage`、`tagDetail`、`decodeCoverRaw`、`outcomeResponse` 等兼容/测试 wrapper；包内复用的 helper 一律作为 `*Server` 方法，经 `s.appSvc().<Service>.<Method>` 走 `Server.App` 注入实例。测试入口直接调用 `app.New().<Service>.<Method>`，不再通过生产包级 wrapper 绕过注入实例。
- `readmodel` 的视图投影与 `LibraryRawView` 保持 JSON 原始 map 边界（已在 `typed-boundaries` 基线登记为 `json` 边界，不属于领域类型化债务）。
- 若后续继续压缩 `httpapi` 的 `library`/`playback` 直接引用，应先在 `app` 增加真实用例并迁移调用，再删 import；本轮不为了依赖数归零而新增转发层。

## 6. 读模型分包记录

- `internal/readmodel` 承接原 `internal/app` 的 `view_types.go`、`viewer.go`、`viewer_text.go`、`viewer_projection.go`、`viewer_job.go`、`config_projection.go`，并新增 `library_raw.go`、`intake_note_part.go`。
- 视图构建（`library_view_build.go`、`library_view_rows.go`、`library_view_builders.go` 等）留在 `app`；`app.Catalog` 负责缓存与失效，`readmodel` 只做纯投影/脱敏。
- 依赖门禁：`tools/check_module_deps.py` 把 `internal/readmodel` 登记为层 5，并禁止依赖 `app`/`httpapi`/`jobs`/`store`/`scan`；`tools/check_typed_boundaries.py --strict` 当前基线 78 项（`domain` 0，`json` 62、`config` 7、`error` 9），其中视图投影相关为已登记的 JSON 协议边界。

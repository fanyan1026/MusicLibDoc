# Track 字段所有权与边界契约

> 性质：本文是 `model.Track` 字段所有权与边界契约，并记录阶段 5（Track 字段分组）落地后的现状。阶段 5 已完成：核心身份/路径/标签/歌词元数据保留在 `model.Track`，上下文与派生状态值位于 `internal/model/state` 并按组匿名嵌入 `model.Track`；后续按本文约束维护，不再使用“迁移前可能仍存在过渡字段”的口径。
>
> 相关文档：[TRACK_CODEC_CONTRACT.md](TRACK_CODEC_CONTRACT.md)、[ARCHITECTURE.md](ARCHITECTURE.md)、[MODULES.md](MODULES.md)、[REFACTORING.md](REFACTORING.md)。

## 1. 四条底线

1. **唯一持久化聚合是 `codec.TrackRecord`**：每次持久化仍是一条曲目一行聚合记录，承载 JSON/SQLite 形状、`Extra`、`present`、`Obj/FromObj`、`MarshalJSON`、`Clone` 和三方合并；不制造多套并行持久化数据源。
2. **单一持久化聚合不等于单一共享 Track 模型**：
   - `model.Track`：核心领域对象，直接持有稳定身份、路径、标签/歌词元数据，并匿名嵌入 `internal/model/state` 的各状态组；
   - 上下文状态（物理类型在 `internal/model/state`，语义 owner 在对应流程包）：`state.Scan`、`state.Review`、`state.ManualFlags`、`state.Auto`、`state.LosslessState`、`state.Cover`、`state.Display`；
   - 读模型：`readmodel.TrackView` / `readmodel.LibraryView` / `readmodel.LibraryRawView`，纯只读投影与访客脱敏。
3. **HTTP 不直接序列化 `TrackRecord`**（曲库缓存原始 JSON 输出这一协议边界除外，见 [APP_API.md](APP_API.md)）；`scan` 不把展示字段写进核心字段；`codec` 不依赖 `scan/jobs/lyrics/httpapi`。
4. **`Extra` 只承担未知历史/插件字段透传**；出现位、空值 key、空切片等历史形状只由 `codec` 与 `model/presence_bridge.go` 维护；已知业务字段不得回落到 `Extra`。

## 2. 当前字段分类（79 = 28 + 48 + 3）

> 计数以当前 `main` 的 `model.Track` 为准：77 个导出字段 + `present`、`audioReadFailed` 两个非导出字段。

### 2.1 持久化领域字段（28 个，位于 `model.Track` 核心，持久化时由 `TrackRecord` 承载）

| 组 | 字段 | 当前归属 | 主写入入口 |
|---|---|---|---|
| 身份/路径（15） | `ID, Path, Rel, Name, Title, Artist, Album, AlbumArtist, AlbumID, ArtistID, AlbumDir, TrackNo, Disc, Year, Duration` | `model.Track` | 扫描/改名/整理/标签编辑命令 + 仓储保存；`Year` 保留历史数值/字符串原类型，`Disc` 兼容 `disc_no` 读取 |
| 标签/文件元数据（8） | `TagTitle, TagArtist, TagAlbum, TagTrack, TagSource, TagWritable, Mtime, Size` | `model.Track`（文件/标签元数据） | 扫描检查、标签刮削/编辑后重检 + 仓储保存；HTTP 不直接更新 |
| 歌词文件元数据（5） | `LrcPath, LrcName, LrcEncoding, LrcLines, InlineKey` | `model.Track`（歌词文件元数据） | 扫描检查与歌词保存/重检命令；扫描只收集文件元数据，不写复核结论 |

### 2.2 上下文与派生状态字段（48 个）

> 语义所有权归对应流程包；物理值类型定义在叶子包 `internal/model/state`，并按组匿名嵌入 `model.Track`，保持外部 JSON/SQLite/选择器形状不变。

| 语义归属 | 字段 | 数量 | 主写入入口 | 说明 |
|---|---|---:|---|---|
| `state.Scan`（语义 owner：`scan`） | `Sig, Rules, Reused, Status, Issues, IssueCount, FixedActions, EditedAt, FlagsAt, PrevID` | 10 | `scan` 检查/收口；任务层只通过 `scan` 状态入口或合并契约更新 | `Sig` 保留历史字符串/数组形态；`Issues`/`FixedActions` 保持非 nil 空切片形状 |
| `state.Review`（语义 owner：`lyrics`/`jobs`） | `LrcTrans, LrcFP, LrcWriteError, LyricReview, LyricReviewCode, LyricReviewParams, Compare, Verify` | 8 | `jobs` 的 `ApplyLyricReview`/`CommitLyrics`/重检命令 + `fix` 判定策略 | 扫描只继承旧值；HTTP 不写歌词/复核状态 |
| `state.ManualFlags`（语义 owner：`manual`/`fix`） | `Instrumental, InstrumentalBy, Manual, Perfect, PerfectNote, ManualState, NotBilingual, NotBilingualNote` | 8 | `fix.ApplyManual` + `model.Manual` helper | `ManualState` 编码为历史 `manual` 对象；兼容布尔字段保留 |
| `state.Auto`（语义 owner：`jobs`） | `AutoSig, AutoAt, AutoTry, AutoTrySig` | 4 | `jobs` 自动刮削/监听/重检状态入口 | `MigrateAutoBaselines` 从 `scan` 移入 `jobs`；扫描不再直接写 `Auto*` |
| `state.LosslessState`（语义 owner：`jobs`） | `Lossless` | 1 | `jobs` 无损任务状态 helper | 嵌套 `TrackLossless` 落库；出现位保持 `"lossless": null` 等历史形状 |
| `state.Cover`（语义 owner：`scan`） | `CoverEmbeddedPath, CoverHash, CoverEmbedded` | 3 | `scan` 封面缓存/内嵌封面服务 | 从核心字段移出；HTTP 不直接操作封面缓存 |
| `state.Display`（语义 owner：`scan`/读模型派生） | `AlbumName, AlbumDisplay, AlbumArtistTag, AlbumArtistKind, AlbumArtistShare, IsSingle, ArtistMain, ArtistRaw, ArtistFeat, ArtistKind, DirArtist, DirAlbum, DirAlbumRaw, DiscDir` | 14 | `scan` 归组/派生或 app/readmodel 重算 | 派生展示字段，不属于核心身份；当前为了 SQLite/JSON 契约仍持久化在 `TrackRecord` 内 |

### 2.3 codec / 瞬时元数据（3 个）

| 字段 | 归属 | 持久化 | 规则 |
|---|---|---|---|
| `Extra` | `codec.TrackRecord`（兼容元数据） | 是（只存未知历史/插件字段） | 仅 codec/合并函数透传；禁止 `SetExtra/DeleteExtra` 类绕过入口；已知字段不得回落 |
| `present` | `model` 出现位桥接（`model/presence_bridge.go`） | 否 | codec decode/encode 与状态 setter 经桥接读写，保持历史空值 key 往返形状 |
| `audioReadFailed` | `scan` 进程内瞬时信号 | 否 | 不进入 `TrackRecord`/JSON/Obj；不得跨任务持久化 |

## 3. 状态变更规则

- 每个状态只有**一个语义变更入口**；扫描失效、复核、修复、自动刮削等流程可以触发变更，但必须调用 owner 提供的 helper/命令，不能各自直接同步字段。
- `scan` 可以复用旧记录并继承旧状态值，但新增或改变状态必须走状态 owner 入口。
- `jobs_scan_merge_change` 等流程层只保留“什么情况下变更”的流程判断；字段级出现位、空值、克隆和合并细节归 `codec` 与对应状态 helper。
- 状态物理值类型在 `internal/model/state`，按组匿名嵌入 `model.Track`；状态变更函数留在 `scan`/`lyrics`/`manual(fix)`/`jobs` 中。

## 4. HTTP / scan / 读模型边界

- `httpapi`：鉴权/ACL、参数解码、调用 app 用例、错误码映射、响应编码、流式传输。禁止直接写仓储、写文件、拼装曲库视图或直接序列化 `TrackRecord`（曲库缓存原始 JSON 输出例外，见 APP_API）。
- `app`：按用例拆分为 8 个窄服务（`Catalog`、`Tracks`、`Lyrics`、`Organize`、`Intake`、`Media`、`Config`、`Diag`），负责读模型构建/缓存与用例编排，纯投影与脱敏在 `readmodel`，不造 26 依赖的 god `Service`；文件写入继续走 `filetx`/仓储事务。
- `scan`：只产出扫描数据和持久化结果，不构建前端曲库视图，不把展示字段写进核心字段。
- `readmodel`：纯只读投影与访客脱敏，不访问存储；依赖 `core`/`model`/`model/codec`/`intake`/`provider`，不依赖 `organize`/`store`/`scan`。
- 读模型：`readmodel.TrackView`（单曲/列表）/`readmodel.LibraryRawView`（大库序列化快速路径）；访客脱敏与字段裁剪只在读投影完成一次。

## 5. 物理拆分门槛

默认所有持久化字段仍在 `codec.TrackRecord` 的同一行聚合中（保持现有 SQLite/JSON 契约）。只有同时满足以下条件才立项将某状态移出为独立存储：

1. 已证明该状态有独立生命周期（独立写频率、独立大对象、独立保留/清理周期或独立索引需求）；
2. 已完成所有权矩阵中该状态的唯一写入入口和读路径收口；
3. 已给出 SQLite/JSON 迁移、跨表事务/一致性、旧版本兼容读取和回滚方案；
4. 已补充对应契约测试与真实 fnOS/NAS 冒烟计划。

不满足时只按逻辑和类型所有权分开，不拆表、不引入多套持久化记录。

# Track Codec 契约

> 性质：`internal/model/codec` 的目标契约与迁移规则。截至 R2c，Track/Album/Library/Issue 的 `Obj/FromObj`、`MarshalJSON`、`TrackRecord`、状态对象 helper 与三方合并已收口；`model` 根包不再保留编解码实现，状态 setter 经 `presence_bridge.go` 维护出现位。出现位定义与物理状态拆分暂留 `model/presence`/`model`，按本文与 [REFACTORING.md](REFACTORING.md) 推进。过渡期不允许新增重复 codec 实现。

## 1. 包与依赖

- 包位置：`internal/model/codec`（package `codec`）。
- 职责：`TrackRecord` 持久化聚合、`present` 出现位、`Extra` 透传、`Obj/FromObj`、`MarshalJSON`、`Clone`、三方合并；以及 Album/Library/Issue 等 model 记录的旧 map/JSON 转换。
- 依赖方向：`codec → model / library / model/state`（以及必要纯类型叶子包）。
- 明确禁止：
  - `model` 依赖 `codec`；
  - `codec` import `scan`、`lyrics`、`jobs`、`httpapi` 等流程/编排包；
  - 流程包 import `codec`（持久化适配放在 `store/repo` 或 app/装配适配层）；
  - 保留第二套并行 codec 实现或让 `model` 根包继续保留持久化转换逻辑。

## 2. `TrackRecord` 形状

- 唯一持久化聚合：一条曲目对应一个 `TrackRecord`，对应 SQLite/JSON 的一行记录。
- 组成：
  - `library.Track` 核心领域字段（28 个持久化领域字段）；
  - 上下文/派生状态值（`state.Scan`、`state.Review`、`state.Manual`、`state.Auto`、`state.Lossless`、`state.Cover`、`state.Display` 等）；
  - `Extra`：仅未知历史/插件字段；
  - `present`：历史出现位，不落库/不输出 JSON，只用于保持空值 key 的往返形状。
- 不属于 `TrackRecord`：`audioReadFailed`（scan 进程内瞬时信号）。
- 外部形状不变：JSON 字段名/类型/字段顺序快路径、空值/缺失键/空数组/`null` 嵌套对象、`Disc` 兼容 `disc_no` 读取、`Year` 保留数值/字符串原类型、SQLite 行列内容、`manual/compare/lossless/verify` 嵌套结构。

## 3. 契约测试（所有迁移阶段必须保持通过）

### 3.1 Track JSON 黄金测试

- 空字符串/`false`/`0` 等“曾出现但值为空”的 key 必须保留；
- 缺失键不得输出；
- 未知键进入 `Extra` 并原样输出，已知字段不得回落到 `Extra`；
- `Year` 数值与字符串两种输入往返类型不变；
- `Sig` 历史字符串/数组形态往返不变；
- `manual/compare/lossless/verify` 的已知键、未知键、`null`、空对象、空数组形状不变；
- `disc`/`disc_no` 兼容读取，输出统一为规范字段；
- `MarshalJSON` 字段顺序快路径与 map 路径输出一致；`Issues`/`FixedActions`/`ArtistFeat` 非 nil 空切片不丢失；
- `audioReadFailed` 永不输出。

### 3.2 SQLite 与旧数据往返

- 旧库加载 → 保存 → 再加载逐字段等价；
- 空值 key、未知 `Extra`、嵌套对象、扫描断点记录不丢；
- SQLite 表结构、查询/分页行为、损坏恢复流程不变。

### 3.3 `present` / merge 契约

- 三方合并逐字段：base 是任务读取基线，next 是任务结果，cur 是当前库记录；
- 任务未改字段保留 cur（用户运行期间修改不丢）；任务改字段采用 next；任务删除字段不被 cur 复活；
- `Extra` 按顶层键三方合并，嵌套值整体替换且不与输入共享可变容器；
- 出现位仅在 base/next 不一致时跟随 next；显式空值 key、空切片形状保持；
- base 或 cur 为 nil 时采用 next 克隆。

### 3.4 并发与性能

- 文件写入继续走 `filetx`/仓储事务，覆盖前备份、失败回滚、并发路径锁/保存不产生半写记录；
- 性能基准：10 万级曲库扫描、Track 编解码/merge 微基准、`/api/library` 完整视图与 `skeleton=1` 首屏延迟不劣化。

## 4. 迁移步骤与兼容规则

1. **R2a（已完成）**：建立 `internal/model/codec`，先迁入三方合并 `MergeTrack`；`library.MergeTrackSave` 只保留薄兼容入口委托到 codec。该阶段不改 300 处 `model.Track{...}` 字面量。
2. **R2b（已完成）**：迁入 `TrackRecord`、`present` 出现位桥接、`Obj/FromObj`、`MarshalJSON`、合并所需的字段编解码，删除 `model/codec.go`；仓储 JSON/SQLite 边界统一调用 codec 的 `Obj/TrackFromObj` 并补充黄金/嵌套形状契约测试。`TrackRecord` 当前组合 `model.Track` 字段容器，字面量构造保持不变；物理字段分组在 R5 处理。
3. **R2c（已完成）**：状态 setter 不直接读写位域，出现位操作统一经 `model/presence_bridge.go`；`Track.Verify/Compare/Lossless` 提供统一 `Set*/Clear*` 并在 `jobs`/`scan` 收口直接赋值；`model` 根包旧 `codec.go` 已删除，`model.Track.Clone` 作为领域值深拷贝 helper 暂留到 R5 评估。
4. **R5（独立阶段）**：在 codec 和读模型稳定后，收窄 `library.Track` 核心字段，把上下文/派生状态按所有权分开；不一次性重写全部字面量，不无证据拆表。

兼容规则：

- 过渡期可在 `model` 保留临时 wrapper，但必须标注删除条件，且必须委托到唯一实现，不得复制第二套 codec/merge 逻辑；
- 新代码只通过 `codec` 持久化边界访问 `TrackRecord`/编解码；业务流程使用 `library.Track`/状态类型/读模型，不直接序列化持久化聚合。
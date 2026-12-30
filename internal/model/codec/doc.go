// Package codec 是 model 的持久化/旧记录编解码边界。
//
// 本包承接 TrackRecord 的 JSON/SQLite 形状、出现位、Obj/FromObj、MarshalJSON、
// Clone 与三方合并规则；依赖方向固定为 codec -> model（以及纯类型叶子包），
// model 不得反向依赖本包，scan/jobs/lyrics 等流程包也不得依赖本包。
//
// 当前已承接 TrackRecord、Obj/FromObj、MarshalJSON、出现位桥接与三方合并；
// model 根包不再保留旧 codec.go 入口。仓储读写边界统一经本包转换，物理字段
// 分组与状态拆分按 docs/TRACK_CODEC_CONTRACT.md 与 docs/REFACTORING.md 推进。
package codec

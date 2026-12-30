// Package codec 是 model 的持久化/旧记录编解码边界。
//
// 本包承接 TrackRecord 的 JSON/SQLite 形状、出现位、Obj/FromObj、MarshalJSON、
// Clone 与三方合并规则；依赖方向固定为 codec -> model（以及纯类型叶子包），
// model 不得反向依赖本包，scan/jobs/lyrics 等流程包也不得依赖本包。
//
// 当前迁移阶段先收口 Track 三方合并；TrackRecord/Obj/FromObj/present 的完整
// 迁移按 docs/TRACK_CODEC_CONTRACT.md 与 docs/REFACTORING.md 分步推进，过渡期
// 不为未迁移部分增加重复实现。
package codec

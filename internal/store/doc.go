// Package store 负责配置、曲库持久化、路径安全策略、操作审计与目录探测，
// 是进程内的状态与持久化模块化单体。
//
// # 职责与公开入口
//
//   - 配置：类型化配置快照、默认值、校验、补丁、保存与恢复。
//     公开入口：LoadConfig / LoadConfigSnapshot / SaveConfig / PatchConfig。
//   - 曲库仓储：JSON 与 SQLite 两种实现的整库读取、差集增量落盘与备份修复。
//     公开入口：Repo / OpenRepo / TxWrite。
//   - 路径边界：RootPolicy、安全路径拼接与根目录归属判断。
//     公开入口：RootPolicy / ResolveWalkRoot / 路径校验函数。
//   - 支撑设施：操作审计、目录可写/可读探测、会话与配置缓存、锁与写事务。
//     公开入口：AppendAudit / ProbeDir / TxWrite。
//
// # 文件族约定
//
// 本包暂不按行数拆子包，以文件前缀和测试前缀维持内部边界：
//
//	config*.go                配置类型、校验、补丁、保存、缓存与恢复
//	repo*.go / db.go / store_db.go / tracks_typed.go
//	                          JSON/SQLite 曲库仓储、迁移、查询与落盘
//	root_policy.go / safe_*.go / pathlock.go / authorized.go
//	                          路径边界、RootPolicy 与访问授权
//	audit.go                  操作审计 JSONL
//	dirprobe.go               目录可读/可写探测
//	cache.go / txwrite.go     缓存与写入事务
//	provider_keys.go          平台配置键常量
//	testing.go                仅测试辅助导出
//
// 跨族只调用对方的公开入口或本包明确注释的 helper，不直接依赖对方未导出的
// 内部状态；同族测试与跨族集成测试分文件维护。只有变更独立、公共接口自然、
// 测试可独立失败三条同时成立时，才把某一族拆为子包（如未来评估 repo/path）。
//
// # 允许依赖
//
// 仅依赖标准库、SQLite 驱动与第 0/1 层低层包：core、model、auditmeta、tagio、
// storage、atomicfs、filetx、fswalk、envkeys。禁止反向依赖 scan、jobs、
// library、media、provider、app、httpapi。
//
// # 公共不变量
//
//   - 配置和曲库记录中的 map 只出现在 JSON/持久化/配置兼容边界，内部业务
//     一律使用类型化结构；未知字段在读写转换中不得丢失。
//   - 所有落盘路径都必须经过 RootPolicy 或对应安全路径入口校验，不信任调用方
//     传入的裸路径；写入优先通过 TxWrite/原子改名，失败不得留下半成品。
//   - 曲库读写必须区分“不存在/损坏/读取失败”：损坏可留档，读取失败不能改名
//     覆盖；写事务失败后内存快照仍与磁盘一致。
//   - 配置读取失败不能被默认值静默吞掉；保存失败必须回滚内存与磁盘状态。
//   - 审计日志只追加，不记录请求体、Cookie、密码等敏感内容。
//
// # 明确不做什么
//
// 本包不编排业务任务、不决定扫描/整理/修复策略、不写 HTTP 响应、不持有任务
// 队列或监听器，也不因行数增长而拆包。需要跨模块协作时由上层通过本包公开
// 接口调用，状态变更以显式方法收口。
package store

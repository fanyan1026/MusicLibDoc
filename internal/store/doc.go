// Package store 负责配置、路径策略门面、操作审计、目录探测与曲库仓储门面，
// 是进程内的状态与持久化模块化单体。
//
// # 职责与公开入口
//
//   - 配置：类型化配置快照、默认值、校验、补丁、保存与恢复。
//     公开入口：LoadConfig / LoadConfigSnapshot / SaveConfig / PatchConfig。
//   - 曲库仓储：子包 internal/store/repo 实现 JSON/SQLite 整库读取、差集与
//     显式变更集落盘、迁移、分页检索、断点与备份修复；本包保留原有类型别名
//     与函数门面，配方依赖（曲库路径、日志、原子写、损坏留档命名）通过
//     repo.Hooks 注入。公开入口：Repo / OpenRepo / DbRead / DbChange /
//     TrackPage / TxWrite。
//   - 路径边界：子包 internal/store/path 实现 RootPolicy、安全路径拼接、根目录
//     归属判断与软链白名单；本包保留类型别名、常量与公开门面，并持有读取配置
//     快照的 RootPolicyForConfig / RootPolicyForRoots。公开入口：RootPolicy /
//     ResolveWalkRoot / 路径校验函数。
//   - 支撑设施：操作审计、目录可写/可读探测、会话与配置缓存、锁与写事务。
//     公开入口：AppendAudit / ProbeDir / TxWrite。
//
// # 文件族与子包
//
// 本包以文件前缀和测试前缀维持内部边界，并已把有独立接口与独立测试的
// 曲库仓储拆为子包 internal/store/repo，把路径策略拆为子包 internal/store/path：
//
//	config*.go                配置类型、校验、补丁、保存、缓存与恢复
//	repo_facade.go            曲库仓储类型别名、门面转发与 Hooks 注入
//	path_facade.go            路径策略类型别名、常量、门面与配置策略构造
//	pathlock.go / authorized.go
//	                          路径锁与配置目录访问授权
//	audit.go                  操作审计 JSONL
//	dirprobe.go               目录可读/可写探测
//	cache.go / txwrite.go     缓存与写入事务
//	provider_keys.go          平台配置键常量
//	testing.go                仅测试辅助导出
//
// internal/store/repo 负责曲库持久化，internal/store/path 负责路径边界与白名单；
// 子包不得反向 import store，对外层依赖只能通过 Hooks 或函数参数传入。跨族只
// 调用对方的公开入口，不直接依赖对方未导出的内部状态；config 与 authorized.go
// 暂不拆，等待独立依赖与测试节奏证据。
//
// # 允许依赖
//
// 仅依赖标准库、SQLite 驱动、第 0/1 层低层包（core、model、auditmeta、
// tagio、storage、atomicfs、filetx、fswalk、envkeys）与同层子包
// internal/store/repo、internal/store/path（后者仅依赖 core、atomicfs）。禁止反向依赖 scan、jobs、library、media、provider、
// app、httpapi。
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
// 队列或监听器。需要跨模块协作时由上层通过本包公开接口调用，状态变更以显式
// 方法收口；新增子包必须有独立模块边界、自然接口与独立测试证据。
package store

// Package repo 负责曲库持久化：类型化曲库快照的读取、差集/显式变更集落盘、
// JSON 回退与 SQLite 规范化存储、迁移、分页检索、扫描断点与坏行修复。
//
// 本包不持有配置、路径策略、HTTP 或任务队列；对宿主的依赖（当前曲库路径、
// 日志、原子写、损坏留档命名）通过 Hooks 注入。对外主要由 store 的门面
// （Repo / Change / DbRead / DbChange / TrackPage 等类型别名与函数）提供。
package repo

// Package jobruntime 提供后台任务运行时原语。
// 当前收口：具名互斥槽位与 fencing lease、TTL/排队租约、心跳集合、任务状态迁移表、
// 看门狗策略循环与持久化 JobState 状态载体（状态、进度、日志、摘要、事件等）。
// 待执行队列和 Task 接口由唯一消费方 jobs.Manager 持有，不在运行时包里保留泛型包装；
// 锁、任务闭包、取消上下文与槽位凭证仍由 jobs.Job 持有。
package jobruntime

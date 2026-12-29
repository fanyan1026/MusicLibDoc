// Package jobruntime 提供后台任务运行时原语。
// 当前收口：具名互斥槽位与 fencing lease、TTL/排队租约、心跳集合、任务状态
// 迁移表与看门狗策略循环；不持有持久化 Job 状态载体，也不依赖业务 DTO。
// 待执行队列、Task 接口与 jobs.Job 状态字段由唯一消费方 jobs.Manager/jobs 持有；
// 锁、任务闭包、取消上下文与槽位凭证仍由 jobs.Job 持有。
package jobruntime

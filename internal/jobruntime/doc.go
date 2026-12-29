// Package jobruntime 提供后台任务运行时原语。
// 当前收口：具名互斥槽位与 fencing lease、TTL/排队租约、心跳集合、任务状态迁移表
// 与看门狗策略循环。待执行队列和 Task 接口由唯一消费方 jobs.Manager 持有，
// 不在运行时包里保留泛型包装；持久化 Job 状态载体仍由 jobs 包承载，后续按阶段迁入。
package jobruntime

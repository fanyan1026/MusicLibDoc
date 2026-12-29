// Package jobruntime 提供后台任务运行时原语。
// 当前收口：具名互斥槽位与 fencing lease、TTL/排队租约、心跳集合、任务状态迁移表、
// 泛型等待队列、看门狗策略循环，以及不依赖具体任务类型的泛型 Task 调度边界。
// 持久化 Job 状态载体仍由 jobs 包承载，后续按阶段迁入，不在这里预建调度框架。
package jobruntime

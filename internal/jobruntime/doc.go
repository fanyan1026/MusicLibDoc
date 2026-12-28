// Package jobruntime 提供后台任务运行时原语。
// 当前收口：具名互斥槽位与 fencing lease、TTL/排队租约、心跳集合，以及任务状态取值与迁移表。
// 队列、Job 状态载体与看门狗仍由 jobs 包承载，后续按阶段迁入，不在这里预建框架。
package jobruntime

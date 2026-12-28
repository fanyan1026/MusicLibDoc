// Package jobruntime 提供后台任务运行时原语。
// 当前先收口具名互斥槽位与 fencing lease：同一槽位同一时间只允许一个持有者，
// 槽位释放必须携带获取时的 token，迟到的旧任务不能清掉后来者刚获得的槽位。
// 队列、状态机与看门狗仍由 jobs 包承载，后续按阶段迁入，不在这里预建框架。
package jobruntime

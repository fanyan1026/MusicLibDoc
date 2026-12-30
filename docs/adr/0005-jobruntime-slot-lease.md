# ADR 0005：后台任务槽位与租约契约

> 状态：已落地。本文只记录决策；当前实施状态、验证基线与逐文件例外以 [REFACTORING.md](../REFACTORING.md) 和 [MODULES.md](../MODULES.md) 为准。

## 背景

后台任务共有扫描、整理、修复、下载、无损检测、CUE 分轨/补标签、自动刮削与自动入库等任务族。历史上每个任务族维护自己的布尔忙标志和互斥变量，取消、重启或扫描槽位过期后可能出现旧持有者继续写入、重复启动同一任务，或释放了别人刚拿到的槽位。

## 决策

- `internal/jobruntime` 提供唯一互斥原语：`Slot` 分配带 fencing token 的 `Lease`，释放时必须同时匹配 owner 与 token；过期回收通过 `Revoke`/`ReclaimDue` 使旧 token 失效，迟到持有者不能再操作共享资源。
- 需要 TTL/排队的共享槽位使用 `NewTimedSlot`；长任务通过 `HeartbeatSet` 续租并在失联时触发回收。状态取值与合法迁移由 `State/CanTransition` 统一定义。
- 持久化 `Job` 状态由 `jobs.Job` 自身承载（状态、进度、阶段、日志、摘要、事件、起止时间等字段保持私有或经方法访问），锁、任务闭包、取消上下文与本次持有的 lease 列表也归 `jobs.Job`；`jobs.JobState` 仅保留为 `jobruntime.State` 的状态枚举别名。`jobruntime` 只保留与业务 DTO 无关的槽位、租约、状态迁移表与心跳原语，依赖层级为 0（仅标准库），不依赖 `model`。`ReleaseQueuedSlots` 按 token 幂等释放，不能按 owner 字符串误放新持有者。
- 待执行队列 `jobQueue` 与 `Task` 接口由唯一消费方 `jobs.Manager` 直接持有：`jobQueue` 只维护 `*Job` 顺序、快照、范围遍历与移除，锁仍由 `Manager.mu` 持有；`Task` 定义 `Run(*Job)`，`TaskFunc` 适配旧闭包，`jobruntime` 不反向依赖 `Job` 类型。`WatchdogPolicy` 留在 `jobruntime`，统一“按 tick 检查活跃任务是否空闲超时”的判定循环，`jobs.Manager` 只提供状态/活跃时间回调与僵尸处理动作；修复、下载、整理、歌区识别、扫描、监听增量扫描、全自动、专辑核对，以及元数据检索/匹配、CUE 分割补标签、无损检测、单曲歌词写入与阻塞占位任务均已由具名任务结构或运行结构体实现 `Run(*Job)` 并通过 `SubmitTask`/`submitTask` 提交；旧的 `Submit(Job, func)` 只保留为兼容入口；`Task` 接口与任务闭包仍由 `jobs` 包定义，`jobruntime` 不预建通用调度框架。任务窄接口：`jobs.TaskContext` 收口任务运行期的上下文、取消与进度/日志/摘要/事件上报，`*Job` 实现；`jobs.Scheduler` 收口任务提交入口，`*Manager` 实现，启动代码通过 `scheduleTask` 只依赖该接口。任务族核心逻辑应只依赖 `TaskContext`/`Scheduler`，`Task` 的 `Run(*Job)` 仅保留为调度器适配入口；当前阻塞占位任务与元数据检索/匹配/别名/版本查询的核心逻辑已按此收口，其余任务族在后续触达时逐步迁移，任务族仍留在 `jobs` 包，不因接口收口提前拆子包。新增任务族必须复用现有 `Slot/Lease` 与扫描槽位预留流程，不新增独立布尔忙标志。

## 约束

- `tools/check_structure.py` 与 `-race` 覆盖并发获取/过期/迟到释放；任务取消或扫描租约失效时，处理循环在每个可阻塞步骤之间检查 `scanSlotLeaseValid`。
- 同一资源只能由有效 lease 持有者写入；释放/续租必须校验 token，不能只比较 owner 或布尔状态。

## 后果

正面：取消、超时、重复点击和旧任务迟到收尾都不会误解锁新任务；槽位所有权有可验证凭证。

代价：任务启动需显式处理槽位获取失败与租约失效；任务族向 `Task` 迁移时必须保持现有 token/fencing 语义不变。
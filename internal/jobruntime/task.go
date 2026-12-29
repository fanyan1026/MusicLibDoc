package jobruntime

// Task 是调度器执行的最小单元：任务族实现 Run，调度、槽位、心跳、取消与
// 收尾仍由 jobs.Manager 统一负责。泛型参数让 jobruntime 不反向依赖 jobs.Job
// 或任何领域类型，测试也可用最小状态结构验证调度不变量。
type Task[T any] interface {
	Run(T)
}

// TaskFunc 把普通闭包适配成 Task，供旧调用点在迁移期继续使用。
type TaskFunc[T any] func(T)

func (f TaskFunc[T]) Run(t T) {
	if f != nil {
		f(t)
	}
}

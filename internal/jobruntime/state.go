package jobruntime

// State 是后台任务的生命周期状态。取值与历史持久化字段保持一致。
type State string

const (
	StateQueued     State = "queued"
	StateRunning    State = "running"
	StateCancelling State = "cancelling"
	StateDone       State = "done"
	StateError      State = "error"
	StateCancelled  State = "cancelled"
)

// Terminal 报告状态是否为终态；终态不可再迁移。
func (s State) Terminal() bool {
	return s == StateDone || s == StateError || s == StateCancelled
}

// CanTransition 是运行期唯一的状态迁移表。收尾的最终裁决（finalStatus）负责
// 在 running/cancelling 时按取消/异常落终态，但同样不得覆盖已落地的终态。
func CanTransition(from, to State) bool {
	switch from {
	case "", StateQueued:
		return to == StateRunning || to == StateDone || to == StateCancelled || to == StateError
	case StateRunning:
		return to == StateCancelling || to == StateDone || to == StateError || to == StateCancelled
	case StateCancelling:
		return to == StateDone || to == StateError || to == StateCancelled
	case StateDone, StateError, StateCancelled:
		return false
	default:
		// 兼容旧库/外部手工构造的未知状态：首次写入放行，后续仍按终态处理。
		return true
	}
}

package jobruntime

import "time"

// WatchdogPolicy 定义卡死任务的判定节奏。它是纯调度逻辑，不持有具体任务类型；
// 任务层通过回调提供状态、活跃时间与卡死处理，避免每个任务族各写一份 tick 循环。
type WatchdogPolicy struct {
	Tick      time.Duration
	IdleLimit time.Duration
}

// Run 阻塞运行直到 done 关闭或判定一次卡死后返回。
// 返回值表示是否因超时触发了 onIdle 回调。
func (p WatchdogPolicy) Run(done <-chan struct{}, isFinished func() bool, status func() string,
	idle func() time.Duration, onIdle func(time.Duration)) bool {
	if p.Tick <= 0 || p.IdleLimit <= 0 {
		return false
	}
	ticker := time.NewTicker(p.Tick)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return false
		case <-ticker.C:
			if isFinished != nil && isFinished() {
				return false
			}
			if status == nil || !activeStatus(status()) {
				continue
			}
			if idle == nil {
				continue
			}
			if d := idle(); d > p.IdleLimit {
				if onIdle != nil {
					onIdle(d)
				}
				return true
			}
		}
	}
}

func activeStatus(status string) bool {
	return status == string(StateRunning) || status == string(StateCancelling)
}

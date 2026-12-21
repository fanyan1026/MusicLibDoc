//go:build windows

package scan

import (
	"sync"

	"golang.org/x/sys/windows"
)

// lowerScanPriority 在 Windows 上把整个进程降到「低于正常」优先级。
// Linux 版按线程设 nice；Windows 的优先级类本来就是进程级的，一次设置即可
// 覆盖扫描、试听和 HTTP 线程。用户一边扫描一边操作界面/试听时，调度器会先
// 照顾浏览器和音频，鼠标不再被扫描线程抢到卡顿。
//
// 已经在低优先级/空闲优先级时不重复设置，避免反而把进程优先级提上去；
// 恢复用进入前的原值。嵌套任务用引用计数，和 Linux 版语义一致，内层结束
// 不会提前把外层扫描的降权恢复掉。
var (
	prioMu    sync.Mutex
	prioDepth int
	prioOld   uint32
	prioSet   bool
)

func lowerScanPriority(nice int) func() {
	if nice <= 0 {
		return func() {}
	}
	prioMu.Lock()
	if prioDepth == 0 {
		h := windows.CurrentProcess()
		old, err := windows.GetPriorityClass(h)
		if err != nil {
			prioMu.Unlock()
			return func() {}
		}
		if old == windows.BELOW_NORMAL_PRIORITY_CLASS || old == windows.IDLE_PRIORITY_CLASS {
			prioMu.Unlock()
			return func() {}
		}
		if err := windows.SetPriorityClass(h, windows.BELOW_NORMAL_PRIORITY_CLASS); err != nil {
			prioMu.Unlock()
			return func() {}
		}
		prioOld = old
		prioSet = true
	}
	prioDepth++
	prioMu.Unlock()

	return func() {
		prioMu.Lock()
		prioDepth--
		if prioDepth == 0 && prioSet {
			_ = windows.SetPriorityClass(windows.CurrentProcess(), prioOld)
			prioSet = false
		}
		prioMu.Unlock()
	}
}

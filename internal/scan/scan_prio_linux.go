//go:build linux

package scan

import (
	"fmt"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"golang.org/x/sys/unix"
)

// lowerScanPriority 把进程内所有线程的 nice 调高（数值越大优先级越低），
// 返回恢复函数。只降权、不提权，普通用户也能调；调不动就当没开，扫描照常进行。
//
// 为什么用 nice 而不是在代码里限速：内核调度器本来就知道别的进程在抢 CPU，
// nice 让它在忙时自动把我们排后面、空闲时照样给满核，比写死一个百分比更贴
// NAS 场景。
//
// 坑一：Linux 的 nice 是**每线程**属性，setpriority(PRIO_PROCESS, 0) 只改调用
// 线程，而 goroutine 会在任意线程上跑。实测只设一次时进程 10 个线程里只有
// 1 个真降了权，扫描线程一换就等于没降。所以这里逐线程设，再用低频巡检补上
// 扫描期间新长出来的线程（阻塞式文件 IO 会 spawn，新线程继承创建者的 nice）。
//
// 坑二：把 nice 从 10/15 调回 0 属于「提升优先级」，需要 CAP_SYS_NICE。应用以
// 非 root 的应用账号运行（fpk/cmd/main 用 setpriv 降权），恢复必然 EPERM。
// 因此恢复目标来自**进程启动后第一次降权前**记下的基线，并在确实没恢复时写一条
// WARN：否则进程会静默停在扫描档位直到重启，排查时看不到任何线索。
// 降权与巡检用引用计数配对，全自动里嵌套一次扫描时不会重复降权，也不会提前把
// 外层的降权恢复掉。
var (
	prioMu       sync.Mutex
	prioDepth    int
	prioBaseline int
	prioStop     chan struct{}
	prioDone     chan struct{}
)

func lowerScanPriority(nice int) func() {
	if nice <= 0 {
		return func() {}
	}
	prioMu.Lock()
	if prioDepth == 0 {
		base, err := currentNice()
		if err != nil || !setAllThreadsNice(nice) {
			prioMu.Unlock()
			return func() {}
		}
		prioBaseline = base
		stop := make(chan struct{})
		done := make(chan struct{})
		prioStop, prioDone = stop, done
		go func() {
			// keepThreadsNice 自己 defer close(done)，panic 时也会先关掉 done，
			// 这里的兜底只负责不让 panic 溢出到进程。
			defer store.RecoverLog("扫描线程降权", nil)
			keepThreadsNice(stop, done, nice)
		}()
	}
	// 已有降权在进行（嵌套任务）：沿用外层目标，只加引用计数。
	prioDepth++
	prioMu.Unlock()

	return func() {
		prioMu.Lock()
		prioDepth--
		if prioDepth > 0 {
			prioMu.Unlock()
			return
		}
		stop, done, baseline := prioStop, prioDone, prioBaseline
		prioStop, prioDone = nil, nil
		prioMu.Unlock()

		if stop != nil {
			close(stop)
			<-done
		}
		setAllThreadsNice(baseline)
		if cur, err := currentNice(); err == nil && cur != baseline {
			logFallback("WARN", fmt.Sprintf(
				"扫描优先级未能恢复（当前 nice %d，启动基线 %d）：降权后提权需要 root；进程会保持低优先级直到重启",
				cur, baseline))
		}
	}
}

// Linux 原始 getpriority 系统调用返回 20-nice，而不是 nice 本身；x/sys/unix
// 直接透传系统调用结果，不能把它当成 nice 值再传给 setpriority，否则基线 0
// 会被当成 nice 20（内核截到 19），结束扫描后反而把进程降到最低优先级。
const linuxNiceOffset = 20

func niceFromKernelPriority(raw int) int { return linuxNiceOffset - raw }

func currentNice() (int, error) {
	raw, err := unix.Getpriority(unix.PRIO_PROCESS, 0)
	if err != nil {
		return 0, err
	}
	return niceFromKernelPriority(raw), nil
}

// keepThreadsNice 每秒巡检一次，把扫描期间新长出来的线程也压到目标 nice。
func keepThreadsNice(stop <-chan struct{}, done chan<- struct{}, nice int) {
	defer close(done)
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			setAllThreadsNice(nice)
		}
	}
}

// setAllThreadsNice 把进程内每个线程的 nice 设成目标值，返回是否至少改成功一个。
// 线程随时可能退出，读不到就跳过，不算失败。
func setAllThreadsNice(nice int) bool {
	tasks, err := os.ReadDir("/proc/self/task")
	if err != nil {
		return false
	}
	ok := false
	for _, e := range tasks {
		tid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if err := unix.Setpriority(unix.PRIO_PROCESS, tid, nice); err == nil {
			ok = true
		}
	}
	return ok
}

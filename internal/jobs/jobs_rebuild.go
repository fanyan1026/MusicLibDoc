package jobs

// 重建任务：库结构整体变过（手动把专辑搬走、改名）之后，把派生数据一次全部重来。
//
// 顺序不能乱：
//  1. 清空入库账本 —— 旧记录里的 dst 全是已经不存在的路径；
//  2. 作废体检缓存 —— 旧结论也是按旧路径算的；
//  3. 扫描 —— 按磁盘现状重建曲库；
//  4. 体检 —— 等扫描结束后再跑，否则算 Expected 时读的还是旧路径。
//
// 前两步不可回滚（账本清掉就找不回来），所以只在「扫描槽位已经抢到手」之后
// 才做，见 StartScanWithHook 的说明：先确保扫描真的能起来，再动账本。
// 扫描结束后在本进程内接着起体检，不靠前端串联：页面关掉也不会停在半路。

import (
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
)

// RebuildReport 是重建前两步的结果，供接口回显「清掉了多少」。
type RebuildReport struct {
	LedgerCleared int `json:"ledger_cleared"`
	// LedgerError 非空表示账本没真正落盘（内存已清空，重启后旧记录会回来），
	// 必须原样告诉用户，不能只显示「已清空 N 条」。
	LedgerError string `json:"ledger_error,omitempty"`
	// Deferred 表示账本/体检缓存改为「扫描成功后」清空，本次响应里的
	// LedgerCleared 恒为 0；扫描失败或被取消时旧数据会原样保留。
	Deferred bool `json:"deferred,omitempty"`
}

// StartRebuild 清账本 + 作废体检 + 起扫描，扫描成功结束后自动接体检。
// 返回扫描任务（进度条盯的就是它）；nil 表示已有扫描或重任务在占槽位，
// 此时账本与体检缓存都没有被动过。
func StartRebuild(prevDB core.Obj, full bool, bi string) (*Job, RebuildReport) {
	rep := RebuildReport{Deferred: true}
	// 清账本/作废体检必须等扫描真正成功：原先在 Submit 之前同步清空，
	// 一旦扫描因目录不可访问失败或被取消，曲库没动，账本与体检结论却已经
	// 永久没了。清空动作挪到 followRebuild 的 done 分支。
	j := StartScanWithHook(prevDB, full, "重建曲库", bi, nil)
	if j == nil {
		rep.Deferred = false
		return nil, rep
	}
	j.AddSummary("ledger_deferred", true)
	go followRebuild(j)
	return j, rep
}

// followRebuild 等扫描正常结束，再起一次体检。
// 扫描失败或被取消就停在这里：曲库可能是半截的，这时候体检只会产出更多垃圾结论。
func followRebuild(scan *Job) {
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	deadline := time.Now().Add(6 * time.Hour)
	// 只建一枚长定时器。原先在 select 里写 time.After，每轮 500ms 都会新建
	// 一枚最长 6 小时的 timer，旧版 Go 要等它真正触发才回收，一轮长扫描下来
	// 能堆上千枚。
	deadlineTimer := time.NewTimer(time.Until(deadline))
	defer deadlineTimer.Stop()
	for {
		select {
		case <-tick.C:
		case <-deadlineTimer.C:
			return
		}
		switch core.Str(scan.Snapshot()["status"]) {
		case "done":
			// 扫描已经成功，此时才真正清账本与体检缓存。
			if led, err := intake.Default(); err == nil && led != nil {
				if n, cerr := led.Clear(); cerr != nil {
					scan.Logf("ERROR", "重建清空入库账本落盘失败："+cerr.Error())
					scan.AddSummary("ledger_warning", cerr.Error())
				} else {
					scan.AddSummary("ledger_cleared", n)
				}
			} else if err != nil {
				scan.Logf("ERROR", "重建时入库账本不可用："+err.Error())
				scan.AddSummary("ledger_warning", "入库账本不可用："+err.Error())
			}
			ResetPathDrift()
			// 扫描刚结束时它持有的扫描槽位可能还没放开（清理在任务收尾里做），
			// 这时 StartPathCheck 会直接返回 nil。这里重试几轮，别把体检丢了。
			// 最多等 10 分钟：扫描收尾、可能紧跟的增量扫描都在这段时间里让出槽位。
			// 用指数退避（0.5s 起，5s 封顶）而非 500ms 忙轮询：槽位被排队任务
			// 占住时 1200 次空转既浪费 CPU，也把日志刷满。
			deadline := time.Now().Add(10 * time.Minute)
			wait := 500 * time.Millisecond
			first := true
			for time.Now().Before(deadline) {
				if StartPathCheck() != nil {
					return
				}
				if first {
					scan.Logf("INFO", "重建后扫描槽位仍被占用，路径体检改为指数退避重试（最多 10 分钟）")
					first = false
				}
				time.Sleep(wait)
				if wait < 5*time.Second {
					wait *= 2
				}
			}
			// 不能静默放弃：重建后没跑体检，路径漂移结论还停在旧库上，
			// 用户只会看到「重建完成」。把原因写进任务日志与 summary，
			// 前端能显示「体检未启动」，也给出可手动补跑的操作。
			msg := "重建后路径体检未能启动：扫描结束后 10 分钟内扫描槽位一直未释放（可能有排队中的扫描/全自动任务）。体检缓存已作废，可稍后在「路径体检」里手动跑一次。"
			scan.Logf("WARN", msg)
			scan.AddSummary("checkup_start_failed", msg)
			return
		case "error", "cancelled":
			return
		}
	}
}

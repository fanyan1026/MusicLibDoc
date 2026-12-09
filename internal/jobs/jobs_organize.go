package jobs

// 整理入库任务：规划 → 逐个落位 → 记账。
//
// 与扫描/全自动共用 ScanJobBusy：整理期间 watcher 的增量扫描抢不到槽位，
// 不会把「目录刚建、文件刚复制一半」的中间态扫进库；整理结束释放槽位后，
// watcher 的防抖重试自然会把落位目录扫进来，交给后面的刮削。

import (
	"fmt"
	"os"
	"strings"
	"sync/atomic"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// organizeExecuteLimit 一次任务最多落位多少首（与预览上限一致）。
const organizeExecuteLimit = 500

// StartOrganize 启动一次整理入库。override 是调用方带来的整理配置快照
// （用户改了表单但没点保存），为空则用已保存配置。返回 nil 表示已有重任务在跑。
func StartOrganize(deleteSource bool, title string, override core.Obj) *Job {
	if !ScanJobBusy.CompareAndSwap(false, true) {
		return nil
	}
	j := NewJob(core.OrDefault(title, "整理入库"), "organize")
	j.HoldsScanSlot.Store(true)
	return Default.Submit(j, func(j *Job) {
		var slotReleased atomic.Bool
		releaseSlot := func() {
			if slotReleased.CompareAndSwap(false, true) {
				j.ReleaseQueuedSlots()
			}
		}
		defer releaseSlot()

		cfg, doneCfg := jobConfig(j)
		defer doneCfg()
		if len(override) > 0 {
			// 复制一份再合并：cfg 里的嵌套对象与全局配置共享，直接改会污染下一次读配置。
			base := core.Obj{}
			if cur, ok := cfg["organize"].(core.Obj); ok {
				for k, v := range cur {
					base[k] = v
				}
			}
			cfg["organize"] = store.MergeObj(base, override)
		}

		root := ""
		if org, ok := cfg["organize"].(core.Obj); ok {
			root = strings.TrimSpace(core.Str(org["root"]))
		}

		res, err := organize.Collect(cfg, organizeExecuteLimit)
		if err != nil {
			j.SetStage("失败", err.Error())
			j.SetSummary(core.Obj{"error": err.Error()})
			j.Logf("error", err.Error())
			j.SetStatus("error")
			return
		}
		for _, w := range res.Warnings {
			j.Logf("warn", w)
		}
		if len(res.Items) == 0 {
			j.SetStage("完成", "待整理目录里没有音频文件")
			j.SetSummary(core.Obj{"total": 0})
			j.SetStatus("done")
			return
		}

		// 账本不可用时绝不落位：落位完却没记账，这批文件既失去「整理独占」
		// 保护（自动刮削/改名会把整理好的目录冲掉），用户也无法撤销。
		// 数据目录偶发不可读时先重试一次，仍然失败就中止任务。
		led, ledErr := intake.Default()
		if ledErr != nil {
			led, ledErr = intake.Default()
		}
		if ledErr != nil {
			msg := "入库账本不可用，为避免落位后无法撤销，本次未搬动任何文件：" + ledErr.Error()
			j.Logf("error", msg)
			j.SetStage("失败", msg)
			j.SetSummary(core.Obj{"error": msg, "placed": 0, "failed": 0})
			j.SetStatus("error")
			return
		}

		j.SetTotal(len(res.Items))
		j.SetStage("整理", fmt.Sprintf("共 %d 首（待整理目录共 %d 首）", len(res.Items), res.Total))

		sum := organize.Summary{}
		details := make([]core.Obj, 0, 200)
		processed, truncated := 0, 0
		cancelled := false
		for i, it := range res.Items {
			if j.Cancelled() {
				j.Logf("warn", "整理已取消，剩余文件未处理")
				cancelled = true
				break
			}
			processed++
			j.Tick(i+1, organize.BaseName(it.Src))
			// 源大小要在执行前取：落位成功且删源后，源已经不在了。
			srcSize := int64(0)
			if st, err := os.Stat(it.Src); err == nil {
				srcSize = st.Size()
			}
			out := organize.ExecuteItem(it, organize.ExecOptions{DeleteSource: deleteSource, Root: root})
			sum.Count(out)
			if out.Note != "" {
				j.Logf("warn", fmt.Sprintf("%s：%s", organize.BaseName(it.Src), out.Note))
			}
			if out.Status == organize.ExecPlaced {
				if _, err := led.Add(intake.Entry{
					Source:   intake.SourceInbox,
					Src:      it.Src,
					Dst:      it.Dst,
					Size:     srcSize,
					Status:   intake.StatusPlaced,
					JobID:    j.ID,
					Sidecars: out.Sidecars,
				}); err != nil {
					j.Logf("warn", "入库记账失败："+err.Error())
				}
			}
			if len(details) < 200 {
				details = append(details, core.Obj{
					"src":    it.Src,
					"dst":    it.Dst,
					"status": out.Status,
					"note":   out.Note,
				})
			} else {
				truncated++
			}
		}

		summary := core.Obj{
			"placed": sum.Placed, "skipped": sum.Skipped,
			"failed": sum.Failed, "unknown": sum.Unknown,
			"items": details, "total": len(res.Items),
			"details_truncated": truncated, "processed": processed,
		}
		if cancelled {
			left := len(res.Items) - processed
			summary["cancelled"] = true
			summary["unprocessed"] = left
			j.SetSummary(summary)
			j.SetStage("已取消", fmt.Sprintf("已处理 %d 首，剩余 %d 首未动；落位 %d，跳过 %d，失败 %d，待确认 %d",
				processed, left, sum.Placed, sum.Skipped, sum.Failed, sum.Unknown))
			j.SetStatus("cancelled")
			return
		}
		j.SetSummary(summary)
		j.SetStage("完成", fmt.Sprintf("落位 %d 首，跳过 %d，失败 %d，待确认 %d",
			sum.Placed, sum.Skipped, sum.Failed, sum.Unknown))
		// 部分失败也是正常结束：失败项在库里没有半成品，重跑一次即可重试。
		j.SetStatus("done")
	})
}

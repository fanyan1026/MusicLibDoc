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
		inbox := ""
		if org, ok := cfg["organize"].(core.Obj); ok {
			root = strings.TrimSpace(core.Str(org["root"]))
			inbox = strings.TrimSpace(core.Str(org["inbox"]))
		}

		// 搬动任何文件之前只检查「待整理目录可读 + 目标根可写」这一次，
		// 失败直接中止并给可执行的授权提示；子目录的写入错误在落位时逐项捕获。
		abort := func(msg, code string, params core.Obj) {
			j.SetStageC("失败", msg, code, params)
			j.SetSummary(core.Obj{"error": msg, "placed": 0, "failed": 0})
			j.LogP("error", msg, code, params)
			j.SetStatus("error")
		}
		if inbox != "" {
			// deleteSource 时要逐项删源文件，源目录必须可写；否则会跑到落位
			// 阶段才逐项失败，用户看到的是一堆「无法删除源文件」而不是一条预检提示。
			if err := store.CheckDirAccess(inbox, deleteSource); err != nil {
				detail := store.DescribeFSAccessError(err, inbox, deleteSource)
				abort("待整理目录不可读取或不可写入，本次未搬动任何文件："+detail,
					"organize_inbox_inaccessible", core.Obj{"dir": inbox, "detail": detail})
				return
			}
		}
		if root != "" {
			// 目标根必须已存在：不自动创建。若存储池未挂载、但 /vol2 之类的父目录
			// 还在，MkdirAll 会把目录建到系统盘上，文件会落到用户找不到的位置。
			if _, statErr := os.Stat(root); os.IsNotExist(statErr) {
				abort("目标音乐库目录不存在，本次未搬动任何文件。请先在飞牛文件管理里创建该目录（或确认存储池已挂载）后再试："+root,
					"organize_root_missing", core.Obj{"dir": root})
				return
			} else if err := store.CheckDirAccess(root, true); err != nil {
				detail := store.DescribeFSAccessError(err, root, true)
				abort("目标音乐库目录不可写入，本次未搬动任何文件："+detail,
					"organize_root_unwritable", core.Obj{"dir": root, "detail": detail})
				return
			}
		}

		res, err := organize.Collect(cfg, organizeExecuteLimit)
		if err != nil {
			// 与上面的目录预检一致：把待整理目录结构化带出去，英文界面
			// 不会只剩「读取失败」而不知道是哪个目录。
			params := core.Obj{"dir": inbox, "detail": err.Error()}
			j.SetStageC("失败", err.Error(), "organize_collect_failed", params)
			j.SetSummary(core.Obj{"error": err.Error()})
			j.LogP("error", err.Error(), "organize_collect_failed", params)
			j.SetStatus("error")
			return
		}
		for _, w := range res.Warnings {
			j.LogP("warn", w, "organize_warning", core.Obj{"detail": w})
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
			j.LogP("error", msg, "organize_ledger_unavailable", core.Obj{"detail": ledErr.Error()})
			j.SetStageC("失败", msg, "organize_ledger_unavailable", core.Obj{"detail": ledErr.Error()})
			j.SetSummary(core.Obj{"error": msg, "placed": 0, "failed": 0})
			j.SetStatus("error")
			return
		}

		j.SetTotal(len(res.Items))
		j.SetStageC("整理", fmt.Sprintf("Total %d 首（待整理目录Total %d 首）", len(res.Items), res.Total), "organize_start", core.Obj{"n": len(res.Items), "total": res.Total})

		sum := organize.Summary{}
		details := make([]core.Obj, 0, 200)
		processed, truncated := 0, 0
		cancelled := false
		for i, it := range res.Items {
			if j.Cancelled() {
				j.LogC("warn", "整理已取消，剩余文件未处理", "organize_cancelled")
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
				p := core.Obj{"name": organize.BaseName(it.Src), "note": out.Note}
				if len(out.Notes) > 0 {
					parts := make([]core.Obj, 0, len(out.Notes))
					for _, n := range out.Notes {
						part := core.Obj{"text": n.Text, "note_code": n.Code}
						for k, v := range n.Params {
							part[k] = v
						}
						parts = append(parts, part)
					}
					p["note_parts"] = parts
				}
				j.LogP("warn", fmt.Sprintf("%s：%s", organize.BaseName(it.Src), out.Note), "organize_item_note", p)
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
					j.LogP("warn", "入库记账失败："+err.Error(), "organize_intake_log_failed", core.Obj{"name": organize.BaseName(it.Src), "detail": err.Error()})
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
			j.SetStageC("已取消", fmt.Sprintf("已处理 %d 首，剩余 %d 首未动；落位 %d，跳过 %d，失败 %d，待确认 %d",
				processed, left, sum.Placed, sum.Skipped, sum.Failed, sum.Unknown), "organize_cancelled", core.Obj{"n": processed, "left": left, "placed": sum.Placed, "skipped": sum.Skipped, "failed": sum.Failed, "unknown": sum.Unknown})
			j.SetStatus("cancelled")
			return
		}
		j.SetSummary(summary)
		j.SetStageC("完成", fmt.Sprintf("落位 %d 首，跳过 %d，失败 %d，待确认 %d",
			sum.Placed, sum.Skipped, sum.Failed, sum.Unknown), "organize_done", core.Obj{"placed": sum.Placed, "skipped": sum.Skipped, "failed": sum.Failed, "unknown": sum.Unknown})
		// 部分失败也是正常结束：失败项在库里没有半成品，重跑一次即可重试。
		j.SetStatus("done")
	})
}

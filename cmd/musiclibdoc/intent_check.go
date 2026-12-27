package main

// 启动时的意图日志核对：读曲库只为对照，不改曲库。

import (
	"fmt"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/intent"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// logUnfinishedIntents 把上次没走完的跨介质写入列进启动日志。
//
// 「文件已搬、账本没写」这类窗口在进程被强杀时会留下一条只有 begin 的意图。
// 核对分两步：先拿入库账本对照——账本状态已经能证明那次走完了（落位/改路径看
// 目标是否仍被可操作记录跟踪，撤销看是否已有对应的 reverted 记录；只是收尾
// 那一行没写成功），补一条 done 就收口；剩下的才 stat 目标文件并如实说明现状，
// 由用户去「最近入库」页决定撤不撤销。账本只读；自动补写账本或索引需要反向
// 调用索引接口，误改风险大于收益，刻意不做。
func logUnfinishedIntents() {
	left, err := intent.Reconcile()
	if err != nil {
		store.Logf("WARN", "核对未完成的写库意图失败: "+err.Error())
		return
	}
	var led *intake.Ledger
	if l, lerr := intake.Default(); lerr != nil {
		store.Logf("INFO", "入库账本不可用，跳过意图与账本对账: "+lerr.Error())
	} else {
		led = l
	}
	for _, it := range left {
		if led != nil && settledInLedger(led, it) {
			store.Logf("INFO", "上次未收尾的"+intentKindText(it.Kind)+"其实已完成（账本已有对应记录）："+it.Dst)
			if merr := intent.SettleDone(&it.Entry, "账本已有对应记录，核对时确认已完成"); merr != nil {
				store.Logf("WARN", "收尾意图日志失败: "+merr.Error())
			}
			continue
		}
		store.Logf("WARN", unfinishedIntentText(it))
	}
	if err := intent.Compact(); err != nil {
		store.Logf("WARN", "收敛意图日志失败: "+err.Error())
	}
}

// settledInLedger 判断这次未收尾的意图其实已经写成——文件与账本都落了定。
//
//   - 入库落位 / 改路径：账本里该目标仍被一条可撤销/改路径的记录占着（已落位、
//     已扫描收录或已确认落位的崩溃恢复）。改路径成功后账本的 Dst 会搬到新路径、
//     状态原样保留（可能已经从 placed 变成 scanned），所以不能只认 StatusPlaced。
//   - 撤销入库：文件搬回了原 Src，账本那条记录已变成 reverted（Dst 仍是撤销前的
//     库内路径）。意图记的是「旧库内路径 → 退回的源路径」，要反着对上那条记录。
func settledInLedger(led *intake.Ledger, it intent.Leftover) bool {
	if it.Dst == "" {
		return false
	}
	if it.Kind == intent.KindIntakeRevert {
		return revertedInLedger(led, it)
	}
	rec, ok := led.FindByDst(it.Dst)
	return ok && intake.IsPathActionable(rec)
}

// revertedInLedger 判断撤销是否已经落定：账本里有一条 reverted 记录，Src 正好是
// 意图的 Dst（退回的源路径），Dst 是意图的 Src（撤销前的库内路径），且撤销时间
// 不早于这条意图（避免被更早一次同源同目标的撤销记录顶包）。
func revertedInLedger(led *intake.Ledger, it intent.Leftover) bool {
	if it.Src == "" {
		return false
	}
	for _, rec := range led.List(0, "", intake.StatusReverted) {
		if intake.SourceKey(rec.Src) != intake.SourceKey(it.Dst) || intake.SourceKey(rec.Dst) != intake.SourceKey(it.Src) {
			continue
		}
		if rec.At >= it.At {
			return true
		}
	}
	return false
}

// unfinishedIntentText 用人话说明这次没走完的操作停在哪。
func unfinishedIntentText(it intent.Leftover) string {
	what := "目标文件"
	if it.Kind == intent.KindIntakeRevert {
		// 撤销的 Dst 是退回的原位置，不是库内目标：措辞跟着换，免得看日志的人找错文件。
		what = "原位置文件"
	}
	state := what + "还不存在，可能没搬成"
	if it.DstExists {
		state = what + "已存在，可能只差账本"
	}
	return fmt.Sprintf("上次有未完成的%s：%s → %s（%s，记录于 %s）；请到「最近入库」核对后再操作",
		intentKindText(it.Kind), it.Src, it.Dst, state,
		time.Unix(it.At, 0).Format("2006-01-02 15:04:05"))
}

// intentKindText 给日志用人话说明这次操作是什么。
func intentKindText(k intent.Kind) string {
	switch k {
	case intent.KindOrganize:
		return "入库落位"
	case intent.KindIntakeMove:
		return "改路径"
	case intent.KindIntakeRevert:
		return "撤销入库"
	}
	return string(k)
}

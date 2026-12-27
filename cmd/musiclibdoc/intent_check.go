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
// 核对分两步：先拿入库账本对照——目标在账本里已是 placed 说明那次其实走完了
// （只是收尾那一行没写成功），补一条 done 就收口；剩下的才 stat 目标文件并
// 如实说明现状，由用户去「最近入库」页决定撤不撤销。账本只读；自动补写账本或
// 索引需要反向调用索引接口，误改风险大于收益，刻意不做。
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
		if led != nil && settledInLedger(led, it.Dst) {
			store.Logf("INFO", "上次未收尾的"+intentKindText(it.Kind)+"其实已完成（账本已有该目标）："+it.Dst)
			if merr := intent.SettleDone(&it.Entry, "账本已有该目标记录，核对时确认已完成"); merr != nil {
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

// settledInLedger 判断账本里这个目标已经是「已落位」——文件与账本都写成了。
// 改路径成功后账本里的 Dst 也会搬到新路径，所以这一类同样能被认出来。
func settledInLedger(led *intake.Ledger, dst string) bool {
	if dst == "" {
		return false
	}
	rec, ok := led.FindByDst(dst)
	return ok && rec.Status == intake.StatusPlaced
}

// unfinishedIntentText 用人话说明这次没走完的操作停在哪。
func unfinishedIntentText(it intent.Leftover) string {
	state := "目标文件还不存在，可能没搬成"
	if it.DstExists {
		state = "目标文件已存在，可能只差账本"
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

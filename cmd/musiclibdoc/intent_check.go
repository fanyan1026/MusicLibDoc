package main

// 启动时的意图日志核对：只读、只记日志，不改曲库。

import (
	"fmt"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/intent"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// logUnfinishedIntents 把上次没走完的跨介质写入列进启动日志。
//
// 「文件已搬、账本没写」这类窗口在进程被强杀时会留下一条只有 begin 的意图；
// 这里只 stat 目标文件并如实说明现状，由用户去「最近入库」页决定撤不撤销。
// 自动补写账本/索引需要反向调用索引接口，误改风险大于收益，刻意不做。
func logUnfinishedIntents() {
	left, err := intent.Reconcile()
	if err != nil {
		store.Logf("WARN", "核对未完成的写库意图失败: "+err.Error())
		return
	}
	for _, it := range left {
		state := "目标文件还不存在，可能没搬成"
		if it.DstExists {
			state = "目标文件已存在，可能只差账本"
		}
		store.Logf("WARN", fmt.Sprintf(
			"上次有未完成的%s：%s → %s（%s，记录于 %s）；请到「最近入库」核对后再操作",
			intentKindText(it.Kind), it.Src, it.Dst, state,
			time.Unix(it.At, 0).Format("2006-01-02 15:04:05")))
	}
	if err := intent.Compact(); err != nil {
		store.Logf("WARN", "收敛意图日志失败: "+err.Error())
	}
}

// intentKindText 给日志用人话说明这次操作是什么。
func intentKindText(k intent.Kind) string {
	switch k {
	case intent.KindOrganize:
		return "入库落位"
	case intent.KindIntakeMove:
		return "改路径"
	}
	return string(k)
}

package app

// 跨介质多步写入（落位 / 改路径）的意图记账：只写日志，不改曲库。
//
// 文件、随行文件、入库账本、曲库索引是几次各自原子的写入，中间没有事务；
// 进程正好停在中间时，重启后没人知道当时点了什么。这两个小钩子在动文件之前
// 记一条 begin、链路走完再记 done/failed，启动核对就能把没走完的那次指出来。

import "github.com/fanyan1026/MusicLibDoc/internal/intent"

// intentTicket 在动文件之前记一条「开始」。日志不可用（数据目录只读、磁盘满）
// 时返回 nil，主流程照常：记账失败不能变成落位失败。
func intentTicket(kind intent.Kind, src, dst string) *intent.Entry {
	j, err := intent.Default()
	if err != nil {
		return nil
	}
	e, err := j.Begin(kind, src, dst)
	if err != nil {
		return nil
	}
	return e
}

// intentSettle 给意图收尾：done 表示文件与账本都已经落定，否则 note 记下卡在
// 哪一步，留给启动核对时看。记账失败只影响这条日志，不影响已经发生的结果。
func intentSettle(e *intent.Entry, done bool, note string) {
	if e == nil {
		return
	}
	j, err := intent.Default()
	if err != nil {
		return
	}
	stage := intent.StageFailed
	if done {
		stage = intent.StageDone
	}
	_ = j.Mark(e, stage, note)
}

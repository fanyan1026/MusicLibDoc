package scan

import (
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/trackstate"
)

// 本文件只负责把人工标记与核对结论应用到扫描内部的 typed 曲目上。
// 全链路只使用 model.Track，不再做 raw map 与 typed 记录之间的往返转换。
//
// applyVerdictFn/applyCompareFn 默认直连本包实现，仅保留为同包测试夹具，
// 生产入口不再需要注入任何函数钩子。

var (
	applyVerdictFn = trackstate.ApplyVerdict
	applyCompareFn = trackstate.ApplyCompare
)

// applyManualTrack 把旧记录上的人工标记应用到本次曲目上。
func applyManualTrack(track model.Track, old model.Track, hasOld bool) model.Track {
	var recManual, oldManual *model.Manual
	if manualOf != nil {
		recManual = manualOf(track)
		if hasOld {
			oldManual = manualOf(old)
		}
	}
	return *trackstate.ApplyManual(&track, oldManual, recManual)
}

// applyManualSelf 把曲目自身已有的人工标记重新应用一次。
// 绝大多数曲目没有 manual 字段，先看记录状态避免无意义的重复应用。
func applyManualSelf(rec *model.Track) {
	if rec == nil || rec.ManualState == nil || rec.ManualState.Empty() || manualOf == nil {
		return
	}
	manual := manualOf(*rec)
	if manual == nil {
		return
	}
	trackstate.ApplyManual(rec, manual, nil)
}

func applyVerdict(rec *model.Track, rules string) {
	if rec == nil || applyVerdictFn == nil {
		return
	}
	applyVerdictFn(rec, rules)
}

func applyCompare(rec *model.Track, rules string) {
	if rec == nil || applyCompareFn == nil {
		return
	}
	applyCompareFn(rec, rules)
}

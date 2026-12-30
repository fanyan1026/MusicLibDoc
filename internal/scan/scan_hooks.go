package scan

import "github.com/fanyan1026/MusicLibDoc/internal/model"

// 本文件只负责把包级 typed 钩子应用到扫描内部的 typed 曲目上。
// 全链路只使用 model.Track，不再做 raw map 与 typed 记录之间的往返转换。

// applyManualTrack 把旧记录上的人工标记应用到本次曲目上。
func applyManualTrack(track model.Track, old model.Track, hasOld bool) model.Track {
	if ApplyManual == nil {
		return track
	}
	var recManual, oldManual *model.Manual
	if ManualOf != nil {
		recManual = ManualOf(track)
		if hasOld {
			oldManual = ManualOf(old)
		}
	}
	return ApplyManual(track, oldManual, recManual)
}

// applyManualSelf 把曲目自身已有的人工标记重新应用一次。
// 绝大多数曲目没有 manual 字段，先看 Extra 键避免无意义的钩子调用。
func applyManualSelf(rec *model.Track) {
	if rec == nil || ApplyManual == nil || ManualOf == nil {
		return
	}
	if m, ok := rec.Extra["manual"].(map[string]any); !ok || len(m) == 0 {
		return
	}
	manual := ManualOf(*rec)
	if manual == nil {
		return
	}
	if out := ApplyManual(*rec, manual, nil); out.Path != "" || out.ID != "" {
		*rec = out
	}
}

func applyVerdict(rec *model.Track, rules string) {
	if rec == nil || ApplyVerdict == nil {
		return
	}
	ApplyVerdict(rec, rules)
}

func applyCompare(rec *model.Track, rules string) {
	if rec == nil || ApplyCompare == nil {
		return
	}
	ApplyCompare(rec, rules)
}

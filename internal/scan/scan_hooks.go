package scan

import "github.com/fanyan1026/MusicLibDoc/internal/model"

// 本文件只负责 scan 内部 raw 热路径与包级 typed 钩子之间的适配。
// 对外钩子统一收发 model.Track / model.Manual，内部不把 raw map 暴露到钩子签名里。

// replaceRawRecord 把 typed 钩子的结果整条写回调用方持有的 raw map。
func replaceRawRecord(dst, src map[string]any) {
	for k := range dst {
		delete(dst, k)
	}
	for k, v := range src {
		dst[k] = v
	}
}

func manualOfRawRecord(rec map[string]any) *model.Manual {
	if rec == nil || ManualOf == nil {
		return nil
	}
	return ManualOf(model.TrackFromObj(rec))
}

// applyManualTrack 把 old 上的人工标记应用到 typed 曲目上。
func applyManualTrack(track model.Track, old map[string]any) model.Track {
	if ApplyManual == nil {
		return track
	}
	var recManual *model.Manual
	if ManualOf != nil {
		recManual = ManualOf(track)
	}
	return ApplyManual(track, manualOfRawRecord(old), recManual)
}

// applyManualSelfRaw 把曲目自身已有的人工标记重新压回 raw 记录。
// 绝大多数曲目没有 manual 字段，先看 raw 键避免无意义的整条转换。
func applyManualSelfRaw(rec map[string]any) {
	if rec == nil || ApplyManual == nil || ManualOf == nil {
		return
	}
	if m, ok := rec["manual"].(map[string]any); !ok || len(m) == 0 {
		return
	}
	track := model.TrackFromObj(rec)
	manual := ManualOf(track)
	if manual == nil {
		return
	}
	track = ApplyManual(track, manual, nil)
	replaceRawRecord(rec, track.Obj())
}

func applyVerdictRaw(rec map[string]any, rules string) {
	if rec == nil || ApplyVerdict == nil {
		return
	}
	track := model.TrackFromObj(rec)
	ApplyVerdict(track, rules)
	replaceRawRecord(rec, track.Obj())
}

func applyCompareRaw(rec map[string]any, rules string) {
	if rec == nil || ApplyCompare == nil {
		return
	}
	track := model.TrackFromObj(rec)
	ApplyCompare(track, rules)
	replaceRawRecord(rec, track.Obj())
}

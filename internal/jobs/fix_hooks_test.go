package jobs

import (
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// 这两个适配器只服务于 jobs 包的测试：scan 钩子目前仍是 raw map 签名，
// 用来把旧的 fix.ManualOf/ApplyManual 行为套到 typed 实现上。
func jobsTestManualFromRaw(src map[string]any) *fix.Manual {
	if src == nil {
		return nil
	}
	parsed := model.TrackFromObj(map[string]any{"manual": src})
	return fix.ManualOf(&parsed)
}

func jobsTestManualToRaw(m *fix.Manual) map[string]any {
	if m == nil {
		return nil
	}
	out := map[string]any{}
	if m.Instrumental {
		out["instrumental"] = true
		if m.InstrumentalAt != 0 {
			out["instrumental_at"] = m.InstrumentalAt
		}
	}
	if m.NotBilingual {
		out["notbilingual"] = true
		if m.NotBilingualSig != "" {
			out["notbilingual_sig"] = m.NotBilingualSig
		}
		if m.NotBilingualAt != 0 {
			out["notbilingual_at"] = m.NotBilingualAt
		}
	}
	if m.Perfect {
		out["perfect"] = true
		if m.PerfectSig != "" {
			out["perfect_sig"] = m.PerfectSig
		}
		if m.PerfectAt != 0 {
			out["perfect_at"] = m.PerfectAt
		}
	}
	return out
}

func jobsTestScanManualOf(rec map[string]any) map[string]any {
	if rec == nil {
		return nil
	}
	parsed := model.TrackFromObj(rec)
	return jobsTestManualToRaw(fix.ManualOf(&parsed))
}

func jobsTestScanApplyManual(rec map[string]any, manual, recManual map[string]any) map[string]any {
	if rec == nil {
		return nil
	}
	track := model.TrackFromObj(rec)
	fix.ApplyManual(&track, jobsTestManualFromRaw(manual), jobsTestManualFromRaw(recManual))
	out := track.Obj()
	for k := range rec {
		delete(rec, k)
	}
	for k, v := range out {
		rec[k] = v
	}
	return rec
}

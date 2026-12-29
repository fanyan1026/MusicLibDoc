package jobs

import (
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// 测试用的 scan 钩子适配：直接复用 fix 的类型化人工标记实现。
func jobsTestScanManualOf(rec model.Track) *model.Manual {
	return fix.ManualOf(&rec)
}

func jobsTestScanApplyManual(rec model.Track, manual, recManual *model.Manual) model.Track {
	if out := fix.ApplyManual(&rec, manual, recManual); out != nil {
		return *out
	}
	return rec
}

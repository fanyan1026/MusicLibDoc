package fix

// 测试夹具兼容层：fix 的导出 API 已迁到 *model.Track / model.Issue / *Manual，
// 这里把仍用旧 map 夹具的测试调用转成类型化调用，测试断言可以逐步迁移。

import (
	"context"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func testTrackOf(rec map[string]any) model.Track {
	return codec.TrackFromObj(rec)
}

func testIssueOf(issue map[string]any) model.Issue {
	if issue == nil {
		return model.Issue{}
	}
	t := codec.TrackFromObj(map[string]any{"issues": []any{issue}})
	if len(t.Issues) == 0 {
		return model.Issue{}
	}
	return t.Issues[0]
}

func testSync(rec map[string]any, track *model.Track) {
	if rec == nil || track == nil {
		return
	}
	raw := codec.Obj(track)
	for k := range rec {
		delete(rec, k)
	}
	for k, v := range raw {
		rec[k] = v
	}
}

func testManualRaw(m *Manual) map[string]any {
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

func testManualParse(src map[string]any) *Manual {
	if src == nil {
		return nil
	}
	t := codec.TrackFromObj(map[string]any{"manual": src})
	return ManualOf(&t)
}

func testManualOf(rec map[string]any) map[string]any {
	if rec == nil {
		return nil
	}
	t := testTrackOf(rec)
	return testManualRaw(ManualOf(&t))
}

func testLyricLocked(rec map[string]any) bool {
	t := testTrackOf(rec)
	return LyricLocked(&t)
}

func testSetFlag(rec map[string]any, name string, on, dryRun bool, logf ...LogFunc) (bool, string, string, FlagParams) {
	t := testTrackOf(rec)
	ok, code, msg, params := SetFlag(&t, name, on, dryRun, logf...)
	if ok && !dryRun {
		testSync(rec, &t)
	}
	return ok, code, msg, params
}

func testWritePlaceholder(rec map[string]any, logf ...LogFunc) string {
	t := testTrackOf(rec)
	return WritePlaceholder(&t, logf...)
}

func testApplyManual(rec map[string]any, manual, recManual map[string]any) map[string]any {
	if rec == nil {
		return nil
	}
	t := testTrackOf(rec)
	out := ApplyManual(&t, testManualParse(manual), testManualParse(recManual))
	testSync(rec, out)
	return rec
}

func testApplyVerdict(rec map[string]any, rules string) bool {
	t := testTrackOf(rec)
	ok := ApplyVerdict(&t, rules)
	testSync(rec, &t)
	return ok
}

func testApplyCompare(rec map[string]any, rules string) bool {
	t := testTrackOf(rec)
	ok := ApplyCompare(&t, rules)
	testSync(rec, &t)
	return ok
}

func testPlanRenameMap(track map[string]any, action string, issue map[string]any) (map[string]any, error) {
	t := testTrackOf(track)
	pl, err := PlanRenameAction(&t, action, testIssueOf(issue))
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"id": pl.ID, "name": pl.Name, "kind": pl.Kind, "action": pl.Action,
		"old_path": pl.OldPath, "new_path": pl.NewPath, "old_lrc": pl.OldLrc, "new_lrc": pl.NewLrc,
		"move_lrc": pl.MoveLrc, "adopt_lrc": pl.AdoptLrc, "adopt_path": pl.AdoptPath,
		"status": pl.Status, "reason": pl.Reason,
	}, nil
}

func testRunActionWithOptions(track map[string]any, action string, issue map[string]any, dryRun bool, opt core.LyricWriteOptions, logf ...LogFunc) (string, error) {
	t := testTrackOf(track)
	msg, err := RunActionWithOptions(context.Background(), &t, action, testIssueOf(issue), dryRun, opt, logf...)
	if !dryRun {
		testSync(track, &t)
	}
	return msg, err
}

func testSaveLyricWithOptions(track map[string]any, text string, dryRun bool, opt core.LyricWriteOptions, logf ...LogFunc) (string, int, error) {
	t := testTrackOf(track)
	path, lines, err := SaveLyricWithOptions(&t, text, dryRun, opt, logf...)
	if !dryRun {
		testSync(track, &t)
	}
	return path, lines, err
}

func testActRenameAudio(track map[string]any, issue map[string]any, dryRun bool) (string, error) {
	t := testTrackOf(track)
	msg, err := ActRenameAudio(&t, testIssueOf(issue), dryRun)
	if !dryRun {
		testSync(track, &t)
	}
	return msg, err
}

func testActFixTags(track map[string]any, issue map[string]any, dryRun bool) (string, error) {
	t := testTrackOf(track)
	return ActFixTags(&t, testIssueOf(issue), dryRun)
}

func testActWriteInline(track map[string]any, issue map[string]any, dryRun bool) (string, error) {
	t := testTrackOf(track)
	msg, err := ActWriteInline(&t, testIssueOf(issue), dryRun)
	if !dryRun {
		testSync(track, &t)
	}
	return msg, err
}

func testActExportInline(track map[string]any, issue map[string]any, dryRun bool, logf ...LogFunc) (string, error) {
	t := testTrackOf(track)
	msg, err := ActExportInline(&t, testIssueOf(issue), dryRun, logf...)
	if !dryRun {
		testSync(track, &t)
	}
	return msg, err
}

func testActAdoptLrc(track map[string]any, issue map[string]any, dryRun bool, logf ...LogFunc) (string, error) {
	t := testTrackOf(track)
	msg, err := ActAdoptLrc(&t, testIssueOf(issue), dryRun, logf...)
	if !dryRun {
		testSync(track, &t)
	}
	return msg, err
}

func testActRenameLrc(track map[string]any, issue map[string]any, dryRun bool) (string, error) {
	t := testTrackOf(track)
	msg, err := ActRenameLrc(&t, testIssueOf(issue), dryRun)
	if !dryRun {
		testSync(track, &t)
	}
	return msg, err
}

func testActAdoptNamedLrc(track map[string]any, issue map[string]any, dryRun bool) (string, error) {
	t := testTrackOf(track)
	msg, err := ActAdoptNamedLrc(&t, testIssueOf(issue), dryRun)
	if !dryRun {
		testSync(track, &t)
	}
	return msg, err
}

func testActFixLrcMeta(track map[string]any, issue map[string]any, dryRun bool, logf ...LogFunc) (string, error) {
	t := testTrackOf(track)
	return ActFixLrcMeta(&t, testIssueOf(issue), dryRun, logf...)
}

func testActConvertEncoding(track map[string]any, issue map[string]any, dryRun bool, logf ...LogFunc) (string, error) {
	t := testTrackOf(track)
	return ActConvertEncoding(&t, testIssueOf(issue), dryRun, logf...)
}

func testActRepairTimeline(track map[string]any, issue map[string]any, dryRun bool, logf ...LogFunc) (string, error) {
	t := testTrackOf(track)
	return ActRepairTimeline(&t, testIssueOf(issue), dryRun, logf...)
}

func testActMergeBilingual(track map[string]any, issue map[string]any, dryRun bool, mode string, logf ...LogFunc) (string, error) {
	t := testTrackOf(track)
	return ActMergeBilingual(&t, testIssueOf(issue), dryRun, mode, logf...)
}

func testActZhConvert(track map[string]any, dryRun, toTrad bool, logf ...LogFunc) (string, error) {
	t := testTrackOf(track)
	return ActZhConvert(&t, dryRun, toTrad, logf...)
}

package fix_test

// 测试夹具兼容层：fix 的导出 API 已迁到 *model.Track / model.Issue / *fix.Manual，
// 这里把仍用旧 map 夹具的测试调用转成类型化调用，测试断言可以逐步迁移。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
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

func testManualRaw(m *fix.Manual) map[string]any {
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

func testManualParse(src map[string]any) *fix.Manual {
	if src == nil {
		return nil
	}
	t := codec.TrackFromObj(map[string]any{"manual": src})
	return fix.ManualOf(&t)
}

func testManualOf(rec map[string]any) map[string]any {
	if rec == nil {
		return nil
	}
	t := testTrackOf(rec)
	return testManualRaw(fix.ManualOf(&t))
}

func testLyricLocked(rec map[string]any) bool {
	t := testTrackOf(rec)
	return fix.LyricLocked(&t)
}

func testSetFlag(rec map[string]any, name string, on, dryRun bool, logf ...fix.LogFunc) (bool, string, string, fix.FlagParams) {
	t := testTrackOf(rec)
	ok, code, msg, params := fix.SetFlag(&t, name, on, dryRun, logf...)
	if ok && !dryRun {
		testSync(rec, &t)
	}
	return ok, code, msg, params
}

func testWritePlaceholder(rec map[string]any, logf ...fix.LogFunc) string {
	t := testTrackOf(rec)
	return fix.WritePlaceholder(&t, logf...)
}

func testApplyManual(rec map[string]any, manual, recManual map[string]any) map[string]any {
	if rec == nil {
		return nil
	}
	t := testTrackOf(rec)
	out := fix.ApplyManual(&t, testManualParse(manual), testManualParse(recManual))
	testSync(rec, out)
	return rec
}

func testPlanRenameMap(track map[string]any, action string, issue map[string]any) (map[string]any, error) {
	t := testTrackOf(track)
	pl, err := fix.PlanRenameAction(&t, action, testIssueOf(issue))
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

func testActFixTags(track map[string]any, issue map[string]any, dryRun bool) (string, error) {
	t := testTrackOf(track)
	return fix.ActFixTags(&t, testIssueOf(issue), dryRun)
}

func testActRenameLrc(track map[string]any, issue map[string]any, dryRun bool) (string, error) {
	t := testTrackOf(track)
	msg, err := fix.ActRenameLrc(&t, testIssueOf(issue), dryRun)
	if !dryRun {
		testSync(track, &t)
	}
	return msg, err
}

func testActAdoptNamedLrc(track map[string]any, issue map[string]any, dryRun bool) (string, error) {
	t := testTrackOf(track)
	msg, err := fix.ActAdoptNamedLrc(&t, testIssueOf(issue), dryRun)
	if !dryRun {
		testSync(track, &t)
	}
	return msg, err
}

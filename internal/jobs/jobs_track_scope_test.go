package jobs

import (
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/model/state"
)

func TestRenamedScopeIDsUsesPendingRenameBeforeCallerClearsPrevID(t *testing.T) {
	ids := []string{"old", "other"}
	recs := []model.Track{
		{ID: "new", Scan: state.Scan{PrevID: "old"}},
		{ID: "other"},
	}
	got := renamedScopeIDs(ids, recs)
	if got[0] != "new" || got[1] != "other" || ids[0] != "old" {
		t.Fatalf("全自动范围 ID 未正确随改名更新：got=%v original=%v", got, ids)
	}
}

func TestRecheckTrackPreservesAutoScrapeBaseline(t *testing.T) {
	rec := map[string]any{
		"id": "a", "path": filepath.Join(t.TempDir(), "missing.mp3"),
		"auto_sig": "sig", "auto_at": int64(123), "auto_try": float64(2), "auto_try_sig": "try-sig",
	}
	tr := RecheckTrack(codec.TrackFromObj(rec), "", LyricConfig{})
	if tr.AutoSig != "sig" || tr.AutoAt != 123 || tr.AutoTry != 2 || tr.AutoTrySig != "try-sig" {
		t.Errorf("复检丢失自动刮削字段：sig=%q at=%d try=%d try_sig=%q", tr.AutoSig, tr.AutoAt, tr.AutoTry, tr.AutoTrySig)
	}
	got := codec.Obj(tr)
	if got["auto_sig"] != "sig" || got["auto_try_sig"] != "try-sig" ||
		int(core.NumOr(got["auto_at"], 0)) != 123 || int(core.NumOr(got["auto_try"], 0)) != 2 {
		t.Errorf("复检输出丢失自动刮削字段：%v", got)
	}
}

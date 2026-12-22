package jobs

import (
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func TestRenamedScopeIDsUsesPendingRenameBeforeCallerClearsPrevID(t *testing.T) {
	ids := []string{"old", "other"}
	recs := []model.Track{
		{ID: "new", Extra: map[string]any{"prev_id": "old"}},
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
	got := RecheckTrack(model.TrackFromObj(rec), "", LyricConfig{}).Obj()
	for _, k := range []string{"auto_sig", "auto_at", "auto_try", "auto_try_sig"} {
		if got[k] != rec[k] {
			t.Errorf("复检丢失自动刮削字段 %s：got=%v want=%v", k, got[k], rec[k])
		}
	}
}

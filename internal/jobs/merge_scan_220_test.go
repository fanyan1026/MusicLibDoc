package jobs

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestMergeScanWithCurrentKeepsManualAndFreshLRC(t *testing.T) {
	dir := t.TempDir()
	lrcPath := filepath.Join(dir, "a.lrc")
	if err := os.WriteFile(lrcPath, []byte("[00:01.00]hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cur := map[string]any{
		"tracks": map[string]any{
			"a": map[string]any{
				"id":          "a",
				"manual":      map[string]any{"done": true},
				"lrc_path":    lrcPath,
				"lrc_name":    "a.lrc",
				"status":      "ok",
				"flags_at":    float64(100),
				"issue_count": float64(0),
			},
		},
		"albums": map[string]any{"alb": map[string]any{"matched": true}},
	}
	next := map[string]any{
		"tracks": map[string]any{
			"a": map[string]any{"id": "a", "manual": map[string]any{"done": false}, "lrc_path": "", "status": "missing"},
		},
		"albums": map[string]any{"old": map[string]any{"matched": false}},
	}

	mergeScanForTest(cur, next, 200, nil, nil)
	got := next["tracks"].(map[string]any)["a"].(map[string]any)
	if got["manual"].(map[string]any)["done"] != true {
		t.Fatalf("扫描合并应保留当前库的手工标记：%v", got["manual"])
	}
	if got["lrc_path"] != lrcPath || got["lrc_name"] != "a.lrc" {
		t.Fatalf("扫描合并应保留扫描期间新写入的歌词路径：%v", got)
	}
	if got["status"] != "missing" {
		t.Fatalf("扫描开始前就存在的旧状态不应被保留：%v", got["status"])
	}
	if _, has := next["albums"].(map[string]any)["alb"]; has {
		t.Fatalf("曲目合并不应把当前库专辑搬进扫描快照：%v", next["albums"])
	}
	if next["albums"].(map[string]any)["old"].(map[string]any)["matched"] != false {
		t.Fatalf("扫描快照的专辑应原样保留：%v", next["albums"])
	}
}

func TestMergeScanWithCurrentKeepsStatusTouchedAfterScanStart(t *testing.T) {
	cur := map[string]any{"tracks": map[string]any{"a": map[string]any{
		"id":          "a",
		"status":      "ok",
		"issue_count": float64(0),
		"issues":      []interface{}{},
		"flags_at":    float64(300),
	}}}
	next := map[string]any{"tracks": map[string]any{"a": map[string]any{"id": "a", "status": "missing", "issue_count": float64(2)}}}
	mergeScanForTest(cur, next, 200, nil, nil)
	got := next["tracks"].(map[string]any)["a"].(map[string]any)
	if got["status"] != "ok" || core.NumOr(got["issue_count"], -1) != 0 {
		t.Fatalf("扫描开始后被用户标记，状态与问题列表应保留：%v", got)
	}
}

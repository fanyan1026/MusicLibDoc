package jobs

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"os"
	"path/filepath"
	"testing"
)

func TestMergeScanWithCurrentKeepsManualAndFreshLRC(t *testing.T) {
	dir := t.TempDir()
	lrcPath := filepath.Join(dir, "a.lrc")
	if err := os.WriteFile(lrcPath, []byte("[00:01.00]hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cur := core.Obj{
		"tracks": core.Obj{
			"a": core.Obj{
				"id":          "a",
				"manual":      core.Obj{"done": true},
				"lrc_path":    lrcPath,
				"lrc_name":    "a.lrc",
				"status":      "ok",
				"flags_at":    float64(100),
				"issue_count": float64(0),
			},
		},
		"albums": core.Obj{"alb": core.Obj{"matched": true}},
	}
	next := core.Obj{
		"tracks": core.Obj{
			"a": core.Obj{"id": "a", "manual": core.Obj{"done": false}, "lrc_path": "", "status": "missing"},
		},
		"albums": core.Obj{"old": core.Obj{"matched": false}},
	}

	mergeScanWithCurrentFiles(cur, next, 200, nil, nil)
	got := store.DbTracks(next)["a"].(core.Obj)
	if got["manual"].(core.Obj)["done"] != true {
		t.Fatalf("扫描合并应保留当前库的手工标记：%v", got["manual"])
	}
	if got["lrc_path"] != lrcPath || got["lrc_name"] != "a.lrc" {
		t.Fatalf("扫描合并应保留扫描期间新写入的歌词路径：%v", got)
	}
	if got["status"] != "missing" {
		t.Fatalf("扫描开始前就存在的旧状态不应被保留：%v", got["status"])
	}
	if next["albums"].(core.Obj)["alb"].(core.Obj)["matched"] != true {
		t.Fatalf("当前库手工专辑匹配应覆盖扫描快照：%v", next["albums"])
	}
	if next["albums"].(core.Obj)["old"].(core.Obj)["matched"] != false {
		t.Fatalf("扫描快照的其它专辑应保留：%v", next["albums"])
	}
}

func TestMergeScanWithCurrentKeepsStatusTouchedAfterScanStart(t *testing.T) {
	cur := core.Obj{"tracks": core.Obj{"a": core.Obj{
		"id":          "a",
		"status":      "ok",
		"issue_count": float64(0),
		"issues":      []interface{}{},
		"flags_at":    float64(300),
	}}}
	next := core.Obj{"tracks": core.Obj{"a": core.Obj{"id": "a", "status": "missing", "issue_count": float64(2)}}}
	mergeScanWithCurrentFiles(cur, next, 200, nil, nil)
	got := store.DbTracks(next)["a"].(core.Obj)
	if got["status"] != "ok" || got["issue_count"] != float64(0) {
		t.Fatalf("扫描开始后被用户标记，状态与问题列表应保留：%v", got)
	}
}

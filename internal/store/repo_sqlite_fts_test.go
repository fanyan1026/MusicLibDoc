package store

// 关键词 FTS5 trigram 索引的守卫：建库/升级会补齐索引与触发器，
// 新增/修改/删除曲目后检索结果必须跟着变，且 >=3 字查询真的走 FTS。

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func ftsRepo(t *testing.T) *sqliteRepo {
	t.Helper()
	dir := t.TempDir()
	return &sqliteRepo{path: filepath.Join(dir, "tracks.sqlite"), jsonPath: filepath.Join(dir, "tracks.json")}
}

func ftsSearchTotal(t *testing.T, repo *sqliteRepo, q string) int {
	t.Helper()
	page, err := repo.queryTrackPage(TrackPageQuery{Q: q, Page: 1, PageSize: 20})
	if err != nil {
		t.Fatalf("query %q: %v", q, err)
	}
	return page.Total
}

func TestTrackSearchFTSMaintainedOnWriteUpdateDelete(t *testing.T) {
	repo := ftsRepo(t)
	lib := func(tracks map[string]any) *model.Library {
		return model.LibraryFromObj(map[string]any{"tracks": tracks, "albums": map[string]any{}, "album_meta": map[string]any{}})
	}
	first := lib(map[string]any{
		"k1": map[string]any{"id": "id1", "path": "/m/1.flac", "title": "Moonlight Sonata", "artist": "Beethoven"},
		"k2": map[string]any{"id": "id2", "path": "/m/2.flac", "title": "月光", "artist": "贝多芬"},
	})
	if err := repo.Save(nil, first); err != nil {
		t.Fatalf("save first: %v", err)
	}
	if got := ftsSearchTotal(t, repo, "moonlight"); got != 1 {
		t.Fatalf("FTS 搜索 moonlight 应命中 1，实际 %d", got)
	}
	if got := ftsSearchTotal(t, repo, "light son"); got != 1 {
		t.Fatalf("含空格短语应命中 1，实际 %d", got)
	}
	// 两字中文低于 trigram 最小长度，走 LIKE 回退仍要正确。
	if got := ftsSearchTotal(t, repo, "月光"); got != 1 {
		t.Fatalf("两字关键词回退 LIKE 应命中 1，实际 %d", got)
	}
	// 计划必须用上 FTS 虚拟表，不能退回整表扫描。
	if err := repo.open(); err != nil {
		t.Fatalf("open: %v", err)
	}
	flt := repo.pageFilterFor(TrackPageQuery{Q: "moonlight"}, true)
	plan := strings.Join(planLines(t, repo, `SELECT tkey FROM tracks NOT INDEXED`+flt.where+trackOrderSQL+` LIMIT 20`, flt.args...), " | ")
	if !strings.Contains(plan, "tracks_fts") {
		t.Fatalf(">=3 字关键词没有走 FTS：%s", plan)
	}
	if err := repo.closeLocked(); err != nil {
		t.Fatalf("close: %v", err)
	}

	updated := lib(map[string]any{
		"k1": map[string]any{"id": "id1", "path": "/m/1.flac", "title": "Sunrise Etude", "artist": "Beethoven"},
		"k2": map[string]any{"id": "id2", "path": "/m/2.flac", "title": "月光", "artist": "贝多芬"},
	})
	if err := repo.Save(first, updated); err != nil {
		t.Fatalf("save update: %v", err)
	}
	if got := ftsSearchTotal(t, repo, "moonlight"); got != 0 {
		t.Fatalf("改标题后旧关键词仍命中 %d 首", got)
	}
	if got := ftsSearchTotal(t, repo, "sunrise"); got != 1 {
		t.Fatalf("改标题后新关键词应命中 1，实际 %d", got)
	}

	emptied := lib(map[string]any{
		"k2": map[string]any{"id": "id2", "path": "/m/2.flac", "title": "月光", "artist": "贝多芬"},
	})
	if err := repo.Save(updated, emptied); err != nil {
		t.Fatalf("save delete: %v", err)
	}
	if got := ftsSearchTotal(t, repo, "sunrise"); got != 0 {
		t.Fatalf("删除曲目后旧关键词仍命中 %d 首", got)
	}
}

func TestSearchFTSRebuiltOnV7Upgrade(t *testing.T) {
	repo := ftsRepo(t)
	src := model.LibraryFromObj(map[string]any{
		"tracks": map[string]any{
			"k1": map[string]any{"id": "id1", "path": "/m/1.flac", "title": "Starlight", "artist": "Muse"},
		},
		"albums": map[string]any{}, "album_meta": map[string]any{},
	})
	if err := repo.Save(nil, src); err != nil {
		t.Fatalf("save: %v", err)
	}
	// 模拟 v7 旧库：没有 FTS 表与触发器、user_version=7。
	raw, err := sql.Open("sqlite", repo.path)
	if err != nil {
		t.Fatalf("raw open: %v", err)
	}
	for _, stmt := range []string{
		`DROP TRIGGER IF EXISTS tracks_fts_ai`,
		`DROP TRIGGER IF EXISTS tracks_fts_ad`,
		`DROP TRIGGER IF EXISTS tracks_fts_au`,
		`DROP TABLE IF EXISTS tracks_fts`,
		`PRAGMA user_version = 7`,
	} {
		if _, err := raw.Exec(stmt); err != nil {
			t.Fatalf("prepare v7 (%s): %v", stmt, err)
		}
	}
	_ = raw.Close()

	reopened := &sqliteRepo{path: repo.path, jsonPath: repo.jsonPath}
	if got := ftsSearchTotal(t, reopened, "starlight"); got != 1 {
		t.Fatalf("v7 升级后 FTS 搜索应命中 1，实际 %d", got)
	}
	raw2, err := sql.Open("sqlite", repo.path)
	if err != nil {
		t.Fatalf("reopen raw: %v", err)
	}
	defer raw2.Close()
	var ver, triggers int
	if err := raw2.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil || ver != sqliteSchemaVersion {
		t.Fatalf("user_version 应为 %d：ver=%d err=%v", sqliteSchemaVersion, ver, err)
	}
	if err := raw2.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='trigger' AND name IN ('tracks_fts_ai','tracks_fts_ad','tracks_fts_au')`).Scan(&triggers); err != nil || triggers != 3 {
		t.Fatalf("升级后应创建 3 个 FTS 同步触发器：triggers=%d err=%v", triggers, err)
	}
}
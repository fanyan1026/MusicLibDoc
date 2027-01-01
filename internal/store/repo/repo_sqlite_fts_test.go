package repo

// 关键词 FTS5 trigram 索引的守卫：建库/升级会补齐索引与触发器，
// 新增/修改/删除曲目后检索结果必须跟着变，且 >=3 字查询真的走 FTS。

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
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

func TestFTSStateResetAfterRebuildAndBackupCorrupt(t *testing.T) {
	repo := ftsRepo(t)
	lib := codec.LibraryFromObj(map[string]any{
		"tracks": map[string]any{"k1": map[string]any{"id": "id1", "path": "/m/1.flac", "title": "Moonlight Sonata"}},
	})
	if err := repo.Save(nil, lib); err != nil {
		t.Fatal(err)
	}
	if got := ftsSearchTotal(t, repo, "moonlight"); got != 1 {
		t.Fatalf("FTS 搜索应命中 1，实际 %d", got)
	}
	if repo.ftsState.Load() != 1 {
		t.Fatalf("FTS 探测后状态应为 1，实际 %d", repo.ftsState.Load())
	}
	if _, err := repo.BackupCorrupt(); err != nil {
		t.Fatal(err)
	}
	if repo.ftsState.Load() != 0 {
		t.Fatalf("损坏备份后 ftsState 必须复位为 0，实际 %d", repo.ftsState.Load())
	}
	if err := repo.Save(nil, lib); err != nil {
		t.Fatal(err)
	}
	if repo.ftsState.Load() != 0 {
		t.Fatalf("重建打开后 ftsState 应保持未探测状态，实际 %d", repo.ftsState.Load())
	}
	if got := ftsSearchTotal(t, repo, "moonlight"); got != 1 {
		t.Fatalf("重建后 FTS 搜索应命中 1，实际 %d", got)
	}

	// 外部删除库文件触发重建时同样不能沿用旧缓存。
	for _, suffix := range []string{"", "-wal", "-shm"} {
		_ = os.Remove(repo.path + suffix)
	}
	if err := repo.Save(nil, lib); err != nil {
		t.Fatal(err)
	}
	if repo.ftsState.Load() != 0 {
		t.Fatalf("外部删除后重建应复位 ftsState，实际 %d", repo.ftsState.Load())
	}
}

func TestTrackSearchFTSMaintainedOnWriteUpdateDelete(t *testing.T) {
	repo := ftsRepo(t)
	lib := func(tracks map[string]any) *model.Library {
		return codec.LibraryFromObj(map[string]any{"tracks": tracks, "albums": map[string]any{}, "album_meta": map[string]any{}})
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
	// 两字中文低于 trigram 最小长度，走字面量 instr 回退仍要正确。
	if got := ftsSearchTotal(t, repo, "月光"); got != 1 {
		t.Fatalf("两字关键词回退 instr 应命中 1，实际 %d", got)
	}
	// 计划必须用上 FTS 虚拟表，并允许外层走 rowid 主键反查，不能退回整表扫描。
	if err := repo.open(); err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = repo.closeLocked() }()
	q := TrackPageQuery{Q: "moonlight"}
	flt := repo.pageFilterFor(q, true)
	plan := strings.Join(planLines(t, repo, `SELECT tkey FROM `+trackScanFrom(q, flt)+flt.where+trackOrderSQL+` LIMIT 20`, flt.args...), " | ")
	t.Logf("FTS query plan: %s", plan)
	if !strings.Contains(plan, "tracks_fts") {
		t.Fatalf(">=3 字关键词没有走 FTS：%s", plan)
	}
	if strings.Contains(plan, "SCAN tracks |") || strings.HasSuffix(plan, "SCAN tracks") || strings.Contains(plan, "SCAN tracks NOT INDEXED") {
		t.Fatalf("FTS 查询外层仍整表扫描 tracks：%s", plan)
	}
	if !strings.Contains(plan, "INTEGER PRIMARY KEY (rowid=?)") {
		t.Fatalf("FTS 查询没有按 rowid 反查曲目：%s", plan)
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
	src := codec.LibraryFromObj(map[string]any{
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

// v8 旧库已有 FTS 表/索引，升 v9 只替换更新触发器为条件触发，不能重建表或
// 丢索引；触发器 SQL 必须带 search_norm 变化判断，避免非检索字段更新写放大。
// 夹具必须真的缺 search_public_norm 列（后续版本才加的列），否则测不到回填
// search_public_norm 时是否会误触旧版 AFTER UPDATE OF search_norm 触发器。
func TestSearchFTSTriggerUpgradedOnV8(t *testing.T) {
	repo := ftsRepo(t)
	src := codec.LibraryFromObj(map[string]any{
		"tracks": map[string]any{
			"k1": map[string]any{"id": "id1", "path": "/m/1.flac", "title": "Starlight", "artist": "Muse"},
		},
		"albums": map[string]any{}, "album_meta": map[string]any{},
	})
	if err := repo.Save(nil, src); err != nil {
		t.Fatalf("save: %v", err)
	}
	// 模拟真实 v8 库：保留 FTS 表/索引和数据，但缺 search_public_norm 列，且更新
	// 触发器是旧版「任何 UPDATE OF search_norm 都重建 FTS 行」；额外挂一个探针
	// 触发器记录 search_norm 被更新的次数，确保升级回填不会触发它。
	raw, err := sql.Open("sqlite", repo.path)
	if err != nil {
		t.Fatalf("raw open: %v", err)
	}
	for _, stmt := range []string{
		`DROP TRIGGER IF EXISTS tracks_fts_au`,
		`CREATE TRIGGER tracks_fts_au AFTER UPDATE OF search_norm ON tracks BEGIN
			INSERT INTO tracks_fts(tracks_fts, rowid, search_norm) VALUES('delete', old.rowid, old.search_norm);
			INSERT INTO tracks_fts(rowid, search_norm) VALUES (new.rowid, new.search_norm);
		END`,
		`DROP INDEX IF EXISTS idx_tracks_search_public_norm_null`,
		`ALTER TABLE tracks DROP COLUMN search_public_norm`,
		`CREATE TABLE v8_search_norm_update_probe (n INTEGER NOT NULL)`,
		`CREATE TRIGGER v8_search_norm_update_probe_au AFTER UPDATE OF search_norm ON tracks BEGIN
			INSERT INTO v8_search_norm_update_probe(n) VALUES(1);
		END`,
		`PRAGMA user_version = 8`,
	} {
		if _, err := raw.Exec(stmt); err != nil {
			t.Fatalf("prepare v8 (%s): %v", stmt, err)
		}
	}
	_ = raw.Close()

	reopened := &sqliteRepo{path: repo.path, jsonPath: repo.jsonPath}
	if got := ftsSearchTotal(t, reopened, "starlight"); got != 1 {
		t.Fatalf("v8 升级后旧索引应保持可查，实际命中 %d", got)
	}
	raw2, err := sql.Open("sqlite", repo.path)
	if err != nil {
		t.Fatalf("reopen raw: %v", err)
	}
	defer raw2.Close()
	var ver, triggers, probes int
	var triggerSQL string
	if err := raw2.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil || ver != sqliteSchemaVersion {
		t.Fatalf("user_version 应为 %d：ver=%d err=%v", sqliteSchemaVersion, ver, err)
	}
	if err := raw2.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='trigger' AND name IN ('tracks_fts_ai','tracks_fts_ad','tracks_fts_au')`).Scan(&triggers); err != nil || triggers != 3 {
		t.Fatalf("升级后应保留 3 个 FTS 触发器：triggers=%d err=%v", triggers, err)
	}
	if err := raw2.QueryRow(`SELECT COUNT(*) FROM v8_search_norm_update_probe`).Scan(&probes); err != nil {
		t.Fatalf("count v8 probe: %v", err)
	}
	if probes != 0 {
		t.Fatalf("v8 回填 search_public_norm 不应更新 search_norm 触发旧 FTS 触发器，实际触发 %d 次", probes)
	}
	var publicNorm sql.NullString
	if err := raw2.QueryRow(`SELECT search_public_norm FROM tracks WHERE tkey='k1'`).Scan(&publicNorm); err != nil {
		t.Fatalf("read search_public_norm: %v", err)
	}
	if want := searchPublicNormTextFrom("Starlight", "", "", "Muse"); !publicNorm.Valid || publicNorm.String != want {
		t.Fatalf("search_public_norm 回填值错误：got=%v want=%q", publicNorm, want)
	}
	if err := raw2.QueryRow(`SELECT sql FROM sqlite_master WHERE type='trigger' AND name='tracks_fts_au'`).Scan(&triggerSQL); err != nil {
		t.Fatalf("read trigger sql: %v", err)
	}
	if !strings.Contains(triggerSQL, "WHEN old.search_norm IS NOT new.search_norm") {
		t.Fatalf("v9 更新触发器缺条件判断：%s", triggerSQL)
	}
}

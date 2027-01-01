package repo

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func openRawSQLite(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	db.SetMaxOpenConns(1)
	return db
}

func TestOpenRepoSelectsModeForJSONAndSQLite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tracks.json")
	t.Setenv("MUSICLIB_STORE", "json")
	if StoreModeFromEnv() != "json" || OpenRepo(path).Name() != "json" {
		t.Fatalf("MUSICLIB_STORE=json 时应选择 json 实现")
	}
	t.Setenv("MUSICLIB_STORE", " SQLITE ")
	if StoreModeFromEnv() != "sqlite" || OpenRepo(path).Name() != "sqlite" {
		t.Fatalf("其它取值应回落到 sqlite 实现")
	}
}

func TestJSONRepoLoadSaveChangeAndBackupCorrupt(t *testing.T) {
	t.Setenv("MUSICLIB_STORE", "json")
	path := filepath.Join(t.TempDir(), "tracks.json")
	r := OpenRepo(path)
	if _, err := r.Load(); !errors.Is(err, ErrRepoNotExist) {
		t.Fatalf("缺失 JSON 应返回 ErrRepoNotExist，实际 %v", err)
	}
	if err := r.Save(nil, nil); err == nil {
		t.Fatalf("保存 nil 曲库应失败")
	}
	writeJSONFile(t, path, `{bad`)
	if _, err := r.Load(); !errors.Is(err, ErrRepoCorrupt) {
		t.Fatalf("坏 JSON 应返回 ErrRepoCorrupt，实际 %v", err)
	}
	lib := codec.LibraryFromObj(map[string]any{
		"tracks": map[string]any{
			"k1": map[string]any{"id": "id1", "path": "/m/1.flac", "title": "Moonlight"},
			"k2": map[string]any{"id": "id2", "path": "/m/2.flac", "title": "Second"},
		},
		"albums": map[string]any{}, "album_meta": map[string]any{},
	})
	if err := r.Save(nil, lib); err != nil {
		t.Fatalf("save: %v", err)
	}
	loaded, err := r.Load()
	if err != nil || len(loaded.Tracks) != 2 {
		t.Fatalf("load: err=%v tracks=%d", err, len(loaded.Tracks))
	}
	after := applyJSONChangeScenario(t, r, loaded)
	if len(after.Tracks) != 2 || after.Tracks["k3"].Title != "Added" {
		t.Fatalf("变更后曲目不对：%+v", after.Tracks)
	}
	if _, ok := after.Tracks["k1"]; ok {
		t.Fatalf("DelTrack 未删除 k1：%+v", after.Tracks)
	}
	if after.Stats == nil || fmt.Sprint(after.Stats["tracks"]) != "2" || after.Updated != 55 || after.Rev != 66 {
		t.Fatalf("meta 变更不对：stats=%v updated=%d rev=%d", after.Stats, after.Updated, after.Rev)
	}
	if len(after.Orphans) != 1 || after.Orphans[0] != "/bad" || after.Extra["custom"] != "ok" {
		t.Fatalf("orphans/extra 变更不对：%+v %+v", after.Orphans, after.Extra)
	}
	final := applyJSONDeleteMetaScenario(t, r, after)
	if len(final.Tracks) != 0 || len(final.Albums) != 0 || len(final.AlbumMeta) != 0 || final.Orphans != nil {
		t.Fatalf("DropTable/DelMeta 后应为空：tracks=%d albums=%d meta=%d orphans=%v",
			len(final.Tracks), len(final.Albums), len(final.AlbumMeta), final.Orphans)
	}
	if final.Stats != nil || final.Extra["stats"] != nil || final.Updated != 0 || final.Rev != 0 {
		t.Fatalf("删除 meta 结果不对：stats=%v extra=%+v updated=%d rev=%d", final.Stats, final.Extra, final.Updated, final.Rev)
	}
	if _, ok := final.Extra["custom"]; ok {
		t.Fatalf("DelMeta 未删除 custom：%+v", final.Extra)
	}
	backup, err := r.BackupCorrupt()
	if err != nil {
		t.Fatalf("BackupCorrupt: %v", err)
	}
	if !strings.Contains(filepath.Base(backup), ".corrupt-") {
		t.Fatalf("备份名格式不对：%s", backup)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("BackupCorrupt 后原文件应被改名：%v", err)
	}
	if _, err := os.Stat(backup); err != nil {
		t.Fatalf("备份文件应存在：%v", err)
	}
}

func applyJSONChangeScenario(t *testing.T, r Repo, base *model.Library) *model.Library {
	t.Helper()
	ch := newChange()
	ch.SetTrack("k3", model.Track{ID: "id3", Path: "/m/3.flac", Title: "Added", AlbumID: "al3"})
	ch.DelTrack("k1")
	ch.SetAlbum("al1", model.Album{Name: "al1"})
	ch.SetAlbumMeta("am1", model.Album{Name: "am1"})
	ch.SetMeta("stats", map[string]any{"tracks": 2})
	ch.SetMeta("orphans", []any{"/bad"})
	ch.SetMeta("updated", 55)
	ch.SetMeta("rev", 66)
	ch.SetMeta("custom", "ok")
	if err := r.SaveChange(base, ch); err != nil {
		t.Fatalf("SaveChange: %v", err)
	}
	after, err := r.Load()
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	return after
}

func applyJSONDeleteMetaScenario(t *testing.T, r Repo, base *model.Library) *model.Library {
	t.Helper()
	ch := newChange()
	ch.DelMeta("stats")
	ch.DelMeta("orphans")
	ch.DelMeta("updated")
	ch.DelMeta("rev")
	ch.DelMeta("custom")
	ch.SetMeta("temp", "x")
	ch.DelMeta("temp")
	ch.DropTable("albums")
	ch.DropTable("album_meta")
	ch.DropTable("tracks")
	ch.DropTable("not-a-table")
	if err := r.SaveChange(base, ch); err != nil {
		t.Fatalf("SaveChange delete: %v", err)
	}
	final, err := r.Load()
	if err != nil {
		t.Fatalf("reload final: %v", err)
	}
	return final
}

func TestSQLiteLoadOpenFailureFallbackAndClassification(t *testing.T) {
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "tracks.json")
	writeJSONFile(t, jsonPath, `{"tracks":{"x":{"id":"x","title":"Fallback"}},"albums":{},"album_meta":{},"orphans":[]}`)
	r := &sqliteRepo{path: filepath.Join(dir, "tracks.sqlite"), jsonPath: jsonPath}
	t.Cleanup(ResetRepo)
	if _, err := r.loadOpenFailure(ErrSchemaTooNew); !errors.Is(err, ErrSchemaTooNew) {
		t.Fatalf("schema too new 应原样返回，实际 %v", err)
	}
	if err := os.WriteFile(r.path, []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.loadOpenFailure(os.ErrPermission); !errors.Is(err, ErrRepoReadFail) {
		t.Fatalf("普通打开失败应判 ErrRepoReadFail，实际 %v", err)
	}
	if _, err := r.loadOpenFailure(errors.New("file is not a database")); !errors.Is(err, ErrRepoCorrupt) {
		t.Fatalf("格式损坏应判 ErrRepoCorrupt，实际 %v", err)
	}
	if err := os.Remove(r.path); err != nil {
		t.Fatal(err)
	}
	lib, err := r.loadOpenFailure(errors.New("sqlite unavailable"))
	if err != nil {
		t.Fatalf("库文件不存在时应回退 JSON：%v", err)
	}
	if tr, ok := lib.Tracks["x"]; !ok || tr.Title != "Fallback" {
		t.Fatalf("回退 JSON 未读到曲目：%+v", lib.Tracks)
	}
}

func TestJSONMemoryQueryLosslessAndIDsOnly(t *testing.T) {
	mk := func(id, title, album, dir string) model.Track {
		return model.Track{ID: id, Title: title, Artist: "A", AlbumID: album, AlbumDir: dir}
	}
	realTrack := mk("id1", "Real", "al1", "/m/1")
	realTrack.SetLossless(&model.TrackLossless{Level: "ok"})
	suspect := mk("id2", "Suspect", "al1", "/m/1")
	suspect.SetLossless(&model.TrackLossless{Level: "suspect"})
	fakeTrack := mk("id3", "Fake", "al2", "/m/2")
	fakeTrack.Issues = []model.Issue{{Code: "fake_lossless"}}
	lib := &model.Library{Tracks: map[string]model.Track{
		"k1": realTrack, "k2": suspect, "k3": fakeTrack, "k4": mk("id4", "None", "al2", "/m/2"),
	}}
	res := queryTracksMemory(lib, TrackPageQuery{Q: "a", WithLossless: true, Page: 1, PageSize: 10}, TrackPageResult{Page: 1, PageSize: 10})
	if res.Total != 4 || res.LosslessCounts == nil {
		t.Fatalf("内存分页统计不对：total=%d counts=%+v", res.Total, res.LosslessCounts)
	}
	c := res.LosslessCounts
	if c.Total != 4 || c.Real != 1 || c.Suspect != 1 || c.Fake != 1 || c.Unchecked != 1 {
		t.Fatalf("内存无损分布不对：%+v", c)
	}
	fake := queryTracksMemory(lib, TrackPageQuery{Q: "fake", Lossless: "fake", IDsOnly: true, WithLossless: true}, TrackPageResult{Page: 1, PageSize: 10})
	if fake.Total != 1 || len(fake.Tracks) != 1 || fake.PageSize != 1 {
		t.Fatalf("IDsOnly 结果不对：%+v", fake)
	}
	tr := fake.Tracks[0]
	if tr.ID != "id3" || tr.AlbumID != "al2" || tr.AlbumDir != "/m/2" || tr.Title != "" {
		t.Fatalf("IDsOnly 应只带 id/album 字段：%+v", tr)
	}
	none := queryTracksMemory(lib, TrackPageQuery{Q: "none", Page: 1, PageSize: 10}, TrackPageResult{Page: 1, PageSize: 10})
	if none.Total != 1 || none.Tracks[0].ID != "id4" || none.HasMore {
		t.Fatalf("普通内存分页不对：%+v", none)
	}
}

func TestEnsureSearchNormBackfillsLegacyColumns(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tracks.sqlite")
	legacy := strings.Replace(sqlSchemaV2, "  search_norm TEXT,\n  search_public_norm TEXT,\n", "", 1)
	if legacy == sqlSchemaV2 {
		t.Fatal("旧 schema 模板替换失败")
	}
	db := openRawSQLite(t, path)
	_, err := db.Exec(legacy)
	if err == nil {
		_, err = db.Exec(`INSERT INTO tracks(tkey,id,path,name,title,artist,album_dir,lossless_level) VALUES
		('k1','id1','/vol1/secret/one.flac','one','Moonlight ＡＢ','Artist','/vol1/secret','ok'),
		('k2','id2','/vol1/secret/two.flac','two','Second','Artist','/vol1/secret','')`)
	}
	if err == nil {
		_, err = db.Exec(`PRAGMA user_version = 5`)
	}
	if cerr := db.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		t.Fatalf("构造旧库失败：%v", err)
	}
	repo := &sqliteRepo{path: path, jsonPath: filepath.Join(dir, "tracks.json")}
	res, err := repo.queryTrackPage(TrackPageQuery{Q: "moonlight ab", Page: 1, PageSize: 10})
	if err != nil || res.Total != 1 || res.Tracks[0].ID != "id1" {
		t.Fatalf("全半角折叠回填后应能搜到：err=%v res=%+v", err, res)
	}
	raw := openRawSQLite(t, path)
	var norm, pub string
	if err := raw.QueryRow(`SELECT search_norm, search_public_norm FROM tracks WHERE tkey='k1'`).Scan(&norm, &pub); err != nil {
		t.Fatalf("读取回填列失败：%v", err)
	}
	if !strings.Contains(norm, "/vol1/secret/one.flac") || strings.Contains(pub, "secret") || strings.Contains(pub, ".flac") {
		t.Fatalf("回填列内容不对：norm=%q public=%q", norm, pub)
	}
	if !strings.Contains(pub, "moonlight ab") {
		t.Fatalf("public 回填应折叠全半角并小写：%q", pub)
	}
	var triggers int
	err = raw.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='trigger' AND name IN ('tracks_fts_ai','tracks_fts_ad','tracks_fts_au')`).Scan(&triggers)
	_ = raw.Close()
	if err != nil || triggers != 3 {
		t.Fatalf("升级后应补回 3 个 FTS 触发器：n=%d err=%v", triggers, err)
	}
}

func TestPageCacheScopeIsolationAndEviction(t *testing.T) {
	repo := ftsRepo(t)
	lib := codec.LibraryFromObj(map[string]any{
		"tracks": map[string]any{
			"k1": map[string]any{"id": "id1", "path": "/m/onlyinpath/1.flac", "title": "Moonlight", "artist": "Beethoven", "lossless": map[string]any{"level": "ok"}},
		},
		"albums": map[string]any{}, "album_meta": map[string]any{},
	})
	if err := repo.Save(nil, lib); err != nil {
		t.Fatal(err)
	}
	q := TrackPageQuery{Q: "onlyinpath", Page: 1, PageSize: 10}
	admin, err := repo.queryTrackPage(q)
	if err != nil || admin.Total != 1 {
		t.Fatalf("管理员按路径应命中 1：err=%v total=%d", err, admin.Total)
	}
	pubQ := q
	pubQ.PublicSearch = true
	pub, err := repo.queryTrackPage(pubQ)
	if err != nil || pub.Total != 0 {
		t.Fatalf("访客不能按路径命中同一关键词：err=%v total=%d", err, pub.Total)
	}
	adminL := q
	adminL.WithLossless = true
	pubL := pubQ
	pubL.WithLossless = true
	a, _ := repo.queryTrackPage(adminL)
	p, _ := repo.queryTrackPage(pubL)
	if a.Total != 1 || a.LosslessCounts == nil || a.LosslessCounts.Total != 1 || p.Total != 0 || p.LosslessCounts == nil || p.LosslessCounts.Total != 0 {
		t.Fatalf("无损统计缓存也应按 admin/public 隔离：admin=%+v public=%+v", a, p)
	}
	if pageCacheKey(q) == pageCacheKey(pubQ) {
		t.Fatal("admin/public 的分页缓存键必须不同")
	}
	var cache pageResultCache
	for i := 0; i < pageCacheMax; i++ {
		key := fmt.Sprintf("k%d", i)
		cache.putTotal("v1", key, i)
		cache.putLossless("v1", key, LosslessCounts{Total: i})
	}
	cache.putTotal("v1", "overflow", 99)
	cache.putLossless("v1", "overflow", LosslessCounts{Total: 99})
	if n, ok := cache.getTotal("v1", "overflow"); !ok || n != 99 {
		t.Fatalf("total 缓存满后应保留最新项：n=%d ok=%v", n, ok)
	}
	if _, ok := cache.getTotal("v1", "k0"); ok {
		t.Fatal("total 缓存超过上限应整表清空")
	}
	if v, ok := cache.getLossless("v1", "overflow"); !ok || v.Total != 99 {
		t.Fatalf("lossless 缓存满后应保留最新项：v=%+v ok=%v", v, ok)
	}
	if _, ok := cache.getLossless("v1", "k0"); ok {
		t.Fatal("lossless 缓存超过上限应整表清空")
	}
	if _, ok := cache.getTotal("v2", "overflow"); ok {
		t.Fatal("版本变化后旧缓存必须失效")
	}
	cases := map[string]struct {
		want int
		ok   bool
	}{
		"": {10, true}, "all": {10, true}, "real": {2, true}, "ok": {2, true},
		"suspect": {3, true}, "fake": {1, true}, "unchecked": {4, true}, "unknown": {4, true}, "weird": {0, false},
	}
	counts := LosslessCounts{Total: 10, Real: 2, Suspect: 3, Fake: 1, Unchecked: 4}
	for filter, tc := range cases {
		got, ok := losslessFilterTotal(counts, filter)
		if got != tc.want || ok != tc.ok {
			t.Fatalf("losslessFilterTotal(%q)=%d,%v 期望 %d,%v", filter, got, ok, tc.want, tc.ok)
		}
	}
}

func TestSchemaUsableAndTooNewQueryGuard(t *testing.T) {
	repo := ftsRepo(t)
	lib := codec.LibraryFromObj(map[string]any{
		"tracks": map[string]any{"k1": map[string]any{"id": "id1", "path": "/m/1.flac", "title": "Moonlight"}},
	})
	if err := repo.Save(nil, lib); err != nil {
		t.Fatal(err)
	}
	if err := repo.open(); err != nil {
		t.Fatal(err)
	}
	if !repo.schemaUsable(repo.db) {
		t.Fatal("刚建好的库应通过 schemaUsable")
	}
	if _, err := repo.db.Exec(`DROP TABLE scan_checkpoint`); err != nil {
		t.Fatal(err)
	}
	if repo.schemaUsable(repo.db) {
		t.Fatal("缺表时 schemaUsable 必须返回 false")
	}
	if _, err := repo.db.Exec(`DROP TRIGGER tracks_fts_au`); err != nil {
		t.Fatal(err)
	}
	if repo.schemaUsable(repo.db) {
		t.Fatal("缺 FTS 触发器时 schemaUsable 必须返回 false")
	}
	_ = repo.Close()
	closed := openRawSQLite(t, repo.path)
	_ = closed.Close()
	if repo.schemaUsable(closed) {
		t.Fatal("连接已关闭时 schemaUsable 必须 false")
	}

	tooNew := ftsRepo(t)
	if err := tooNew.Save(nil, lib); err != nil {
		t.Fatal(err)
	}
	raw := openRawSQLite(t, tooNew.path)
	if _, err := raw.Exec(`PRAGMA user_version = 10`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()
	if _, err := tooNew.queryTrackPage(TrackPageQuery{}); !errors.Is(err, ErrSchemaTooNew) {
		t.Fatalf("过新 schema 查询应 fail closed，实际 %v", err)
	}
	if _, err := tooNew.Load(); !errors.Is(err, ErrSchemaTooNew) {
		t.Fatalf("过新 schema 加载应 fail closed，实际 %v", err)
	}
	raw = openRawSQLite(t, tooNew.path)
	var ver int
	if err := raw.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil || ver != 10 {
		t.Fatalf("过新库不得被旧程序改写版本：ver=%d err=%v", ver, err)
	}
	_ = raw.Close()
}

func TestRepairWrapperAndLoadSkippedDropGuard(t *testing.T) {
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "tracks.json")
	repo := &sqliteRepo{path: filepath.Join(dir, "tracks.sqlite"), jsonPath: jsonPath}
	lib := codec.LibraryFromObj(map[string]any{
		"tracks": map[string]any{
			"k1": map[string]any{"id": "id1", "path": "/m/1.flac", "title": "One"},
			"k2": map[string]any{"id": "id2", "path": "/m/2.flac", "title": "Two"},
		},
	})
	if err := repo.Save(nil, lib); err != nil {
		t.Fatal(err)
	}
	raw := openRawSQLite(t, repo.path)
	if _, err := raw.Exec(`UPDATE tracks SET extra_json='{bad' WHERE tkey='k2'`); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()
	loaded, err := repo.Load()
	if err != nil || repo.loadSkipped != 1 || len(loaded.Tracks) != 1 {
		t.Fatalf("坏行应被跳过且计数：err=%v skipped=%d tracks=%d", err, repo.loadSkipped, len(loaded.Tracks))
	}
	ch := newChange()
	ch.DropTable("tracks")
	ch.SetTrack("k9", model.Track{ID: "id9", Path: "/m/9.flac", Title: "Nine"})
	if err := repo.SaveChange(loaded, ch); err == nil || !strings.Contains(err.Error(), "已拒绝清空数据表") {
		t.Fatalf("loadSkipped>0 时清表必须被拒绝：%v", err)
	}
	raw = openRawSQLite(t, repo.path)
	var count int
	if err := raw.QueryRow(`SELECT COUNT(*) FROM tracks`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("被拒绝的清表不应改动数据：count=%d err=%v", count, err)
	}
	_ = raw.Close()
	backup, removed, err := RepairSQLite(jsonPath)
	if err != nil || removed != 1 || backup == "" {
		t.Fatalf("RepairSQLite: backup=%q removed=%d err=%v", backup, removed, err)
	}
	if _, err := os.Stat(backup); err != nil {
		t.Fatalf("修复备份应存在：%v", err)
	}
	if _, _, err := RepairSQLite(filepath.Join(dir, "missing.json")); err == nil {
		t.Fatal("库不存在时 RepairSQLite 应报错")
	}
}

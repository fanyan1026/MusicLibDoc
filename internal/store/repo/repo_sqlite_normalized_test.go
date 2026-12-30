package repo

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func TestSQLiteNormalizedSchemaAndRoundTrip(t *testing.T) {
	dir := t.TempDir()
	repo := &sqliteRepo{path: filepath.Join(dir, "tracks.sqlite"), jsonPath: filepath.Join(dir, "tracks.json")}
	src := codec.LibraryFromObj(map[string]any{
		"updated": 1.0,
		"tracks": map[string]any{
			"k1": map[string]any{
				"id": "id1", "path": "/m/a.flac", "title": "七里香", "artist": "周杰伦",
				"album_id": "al1", "album_name": "七里香", "album_artist": "周杰伦",
				"track_no": "01", "disc": "2", "year": 2004.0, "duration": 299.0, "mtime": 1710000000.0,
				"status": "ok", "issues": []interface{}{map[string]any{"code": "x"}},
				"custom": map[string]any{"k": "v"},
			},
			"mismatch": map[string]any{"id": "other", "path": "/m/b.mp3", "year": "未知"},
			"noid":     map[string]any{"path": "/m/c.mp3"},
		},
		"albums":     map[string]any{"al1": map[string]any{"name": "七里香", "artist": "周杰伦"}},
		"album_meta": map[string]any{"legacy": map[string]any{"name": "旧"}},
	})
	if err := repo.Save(nil, src); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := repo.open(); err != nil {
		t.Fatalf("open: %v", err)
	}
	defer repo.Close()
	if err := checkNormalizedIndexes(repo); err != nil {
		t.Fatalf("schema check: %v", err)
	}
	var albumID, artist string
	if err := repo.db.QueryRow(`SELECT album_id,artist FROM tracks WHERE tkey=?`, "k1").Scan(&albumID, &artist); err != nil {
		t.Fatalf("query indexed columns: %v", err)
	}
	if albumID != "al1" || artist != "周杰伦" {
		t.Fatalf("核心列内容不对：album_id=%q artist=%q", albumID, artist)
	}
	var kYear sql.NullFloat64
	if err := repo.db.QueryRow(`SELECT year FROM tracks WHERE tkey=?`, "k1").Scan(&kYear); err != nil {
		t.Fatal(err)
	}
	if !kYear.Valid || kYear.Float64 != 2004 {
		t.Fatalf("数值 year 应写入规范化列：%v", kYear)
	}
	var kDisc sql.NullString
	if err := repo.db.QueryRow(`SELECT disc FROM tracks WHERE tkey=?`, "k1").Scan(&kDisc); err != nil {
		t.Fatal(err)
	}
	if !kDisc.Valid || kDisc.String != "2" {
		t.Fatalf("disc 应写入规范化列：%v", kDisc)
	}
	var yearCol sql.NullFloat64
	if err := repo.db.QueryRow(`SELECT year FROM tracks WHERE tkey=?`, "mismatch").Scan(&yearCol); err != nil {
		t.Fatal(err)
	}
	if yearCol.Valid {
		t.Fatalf("非数值 year 应留在 extra_json，列应为 NULL：%v", yearCol)
	}

	loaded, err := (&sqliteRepo{path: repo.path, jsonPath: repo.jsonPath}).Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	gotObj, wantObj := codec.Obj(loaded), codec.Obj(src)
	if !reflect.DeepEqual(gotObj["tracks"], wantObj["tracks"]) {
		t.Fatalf("tracks 往返不一致\n got=%#v\nwant=%#v", gotObj["tracks"], wantObj["tracks"])
	}
	if !reflect.DeepEqual(gotObj["albums"], wantObj["albums"]) || !reflect.DeepEqual(gotObj["album_meta"], wantObj["album_meta"]) {
		t.Fatalf("albums/album_meta 往返不一致：%#v", loaded)
	}
	if loaded.Updated != 1 {
		t.Fatalf("meta 往返不一致：%#v", loaded.Updated)
	}
}

func checkNormalizedIndexes(repo *sqliteRepo) error {
	var ver int
	if err := repo.db.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil {
		return err
	}
	if ver != sqliteSchemaVersion {
		return errSchemaVersion(ver)
	}
	rows, err := repo.db.Query(`SELECT name FROM sqlite_master WHERE type='index' AND tbl_name='tracks'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	got := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		got[name] = true
	}
	for _, want := range []string{"idx_tracks_album_id", "idx_tracks_artist", "idx_tracks_path", "idx_tracks_lrc_path"} {
		if !got[want] {
			return errMissingIndex(want)
		}
	}
	return rows.Err()
}

type testSchemaError string

func (e testSchemaError) Error() string { return string(e) }
func errSchemaVersion(ver int) error {
	return testSchemaError("unexpected schema version")
}
func errMissingIndex(name string) error { return testSchemaError("missing index " + name) }

func TestSQLiteMigratesLegacyDocsSchema(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tracks.sqlite")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`
CREATE TABLE docs(kind TEXT NOT NULL,id TEXT NOT NULL,json TEXT NOT NULL,PRIMARY KEY(kind,id)) WITHOUT ROWID;
CREATE TABLE meta(k TEXT PRIMARY KEY,v TEXT NOT NULL) WITHOUT ROWID;`); err != nil {
		t.Fatal(err)
	}
	trackJSON, _ := json.Marshal(map[string]any{
		"id": "old", "path": "/m/old.flac", "title": "旧歌", "artist": "旧歌手",
		"album_id": "a1", "issues": []interface{}{map[string]any{"code": "old_issue"}},
	})
	albumJSON, _ := json.Marshal(map[string]any{"name": "旧专辑", "artist": "旧歌手"})
	legacyJSON, _ := json.Marshal(map[string]any{"name": "更旧的专辑"})
	for _, q := range []string{
		`INSERT INTO docs(kind,id,json) VALUES('tracks','old',?)`,
		`INSERT INTO docs(kind,id,json) VALUES('albums','a1',?)`,
		`INSERT INTO docs(kind,id,json) VALUES('album_meta','m1',?)`,
		`INSERT INTO meta(k,v) VALUES('updated','7')`,
	} {
		var arg interface{}
		switch q {
		case `INSERT INTO docs(kind,id,json) VALUES('tracks','old',?)`:
			arg = string(trackJSON)
		case `INSERT INTO docs(kind,id,json) VALUES('albums','a1',?)`:
			arg = string(albumJSON)
		case `INSERT INTO docs(kind,id,json) VALUES('album_meta','m1',?)`:
			arg = string(legacyJSON)
		default:
			arg = "7"
		}
		if _, err := raw.Exec(q, arg); err != nil {
			t.Fatalf("seed legacy docs: %v", err)
		}
	}
	_ = raw.Close()

	repo := &sqliteRepo{path: path, jsonPath: filepath.Join(dir, "tracks.json")}
	got, err := repo.Load()
	if err != nil {
		t.Fatalf("migrate load: %v", err)
	}
	rec, ok := got.Tracks["old"]
	if !ok || rec.Title != "旧歌" {
		t.Fatalf("迁移后曲目缺失：%#v", got)
	}
	if a, ok := got.Albums["a1"]; !ok || a.Name != "旧专辑" || a.Artist != "旧歌手" {
		t.Fatalf("albums 未迁移：%#v", got.Albums)
	}
	if a, ok := got.AlbumMeta["m1"]; !ok || a.Name != "更旧的专辑" {
		t.Fatalf("album_meta 未迁移：%#v", got.AlbumMeta)
	}
	assertLegacyBackupAndSchema(t, path)

	// 迁移后继续增量保存，只更新新表，不依赖旧 docs 表。
	next := got.Clone()
	recObj := codec.Obj(next.Tracks["old"])
	recObj["title"] = "新歌"
	next.Tracks["old"] = codec.TrackFromObj(recObj)
	if err := (&sqliteRepo{path: path, jsonPath: repo.jsonPath}).Save(got, next); err != nil {
		t.Fatalf("save after migration: %v", err)
	}
	reloaded, err := (&sqliteRepo{path: path, jsonPath: repo.jsonPath}).Load()
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.Tracks["old"].Title != "新歌" {
		t.Fatalf("迁移后保存未生效：%#v", codec.Obj(reloaded.Tracks["old"]))
	}
}

func assertLegacyBackupAndSchema(t *testing.T, path string) {
	t.Helper()
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	var ver, oldRows, trackRows int
	if err := raw.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil || ver != sqliteSchemaVersion {
		t.Fatalf("user_version 应为 %d：ver=%d err=%v", sqliteSchemaVersion, ver, err)
	}
	if err := raw.QueryRow(`SELECT COUNT(*) FROM docs`).Scan(&oldRows); err != nil || oldRows != 3 {
		t.Fatalf("旧 docs 应保留作回滚依据：rows=%d err=%v", oldRows, err)
	}
	if err := raw.QueryRow(`SELECT COUNT(*) FROM tracks`).Scan(&trackRows); err != nil || trackRows != 1 {
		t.Fatalf("新 tracks 应有 1 行：rows=%d err=%v", trackRows, err)
	}
}

package store

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func seedPageTestRepo(t *testing.T) *sqliteRepo {
	t.Helper()
	dir := t.TempDir()
	repo := &sqliteRepo{path: filepath.Join(dir, "tracks.sqlite"), jsonPath: filepath.Join(dir, "tracks.json")}
	src := model.LibraryFromObj(core.Obj{
		"tracks": core.Obj{
			"k1": core.Obj{"id": "id1", "path": "/m/1.flac", "title": "七里香", "artist": "周杰伦", "album_id": "al1", "album_name": "七里香", "album_dir": "/music/华语/周杰伦/七里香", "disc": "1", "track_no": "1", "lossless": core.Obj{"level": "ok"}},
			"k2": core.Obj{"id": "id2", "path": "/m/2.mp3", "title": "双截棍", "artist": "周杰伦", "album_id": "al2", "album_name": "范特西", "album_dir": "/music/华语/周杰伦/范特西", "disc": "1", "track_no": "2", "issues": []interface{}{core.Obj{"code": "fake_lossless", "level": "high"}}},
			"k3": core.Obj{"id": "id3", "path": "/m/3.flac", "title": "Song A", "artist": "Artist", "album_id": "al3", "album_name": "AlbumA", "album_dir": "/music/欧美/Artist/AlbumA", "lossless": core.Obj{"level": "suspect"}},
			"k4": core.Obj{"id": "id4", "path": "/m/4.flac", "title": "无检测", "artist": "歌手B", "album_id": "al4", "album_name": "AlbumB", "album_dir": "/music/华语/其他/AlbumB", "lossless": core.Obj{"level": "unknown"}},
			"k5": core.Obj{"id": "id5", "path": "/m/5.flac", "title": "100%_test lyric", "artist": "歌手C", "album_id": "al5", "album_name": "范特西", "album_dir": "/music/华语/周杰伦/范特西/extra", "disc": "1", "track_no": "10"},
		},
		"albums": core.Obj{}, "album_meta": core.Obj{},
	})
	if err := repo.Save(nil, src); err != nil {
		t.Fatalf("save: %v", err)
	}
	return repo
}

func TestQueryTrackPageFiltersAndPaging(t *testing.T) {
	repo := seedPageTestRepo(t)
	res, err := repo.queryTrackPage(TrackPageQuery{Dir: "/music/华语/", Page: 1, PageSize: 2, WithLossless: true})
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	if res.Total != 4 || len(res.Tracks) != 2 || !res.HasMore {
		t.Fatalf("分页结果不对：total=%d len=%d hasMore=%v", res.Total, len(res.Tracks), res.HasMore)
	}
	if res.LosslessCounts == nil || res.LosslessCounts.Real != 1 || res.LosslessCounts.Fake != 1 || res.LosslessCounts.Unchecked != 2 {
		t.Fatalf("无损计数不对：%+v", res.LosslessCounts)
	}
	res3, err := repo.queryTrackPage(TrackPageQuery{Dir: "music/华语", Page: 3, PageSize: 2})
	if err != nil {
		t.Fatalf("page3: %v", err)
	}
	if res3.Total != 4 || len(res3.Tracks) != 0 || res3.HasMore {
		t.Fatalf("越界页应为空：total=%d len=%d hasMore=%v", res3.Total, len(res3.Tracks), res3.HasMore)
	}
	fake, err := repo.queryTrackPage(TrackPageQuery{Lossless: "fake"})
	if err != nil || fake.Total != 1 || core.Str(fake.Tracks[0]["id"]) != "id2" {
		t.Fatalf("fake 筛选不对：err=%v total=%d %#v", err, fake.Total, fake.Tracks)
	}
	unchecked, err := repo.queryTrackPage(TrackPageQuery{Lossless: "unchecked"})
	if err != nil || unchecked.Total != 2 {
		t.Fatalf("unchecked 筛选不对：err=%v total=%d", err, unchecked.Total)
	}
	lit, err := repo.queryTrackPage(TrackPageQuery{Q: "100%_"})
	if err != nil || lit.Total != 1 || core.Str(lit.Tracks[0]["id"]) != "id5" {
		t.Fatalf("LIKE 通配符转义失效：err=%v total=%d", err, lit.Total)
	}
}

func TestQueryTrackPageIDsOnly(t *testing.T) {
	repo := seedPageTestRepo(t)
	res, err := repo.queryTrackPage(TrackPageQuery{Dir: "/music/华语", IDsOnly: true})
	if err != nil {
		t.Fatalf("ids: %v", err)
	}
	if res.Total != 4 || len(res.Tracks) != 4 {
		t.Fatalf("全选 ID 数量不对：%d/%d", res.Total, len(res.Tracks))
	}
	for _, r := range res.Tracks {
		if core.Str(r["id"]) == "" || core.Str(r["album_dir"]) == "" {
			t.Fatalf("ID 结果缺字段：%#v", r)
		}
	}
}

func TestSQLiteMigratesV2LosslessColumn(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tracks.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	oldSchema := strings.Replace(sqlSchemaV2, "  lossless_level TEXT,\n", "", 1)
	if _, err := db.Exec(oldSchema); err != nil {
		_ = db.Close()
		t.Fatalf("old schema: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO tracks(tkey,extra_json) VALUES('k1','{"lossless":{"level":"ok"}}')`); err != nil {
		_ = db.Close()
		t.Fatalf("insert: %v", err)
	}
	if _, err := db.Exec(`PRAGMA user_version = 2`); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	_ = db.Close()
	repo := &sqliteRepo{path: path, jsonPath: filepath.Join(dir, "tracks.json")}
	if err := repo.open(); err != nil {
		t.Fatalf("open v2: %v", err)
	}
	defer repo.Close()
	var lv string
	var ver int
	if err := repo.db.QueryRow(`SELECT COALESCE(lossless_level,'') FROM tracks WHERE tkey='k1'`).Scan(&lv); err != nil {
		t.Fatalf("read level: %v", err)
	}
	if err := repo.db.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil {
		t.Fatal(err)
	}
	if lv != "ok" || ver != sqliteSchemaVersion {
		t.Fatalf("v2 升级未回填：level=%q version=%d", lv, ver)
	}
}

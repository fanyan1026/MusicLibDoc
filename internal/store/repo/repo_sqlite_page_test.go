package repo

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func seedPageTestRepo(t *testing.T) *sqliteRepo {
	t.Helper()
	dir := t.TempDir()
	repo := &sqliteRepo{path: filepath.Join(dir, "tracks.sqlite"), jsonPath: filepath.Join(dir, "tracks.json")}
	src := codec.LibraryFromObj(map[string]any{
		"tracks": map[string]any{
			"k1": map[string]any{"id": "id1", "path": "/m/1.flac", "title": "七里香", "artist": "周杰伦", "album_id": "al1", "album_name": "七里香", "album_dir": "/music/华语/周杰伦/七里香", "disc": "1", "track_no": "1", "lossless": map[string]any{"level": "ok"}},
			"k2": map[string]any{"id": "id2", "path": "/m/2.mp3", "title": "双截棍", "artist": "周杰伦", "album_id": "al2", "album_name": "范特西", "album_dir": "/music/华语/周杰伦/范特西", "disc": "1", "track_no": "2", "issues": []interface{}{map[string]any{"code": "fake_lossless", "level": "high"}}},
			"k3": map[string]any{"id": "id3", "path": "/m/3.flac", "title": "Song A", "artist": "Artist", "album_id": "al3", "album_name": "AlbumA", "album_dir": "/music/欧美/Artist/AlbumA", "lossless": map[string]any{"level": "suspect"}},
			"k4": map[string]any{"id": "id4", "path": "/m/4.flac", "title": "无检测", "artist": "歌手B", "album_id": "al4", "album_name": "AlbumB", "album_dir": "/music/华语/其他/AlbumB", "lossless": map[string]any{"level": "unknown"}},
			"k5": map[string]any{"id": "id5", "path": "/m/5.flac", "title": "100%_test lyric", "artist": "歌手C", "album_id": "al5", "album_name": "范特西", "album_dir": "/music/华语/周杰伦/范特西/extra", "disc": "1", "track_no": "10"},
		},
		"albums": map[string]any{}, "album_meta": map[string]any{},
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
	if err != nil || fake.Total != 1 || fake.Tracks[0].ID != "id2" {
		t.Fatalf("fake 筛选不对：err=%v total=%d %#v", err, fake.Total, fake.Tracks)
	}
	unchecked, err := repo.queryTrackPage(TrackPageQuery{Lossless: "unchecked"})
	if err != nil || unchecked.Total != 2 {
		t.Fatalf("unchecked 筛选不对：err=%v total=%d", err, unchecked.Total)
	}
	lit, err := repo.queryTrackPage(TrackPageQuery{Q: "100%_"})
	if err != nil || lit.Total != 1 || lit.Tracks[0].ID != "id5" {
		t.Fatalf("LIKE 通配符转义失效：err=%v total=%d", err, lit.Total)
	}
}

func TestQueryTrackPageReportsSkippedCorruptRowsAcrossPages(t *testing.T) {
	// k2 按排序落在中间页，k3 落在最后一页：两处都要能正确报告跳过且不误导翻页。
	for _, badKey := range []string{"k2", "k3"} {
		t.Run(badKey, func(t *testing.T) {
			repo := seedPageTestRepo(t)
			db, err := sql.Open("sqlite", repo.path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`UPDATE tracks SET extra_json='{bad' WHERE tkey=?`, badKey); err != nil {
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			repo = &sqliteRepo{path: repo.path, jsonPath: repo.jsonPath}
			seen, skipped := 0, 0
			for page := 1; page <= 3; page++ {
				res, err := repo.queryTrackPage(TrackPageQuery{Page: page, PageSize: 2})
				if err != nil {
					t.Fatalf("page %d: %v", page, err)
				}
				if res.Total != 5 {
					t.Fatalf("page %d total 应为原始行数 5，实际 %d", page, res.Total)
				}
				if page == 3 && len(res.Tracks) == 0 && res.HasMore {
					t.Fatalf("最后一页坏行被跳过时不应再显示还有下一页")
				}
				seen += len(res.Tracks)
				skipped += res.Skipped
				wantMore := page < 3
				if res.HasMore != wantMore {
					t.Fatalf("page %d has_more=%v，期望 %v（不能因坏行多翻一页）", page, res.HasMore, wantMore)
				}
			}
			if seen != 4 || skipped != 1 {
				t.Fatalf("三页合计应看到 4 首并报告 1 条坏行，实际 seen=%d skipped=%d", seen, skipped)
			}
		})
	}
}

// 翻页/切换无损筛选复用 total 与分布缓存；仓库发生写入后缓存必须失效。
func TestQueryTrackPageCacheInvalidatedAfterWrite(t *testing.T) {
	repo := seedPageTestRepo(t)
	q := TrackPageQuery{Dir: "/music/华语/", Page: 1, PageSize: 2, WithLossless: true}
	first, err := repo.queryTrackPage(q)
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	if first.Total != 4 || first.LosslessCounts == nil || first.LosslessCounts.Real != 1 {
		t.Fatalf("first page 统计不对：%+v %+v", first, first.LosslessCounts)
	}
	q.Page = 2
	second, err := repo.queryTrackPage(q)
	if err != nil {
		t.Fatalf("second page: %v", err)
	}
	if second.Total != first.Total || second.LosslessCounts == nil || *second.LosslessCounts != *first.LosslessCounts {
		t.Fatalf("翻页应复用同一份统计：first=%+v second=%+v", first.LosslessCounts, second.LosslessCounts)
	}
	fake, err := repo.queryTrackPage(TrackPageQuery{Dir: "/music/华语/", Lossless: "fake", WithLossless: true})
	if err != nil || fake.Total != 1 || len(fake.Tracks) != 1 || fake.Tracks[0].ID != "id2" {
		t.Fatalf("无损筛选应直接用分布得 total：err=%v total=%d tracks=%#v", err, fake.Total, fake.Tracks)
	}
	ch := newChange()
	ch.DelTrack("k1")
	if err := repo.SaveChange(nil, ch); err != nil {
		t.Fatalf("delete k1: %v", err)
	}
	third, err := repo.queryTrackPage(TrackPageQuery{Dir: "/music/华语/", Page: 1, PageSize: 2, WithLossless: true})
	if err != nil {
		t.Fatalf("after write: %v", err)
	}
	if third.Total != 3 || third.LosslessCounts == nil || third.LosslessCounts.Real != 0 {
		t.Fatalf("写入后分页缓存未失效：total=%d counts=%+v", third.Total, third.LosslessCounts)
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
		if r.ID == "" || r.AlbumDir == "" {
			t.Fatalf("ID 结果缺字段：%#v", codec.Obj(r))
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

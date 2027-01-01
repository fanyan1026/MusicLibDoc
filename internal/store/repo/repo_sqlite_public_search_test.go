package repo

import (
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func TestPublicSearchExcludesPathAndIgnoresDir(t *testing.T) {
	dir := t.TempDir()
	repo := &sqliteRepo{path: filepath.Join(dir, "tracks.sqlite"), jsonPath: filepath.Join(dir, "tracks.json")}
	lib := codec.LibraryFromObj(map[string]any{
		"tracks": map[string]any{
			"k1": map[string]any{
				"id": "id1", "path": "/vol1/secret-root/artist/song.flac",
				"title": "Moonlight", "artist": "Beethoven", "album_name": "Sonata",
				"album_dir": "/vol1/secret-root/artist",
			},
			"k2": map[string]any{
				"id": "id2", "path": "/vol1/other/foo.flac",
				"title": "Sunrise", "artist": "Bach", "album_name": "Etude",
				"album_dir": "/vol1/other",
			},
		},
		"albums": map[string]any{}, "album_meta": map[string]any{},
	})
	if err := repo.Save(nil, lib); err != nil {
		t.Fatalf("save: %v", err)
	}

	adminPath, err := repo.queryTrackPage(TrackPageQuery{Q: "secret-root", Page: 1, PageSize: 10})
	if err != nil || adminPath.Total != 1 {
		t.Fatalf("管理员按路径搜索应命中 1 首：total=%d err=%v", adminPath.Total, err)
	}
	publicPath, err := repo.queryTrackPage(TrackPageQuery{Q: "secret-root", PublicSearch: true, Page: 1, PageSize: 10})
	if err != nil || publicPath.Total != 0 {
		t.Fatalf("访客搜索不应匹配 path 片段：total=%d err=%v", publicPath.Total, err)
	}
	// 关键词长度 >=3 会走 FTS 候选集，公开列过滤仍必须生效。
	if ready := repo.trackFTSReady(); ready {
		ftsPath, ferr := repo.queryTrackPage(TrackPageQuery{Q: "secret", PublicSearch: true, Page: 1, PageSize: 10})
		if ferr != nil || ftsPath.Total != 0 {
			t.Fatalf("FTS 路径下访客搜索也不应匹配 path：total=%d err=%v", ftsPath.Total, ferr)
		}
	}
	publicTitle, err := repo.queryTrackPage(TrackPageQuery{Q: "moonlight", PublicSearch: true, Page: 1, PageSize: 10})
	if err != nil || publicTitle.Total != 1 || len(publicTitle.Tracks) != 1 || publicTitle.Tracks[0].ID != "id1" {
		t.Fatalf("访客仍应能按公开字段搜索：total=%d tracks=%#v err=%v", publicTitle.Total, publicTitle.Tracks, err)
	}
	if adminDir, derr := repo.queryTrackPage(TrackPageQuery{Dir: "/vol1/secret-root", Page: 1, PageSize: 10}); derr != nil || adminDir.Total != 1 {
		t.Fatalf("管理员目录过滤应命中 1 首：total=%d err=%v", adminDir.Total, derr)
	}
	publicDir, err := repo.queryTrackPage(TrackPageQuery{Dir: "/vol1/secret-root", PublicSearch: true, Page: 1, PageSize: 10})
	if err != nil || publicDir.Total != 2 {
		t.Fatalf("访客查询应忽略 Dir 过滤，不能反推目录范围：total=%d err=%v", publicDir.Total, err)
	}
	if idsOnly, ierr := repo.queryTrackPage(TrackPageQuery{Q: "secret-root", PublicSearch: true, IDsOnly: true, Page: 1, PageSize: 10}); ierr != nil || idsOnly.Total != 0 {
		t.Fatalf("ids_only 同样不能按 path 命中：total=%d err=%v", idsOnly.Total, ierr)
	}
	if err := repo.Close(); err != nil {
		t.Fatal(err)
	}

	// JSON 内存回退路径必须与 SQLite 同口径。
	memPath := queryTracksMemory(lib, TrackPageQuery{Q: "secret-root", PublicSearch: true, Page: 1, PageSize: 10}, TrackPageResult{Page: 1, PageSize: 10})
	if memPath.Total != 0 {
		t.Fatalf("内存回退的访客搜索不应匹配 path：total=%d", memPath.Total)
	}
	memTitle := queryTracksMemory(lib, TrackPageQuery{Q: "beethoven", PublicSearch: true, Page: 1, PageSize: 10}, TrackPageResult{Page: 1, PageSize: 10})
	if memTitle.Total != 1 || len(memTitle.Tracks) != 1 || memTitle.Tracks[0].ID != "id1" {
		t.Fatalf("内存回退的访客搜索应匹配公开字段：total=%d tracks=%#v", memTitle.Total, memTitle.Tracks)
	}
	memDir := queryTracksMemory(lib, TrackPageQuery{Dir: "/vol1/secret-root", PublicSearch: true, Page: 1, PageSize: 10}, TrackPageResult{Page: 1, PageSize: 10})
	if memDir.Total != 2 {
		t.Fatalf("内存回退的访客查询应忽略 Dir：total=%d", memDir.Total)
	}
	sample := model.Track{Title: "Moonlight", Path: "/vol1/secret-root/song.flac"}
	if matchBaseTrack(sample, "", "secret", true) {
		t.Fatal("公开匹配不应命中 path")
	}
	if !matchBaseTrack(sample, "", "secret", false) {
		t.Fatal("管理员匹配仍应命中 path")
	}
}

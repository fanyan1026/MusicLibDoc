package app

import (
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestTracksPageViewerPublicSearchHidesPathAndDir(t *testing.T) {
	musicRoot := t.TempDir()
	useTempConfig(t, map[string]any{"music_dirs": []string{musicRoot}})
	secretDir := filepath.Join(musicRoot, "secret-album")
	tracks := map[string]model.Track{
		"k1": codec.TrackFromObj(map[string]any{
			"id": "id1", "path": filepath.Join(secretDir, "moonlight.flac"),
			"title": "Moonlight", "artist": "Beethoven", "album_name": "Sonata",
			"album_dir": secretDir,
		}),
		"k2": codec.TrackFromObj(map[string]any{
			"id": "id2", "path": filepath.Join(musicRoot, "other", "sunrise.flac"),
			"title": "Sunrise", "artist": "Bach", "album_name": "Etude",
			"album_dir": filepath.Join(musicRoot, "other"),
		}),
	}
	if err := store.DbChange(func(_ *model.Library, ch *store.Change) {
		ch.DropTable("tracks")
		for k, tr := range tracks {
			ch.SetTrack(k, tr)
		}
	}); err != nil {
		t.Fatal(err)
	}
	svc := New().Catalog

	viewerPath, err := svc.TracksPage(true, store.TrackPageQuery{Q: "secret-album", Page: 1, PageSize: 10})
	if err != nil || viewerPath.Total != 0 {
		t.Fatalf("访客按目录名搜索不应命中 path：total=%d err=%v", viewerPath.Total, err)
	}
	viewerTitle, err := svc.TracksPage(true, store.TrackPageQuery{Q: "moonlight", Page: 1, PageSize: 10})
	if err != nil || viewerTitle.Total != 1 || len(viewerTitle.Tracks) != 1 || viewerTitle.Tracks[0].ID != "id1" {
		t.Fatalf("访客应能按公开字段搜索：total=%d tracks=%#v err=%v", viewerTitle.Total, viewerTitle.Tracks, err)
	}
	viewerDir, err := svc.TracksPage(true, store.TrackPageQuery{Dir: secretDir, Page: 1, PageSize: 10})
	if err != nil || viewerDir.Total != 2 {
		t.Fatalf("访客目录过滤应被忽略：total=%d err=%v", viewerDir.Total, err)
	}
	adminPath, err := svc.TracksPage(false, store.TrackPageQuery{Q: "secret-album", Page: 1, PageSize: 10})
	if err != nil || adminPath.Total != 1 {
		t.Fatalf("管理员仍可按路径搜索：total=%d err=%v", adminPath.Total, err)
	}
}

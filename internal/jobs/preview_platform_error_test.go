package jobs

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/match"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
)

func TestPreviewPlatformErrorNotCached(t *testing.T) {
	libraryWithMusicDir(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	orig := provider.NeteaseHosts
	provider.NeteaseHosts = []string{srv.URL}
	t.Cleanup(func() { provider.NeteaseHosts = orig })

	rec := map[string]any{
		"id": "t-preview-err", "album_id": "a-preview-err", "title": "歌", "name": "歌",
		"duration": 200.0, "track_no": "01",
	}
	if err := saveTestTrackObjs([]map[string]any{rec}, nil); err != nil {
		t.Fatal(err)
	}
	track := codec.TrackFromObj(rec)
	meta := map[string]model.Album{"a-preview-err": {
		PlatformID: "100", Source: "网易云", Manual: true,
		Extra: map[string]any{
			"songs":      []interface{}{"歌"},
			"songs_meta": []interface{}{map[string]any{"id": "9001", "name": "歌", "duration": 200.0}},
		},
	}}
	item := previewOneTrackWithRepo(track, testRuntime(nil), meta, match.AlbumMeta{}, false, library.Tracks)
	if item.Action != "no_candidate" || item.ReasonCode != "platform_error" || !strings.Contains(item.Reason, "重试") {
		t.Fatalf("平台直取错误必须标记可重试的 platform_error：%+v", item)
	}
	if previewCacheable([]trackPreviewItem{item}, testRuntime(nil)) {
		t.Fatal("含平台错误的预览不应写入缓存")
	}
	if previewCacheable([]trackPreviewItem{{ReasonCode: "album_slot_missing"}}, testRuntime(nil)) != true {
		t.Fatal("没有瞬时错误的预览应允许缓存")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rt := provider.NewRuntime(nil).WithContext(ctx)
	if previewCacheable(nil, rt) {
		t.Fatal("已取消任务的预览不应写入缓存")
	}
}

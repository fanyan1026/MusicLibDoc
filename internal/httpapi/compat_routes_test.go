package httpapi

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestTrackOneCompatibilityRoute(t *testing.T) {
	httpapiEnv(t)
	stubLibrary(t)

	dir := t.TempDir()
	path := filepath.Join(dir, "晴天.flac")
	id := "compat-track-one"
	if err := saveHTTPTestTracks([]map[string]any{{
		"id": id, "name": "晴天", "path": path, "album_dir": dir, "lrc_path": filepath.Join(dir, "晴天.lrc"),
		"verify": map[string]any{},
	}}, nil); err != nil {
		t.Fatalf("造曲库失败：%v", err)
	}
	t.Cleanup(func() {
		_ = store.UpdateTracksChange(func(_ map[string]model.Track, ch *store.Change) { ch.DelTrack(id) })
	})

	rec := serveAdmin(t, http.MethodGet, "/api/track?id="+id, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("管理员查询单曲应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	var body struct {
		OK    bool           `json:"ok"`
		Track map[string]any `json:"track"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("单曲响应应为 JSON：%v", err)
	}
	if !body.OK || core.Str(body.Track["id"]) != id || core.Str(body.Track["path"]) != path {
		t.Fatalf("单曲响应字段不对：%v", body)
	}
	if _, has := body.Track["verify"]; has {
		t.Fatalf("/api/track 对空 verify 应保持旧 omitted 语义：%v", body.Track)
	}

	viewer := viewerGet(t, "/api/track?id="+id)
	if viewer.Code != http.StatusOK {
		t.Fatalf("访客查询单曲应 200，实际 %d：%s", viewer.Code, viewer.Body.String())
	}
	var viewerBody struct {
		Track map[string]any `json:"track"`
	}
	if err := json.Unmarshal(viewer.Body.Bytes(), &viewerBody); err != nil {
		t.Fatalf("访客单曲响应应为 JSON：%v", err)
	}
	if _, has := viewerBody.Track["path"]; has {
		t.Fatalf("访客响应不应泄露 path：%v", viewerBody.Track)
	}
}

func TestTrackOneViewerMasksVerifyComparePaths(t *testing.T) {
	httpapiEnv(t)
	stubLibrary(t)

	dir := t.TempDir()
	id := "compat-viewer-verify"
	if err := saveHTTPTestTracks([]map[string]any{{
		"id": id, "name": "夜曲", "path": filepath.Join(dir, "夜曲.flac"), "album_dir": dir,
		"verify": map[string]any{
			"status": "warn",
			"detail": "核对 /vol1/1000/music/a/01.lrc 不一致",
			"extra": map[string]any{
				"target_lrc": "/vol1/1000/music/a/01.lrc",
				"spaced":     "/vol1/1000/My Music/Album/02.flac",
			},
		},
		"compare": map[string]any{"verdict": "diff", "detail": "比对 /vol1/1000/My Music/Album/01.flac 不一致"},
	}}, nil); err != nil {
		t.Fatalf("造曲库失败：%v", err)
	}
	t.Cleanup(func() {
		_ = store.UpdateTracksChange(func(_ map[string]model.Track, ch *store.Change) { ch.DelTrack(id) })
	})

	admin := serveAdmin(t, http.MethodGet, "/api/track?id="+id, "")
	if admin.Code != http.StatusOK || !strings.Contains(admin.Body.String(), "/vol1/1000/music/a/01.lrc") {
		t.Fatalf("管理员应能看到完整核对细节，实际 %d：%s", admin.Code, admin.Body.String())
	}
	viewer := viewerGet(t, "/api/track?id="+id)
	if viewer.Code != http.StatusOK {
		t.Fatalf("访客查询单曲应 200，实际 %d：%s", viewer.Code, viewer.Body.String())
	}
	if strings.Contains(viewer.Body.String(), "/vol1/1000") || strings.Contains(viewer.Body.String(), "My Music") {
		t.Fatalf("访客响应不应通过 verify/compare 泄露绝对路径：%s", viewer.Body.String())
	}
	if !strings.Contains(viewer.Body.String(), "01.lrc") || !strings.Contains(viewer.Body.String(), "02.flac") {
		t.Fatalf("访客响应应保留脱敏后的文件名：%s", viewer.Body.String())
	}
}

func TestCoverGCStatusRejectsViewer(t *testing.T) {
	httpapiEnv(t)
	authConfig(t)
	rec := viewerGet(t, "/api/cover/gc/status")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("只读访客查询缓存维护状态应 403，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if code := decodeErrCode(t, rec); code != "viewer_cover_status_denied" {
		t.Fatalf("code 应为 viewer_cover_status_denied，实际 %q", code)
	}
}

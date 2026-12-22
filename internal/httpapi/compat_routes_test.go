package httpapi

import (
	"encoding/json"
	"net/http"
	"path/filepath"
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

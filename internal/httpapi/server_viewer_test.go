package httpapi

// 只读接口的路径脱敏与 ETag 用户维度回归。

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func viewerReq(uid string, admin bool) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/api/organize/preview", nil)
	r = r.WithContext(context.WithValue(r.Context(), gatewayCtxKey{}, true))
	if uid != "" {
		r.Header.Set("X-Trim-Userid", uid)
	}
	if admin {
		r.Header.Set("X-Trim-Isadmin", "1")
	}
	return r
}

func TestViewerPathRedaction(t *testing.T) {
	viewer := viewerReq("1000", false)
	if got := viewerPath(viewer, "/vol1/1000/音乐/华语/周杰伦/2005 - 十一月的萧邦/09 - 发如雪.flac"); got != "09 - 发如雪.flac" {
		t.Fatalf("访客应只拿到文件名，实际 %q", got)
	}
	if got := viewerPath(viewer, ""); got != "" {
		t.Fatalf("空路径不该被变成 %q", got)
	}
	admin := viewerReq("1000", true)
	full := "/vol1/1000/音乐/a.flac"
	if got := viewerPath(admin, full); got != full {
		t.Fatalf("管理员应拿到完整路径，实际 %q", got)
	}
	local := httptest.NewRequest(http.MethodGet, "/api/organize/preview", nil)
	if got := viewerPath(local, full); got != full {
		t.Fatalf("本机直连应拿到完整路径，实际 %q", got)
	}
}

func TestMaskViewerPaths(t *testing.T) {
	viewer := viewerReq("1000", false)
	o := map[string]any{"src": "/inbox/a.flac", "dst": "/lib/b.flac", "dir": "/lib/album", "name": "b.flac"}
	got := maskViewerPaths(viewer, o, "src", "dst", "dir")
	if got["src"] != "a.flac" || got["dst"] != "b.flac" || got["dir"] != "album" {
		t.Fatalf("路径字段未脱敏：%v", got)
	}
	if got["name"] != "b.flac" {
		t.Fatal("非路径字段不该被改动")
	}
	if o["src"] != "/inbox/a.flac" {
		t.Fatal("脱敏不能就地改写入参，否则缓存视图会被永久污染")
	}

	admin := map[string]any{"src": "/inbox/a.flac", "dst": "/lib/b.flac"}
	if got := maskViewerPaths(viewerReq("1000", true), admin, "src", "dst"); got["src"] != "/inbox/a.flac" {
		t.Fatal("管理员不该被脱敏")
	}
}

func TestETagUserDimension(t *testing.T) {
	if got := etagUser(viewerReq("1001", false)); got != "u1001" {
		t.Fatalf("网关用户应带用户维度，实际 %q", got)
	}
	if got := etagUser(viewerReq("1001", true)); got != "u1001" {
		t.Fatalf("管理员也应按用户区分，实际 %q", got)
	}
	if got := etagUser(httptest.NewRequest(http.MethodGet, "/api/tracks", nil)); got != "" {
		t.Fatalf("本机直连不应带用户维度，实际 %q", got)
	}
}

func TestMaskOrganizePreviewItemsRedactsNotesAndReason(t *testing.T) {
	src := "/vol1/1000/inbox/01 - 晴天.flac"
	dst := "/vol1/1000/music/周杰伦/七里香/01 - 晴天.flac"
	item := app.OrganizePreviewItem{
		Src: src, Dst: dst, Dir: "/vol1/1000/music/周杰伦/七里香",
		Reason:  "读取标签失败：open " + src + ": permission denied",
		Notes:   []string{"读取标签失败：无法读取 " + src, "跳过目录 " + dst},
		DirHint: "复用 " + "/vol1/1000/music/周杰伦/七里香",
		Reused:  "/vol1/1000/music/周杰伦/七里香",
	}
	got := maskOrganizePreviewItems(viewerReq("1000", false), []app.OrganizePreviewItem{item})
	if len(got) != 1 {
		t.Fatalf("应返回 1 条：%v", got)
	}
	for _, field := range []string{got[0].Reason, got[0].DirHint, got[0].Reused, strings.Join(got[0].Notes, "|")} {
		if strings.Contains(field, "/vol1") {
			t.Fatalf("访客预览备注/原因仍泄露绝对路径：%q", field)
		}
	}
	if !strings.Contains(got[0].Reason, "01 - 晴天.flac") || len(got[0].Notes) != 2 || !strings.Contains(got[0].Notes[0], "01 - 晴天.flac") {
		t.Fatalf("脱敏后应保留文件名便于辨认：%+v", got[0])
	}
	// 返回副本不能污染原始条目（调用方缓存/后续管理员视图会复用）。
	if !strings.Contains(item.Reason, "/vol1") || !strings.Contains(item.Notes[0], "/vol1") {
		t.Fatalf("脱敏不能原地修改入参：%+v", item)
	}
	admin := maskOrganizePreviewItems(viewerReq("1000", true), []app.OrganizePreviewItem{item})
	if admin[0].Reason != item.Reason || admin[0].Notes[0] != item.Notes[0] {
		t.Fatalf("管理员预览不应被脱敏：%+v", admin[0])
	}
}

func TestTracksPageErrorMasksViewerDetail(t *testing.T) {
	err := errors.New("open /vol1/1000/app/data/library.db: database is locked")
	viewerRec := httptest.NewRecorder()
	writeTracksPageError(viewerRec, viewerReq("1000", false), err)
	if viewerRec.Code != http.StatusInternalServerError {
		t.Fatalf("应返回 500，实际 %d", viewerRec.Code)
	}
	if strings.Contains(viewerRec.Body.String(), "/vol1") || strings.Contains(viewerRec.Body.String(), "library.db") {
		t.Fatalf("访客错误响应泄露数据库路径：%s", viewerRec.Body.String())
	}
	var viewerBody errorResponse
	if err := json.Unmarshal(viewerRec.Body.Bytes(), &viewerBody); err != nil {
		t.Fatalf("错误响应应为 JSON：%v", err)
	}
	if viewerBody.Code != "tracks_query_failed" {
		t.Fatalf("访客应拿到稳定错误码，实际：%+v", viewerBody)
	}
	params, ok := viewerBody.Params.(map[string]interface{})
	if !ok || len(params) != 1 || core.Str(params["detail_code"]) != core.InternalDetailCode {
		t.Fatalf("访客只能拿到 detail_code 兜底，不能带底层错误参数：%+v", viewerBody)
	}
	if strings.Contains(viewerRec.Body.String(), "library.db") || strings.Contains(viewerRec.Body.String(), "/vol1") {
		t.Fatalf("访客错误参数泄露内部诊断：%s", viewerRec.Body.String())
	}

	adminRec := httptest.NewRecorder()
	writeTracksPageError(adminRec, viewerReq("1000", true), err)
	if !strings.Contains(adminRec.Body.String(), "/vol1/1000/app/data/library.db") {
		t.Fatalf("管理员仍应看到完整错误便于排查：%s", adminRec.Body.String())
	}
}

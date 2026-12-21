package httpapi

// 专辑版本查询的访客闸门与排队上限。
//
// 每次调用都会起一个「串行打多平台」的后台任务：只读访客若能反复触发，
// 既占满队列把管理员扫描排到队尾，也是一条免登录的出口。
// 接口只收 POST（顶层 postOnlyAPIs 拦 GET），参数在 body 里。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
)

func TestAlbumVersionsRejectsViewer(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/album/versions", strings.NewReader(`{"album_id":"a1"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Trim-Userid", "1001")
	req = req.WithContext(context.WithValue(req.Context(), gatewayCtxKey{}, true))
	rec := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("只读访客应被拒绝，实际 %d：%s", rec.Code, rec.Body.String())
	}
	// 写接口的访客闸门在 RequireAuth 层先拦下（码是 viewer_forbidden），
	// 处理器里的 GatewayViewer 检查是第二道，正常请求到不了那里。
	if code := decodeErrCode(t, rec); code != "viewer_forbidden" {
		t.Fatalf("错误码应为 viewer_forbidden，实际 %q", code)
	}
}

// GET 会起后台任务、且能被 <img src> 触发：必须在路由层就被 405 拦下。
func TestAlbumVersionsRejectsGet(t *testing.T) {
	rec := serveAdmin(t, http.MethodGet, "/api/album/versions?album_id=a1", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET 应 405，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if allow := rec.Header().Get("Allow"); allow != http.MethodPost {
		t.Fatalf("405 必须带 Allow: POST，实际 %q", allow)
	}
}

func TestAlbumVersionsThrottlesQueue(t *testing.T) {
	// 用阻塞任务把「运行中」占到上限，等价于队列堆满；不直接动 Default 的内部字段。
	gate := make(chan struct{})
	for i := 0; i < 8; i++ {
		j := jobs.Default.NewJob("占位", "album_versions")
		jobs.Default.Submit(j, func(*jobs.Job) { <-gate })
	}
	defer close(gate)
	rec := serveAdmin(t, http.MethodPost, "/api/album/versions", `{"album_id":"a2"}`)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("同类任务已满时应 429，实际 %d：%s", rec.Code, rec.Body.String())
	}
}

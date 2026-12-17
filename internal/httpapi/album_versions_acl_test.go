package httpapi

// 专辑版本查询的访客闸门与排队上限。
//
// 每次调用都会起一个「串行打多平台」的后台任务：只读访客若能反复触发，
// 既占满队列把管理员扫描排到队尾，也是一条免登录的出口。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
)

func TestAlbumVersionsRejectsViewer(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/album/versions?album_id=a1", nil)
	req.Header.Set("X-Trim-Userid", "1001")
	req = req.WithContext(context.WithValue(req.Context(), gatewayCtxKey{}, true))
	rec := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("只读访客应被拒绝，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if code := decodeErrCode(t, rec); code != "viewer_readonly" {
		t.Fatalf("错误码应为 viewer_readonly，实际 %q", code)
	}
}

func TestAlbumVersionsThrottlesQueue(t *testing.T) {
	// 用阻塞任务把「运行中」占到上限，等价于队列堆满；不直接动 Default 的内部字段。
	gate := make(chan struct{})
	for i := 0; i < 8; i++ {
		j := jobs.NewJob("占位", "album_versions")
		jobs.Default.Submit(j, func(*jobs.Job) { <-gate })
	}
	defer close(gate)
	rec := serveAdmin(t, http.MethodGet, "/api/album/versions?album_id=a2", "")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("同类任务已满时应 429，实际 %d：%s", rec.Code, rec.Body.String())
	}
}

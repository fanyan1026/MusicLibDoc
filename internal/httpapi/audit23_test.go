package httpapi

// 审计 23：扫描/整理占用槽位时，单曲重排必须返回 409，且不能抢走别人的槽位。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestRelayoutRefusesWhileScanBusy(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	if !jobs.ScanJobBusy.CompareAndSwap(false, true) {
		t.Fatal("测试前置：扫描槽位应空闲")
	}
	defer jobs.ScanJobBusy.Store(false)

	req := httptest.NewRequest(http.MethodPost, "/api/paths/relayout", strings.NewReader(`{"id":"track-x"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Trim-Userid", "1000")
	req.Header.Set("X-Trim-Isadmin", "1")
	req = req.WithContext(context.WithValue(req.Context(), gatewayCtxKey{}, true))
	rec := httptest.NewRecorder()
	handlePathRelayout(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("扫描占用时重排应返回 409，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if !jobs.ScanJobBusy.Load() {
		t.Fatal("被占用时不得释放别人的扫描槽位")
	}
	if !strings.Contains(rec.Body.String(), "扫描") {
		t.Fatalf("409 文案应说明是扫描/整理占用：%s", rec.Body.String())
	}
}

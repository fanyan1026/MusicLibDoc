package httpapi

// 审计 23：扫描/整理占用槽位时，单曲重排必须返回 409，且不能抢走别人的槽位。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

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

func TestCoverGCStatusIsCheapAndNonBlocking(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	// 空闲：GET 返回 job_busy=false，且不清扫 covers 目录。
	req := httptest.NewRequest(http.MethodGet, "/api/cover/gc/status", nil)
	req.Header.Set("X-Trim-Userid", "1000")
	req.Header.Set("X-Trim-Isadmin", "1")
	req = req.WithContext(context.WithValue(req.Context(), gatewayCtxKey{}, true))
	rec := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"job_busy":false`) {
		t.Fatalf("空闲状态应返回 job_busy=false，实际 %d：%s", rec.Code, rec.Body.String())
	}

	// 任务占用：GET 仍返回 200 + job_busy=true（不能像 POST 那样 409），
	// 前端据此继续轮询而不是把按钮永久锁死。
	if !jobs.ScanJobBusy.CompareAndSwap(false, true) {
		t.Fatal("测试前置：扫描槽位应空闲")
	}
	defer jobs.ScanJobBusy.Store(false)
	rec = httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"job_busy":true`) {
		t.Fatalf("占用状态应返回 job_busy=true，实际 %d：%s", rec.Code, rec.Body.String())
	}
}

func TestCoverGCRefusesWhileScanBusy(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	if !jobs.ScanJobBusy.CompareAndSwap(false, true) {
		t.Fatal("测试前置：扫描槽位应空闲")
	}
	defer jobs.ScanJobBusy.Store(false)

	req := httptest.NewRequest(http.MethodPost, "/api/cover/gc", nil)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Trim-Userid", "1000")
	req.Header.Set("X-Trim-Isadmin", "1")
	req = req.WithContext(context.WithValue(req.Context(), gatewayCtxKey{}, true))
	rec := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("扫描占用时手动清理封面应返回 409，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if !jobs.ScanJobBusy.Load() {
		t.Fatal("409 不得释放正在运行的扫描槽位")
	}
}

// 任务 summary 里的跳过目录只保留前 200 条，完整清单必须能从这里下载到；
// 内容含完整文件系统路径，只读访客不能拿。
func TestScanSkippedDownloadHasFullList(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	skipped := make([]string, 0, 300)
	for i := 0; i < 300; i++ {
		skipped = append(skipped, "/music/locked/dir-"+strconv.Itoa(i))
	}
	jobs.SaveScanDiag("job-scan-1", "手动扫描", skipped, []string{"/music/empty-root"}, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/scan/skipped?job_id=job-scan-1", nil)
	req.Header.Set("X-Trim-Userid", "1000")
	req.Header.Set("X-Trim-Isadmin", "1")
	req = req.WithContext(context.WithValue(req.Context(), gatewayCtxKey{}, true))
	rec := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("下载完整清单应返回 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "/music/locked/dir-299") {
		t.Fatal("第 200 条之后的跳过目录也必须出现在完整清单里")
	}
	if !strings.Contains(body, "/music/empty-root") {
		t.Fatal("可疑空根也应出现在清单里")
	}
	if got := rec.Header().Get("Content-Type"); !strings.Contains(got, "text/plain") {
		t.Fatalf("应以纯文本下载，实际 %q", got)
	}

	// 没有 job_id 时不返回「任意一个任务」的清单，避免手动/自动任务串数据。
	req = httptest.NewRequest(http.MethodGet, "/api/scan/skipped", nil)
	req.Header.Set("X-Trim-Userid", "1000")
	req.Header.Set("X-Trim-Isadmin", "1")
	req = req.WithContext(context.WithValue(req.Context(), gatewayCtxKey{}, true))
	rec = httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("缺少 job_id 应返回 400，实际 %d：%s", rec.Code, rec.Body.String())
	}

	// 已过期/不存在的任务给可读提示，而不是拿出别人的清单。
	req = httptest.NewRequest(http.MethodGet, "/api/scan/skipped?job_id=job-gone", nil)
	req.Header.Set("X-Trim-Userid", "1000")
	req.Header.Set("X-Trim-Isadmin", "1")
	req = req.WithContext(context.WithValue(req.Context(), gatewayCtxKey{}, true))
	rec = httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "过期") {
		t.Fatalf("不存在的任务应提示已过期，实际 %d：%s", rec.Code, rec.Body.String())
	}
}

// 跨客户端占用：/api/jobs 必须暴露后端全局扫描槽位。前端没有跟随别人启动的任务时，
// 只靠本地 watcher 会把「扫描音乐库」放出来，点下去只能拿到 409。
func TestJobsExposesGlobalScanBusy(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	if !jobs.ScanJobBusy.CompareAndSwap(false, true) {
		t.Fatal("测试前置：扫描槽位应空闲")
	}
	defer jobs.ScanJobBusy.Store(false)

	get := func() string {
		req := httptest.NewRequest(http.MethodGet, "/api/jobs", nil)
		req.Header.Set("X-Trim-Userid", "1000")
		req.Header.Set("X-Trim-Isadmin", "1")
		req = req.WithContext(context.WithValue(req.Context(), gatewayCtxKey{}, true))
		rec := httptest.NewRecorder()
		Handler(fstest.MapFS{}).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("/api/jobs 应返回 200，实际 %d：%s", rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}
	if body := get(); !strings.Contains(body, `"scan_busy":true`) {
		t.Fatalf("扫描槽位被占用时应返回 scan_busy=true：%s", body)
	}
	jobs.ScanJobBusy.Store(false)
	if body := get(); !strings.Contains(body, `"scan_busy":false`) {
		t.Fatalf("槽位释放后应返回 scan_busy=false：%s", body)
	}
}

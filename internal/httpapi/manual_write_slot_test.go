package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
)

// 扫描槽位被后台任务占用时，手动写入要短暂等待后返回 409 manual_write_busy，
// 而不是无限挂住，也不能在任务仍占着槽位时直接落盘。
func TestBeginManualWriteTimesOutWhenScanSlotBusy(t *testing.T) {
	oldWait := manualWriteSlotWait
	manualWriteSlotWait = 30 * time.Millisecond
	t.Cleanup(func() { manualWriteSlotWait = oldWait })
	occupyScanSlotForHTTPTest(t, "other")

	s := NewServerWithManager(jobs.NewManager())
	req := httptest.NewRequest(http.MethodPost, "/api/organize/one", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()
	start := time.Now()
	token, err := s.beginManualWriteError(req)
	elapsed := time.Since(start)
	if err == nil || token != 0 {
		t.Fatalf("槽位被占时不应拿到 token：err=%v token=%d", err, token)
	}
	httpkit.WriteHandlerError(rec, err)
	if rec.Code != http.StatusConflict || decodeErrCode(t, rec) != "manual_write_busy" {
		t.Fatalf("应 409 manual_write_busy，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if elapsed < 20*time.Millisecond || elapsed > time.Second {
		t.Fatalf("应在等待上限后返回，实际耗时 %v", elapsed)
	}
}

// 租约已被回收后，handler 的写入前校验必须拒绝继续落盘。
func TestManualWriteLeaseCheckRejectsExpiredToken(t *testing.T) {
	token, ok := jobs.ClaimScanSlot("manual-write")
	if !ok {
		t.Fatal("应能抢到空槽位")
	}
	jobs.ReleaseScanSlot("manual-write", token)
	rec := httptest.NewRecorder()
	if err := manualWriteLeaseError(token); err == nil {
		t.Fatal("已释放的 token 不应通过写入校验")
	} else {
		httpkit.WriteHandlerError(rec, err)
	}
	if rec.Code != http.StatusConflict || decodeErrCode(t, rec) != "manual_write_lease_expired" {
		t.Fatalf("应 409 manual_write_lease_expired，实际 %d：%s", rec.Code, rec.Body.String())
	}
}

// 槽位空闲时立即拿到；释放后下一个请求可再次拿到。
func TestBeginManualWriteClaimsAndReleasesSlot(t *testing.T) {
	s := NewServerWithManager(jobs.NewManager())
	req := httptest.NewRequest(http.MethodPost, "/api/organize/one", strings.NewReader(`{}`))
	rec := httptest.NewRecorder()
	token, err := s.beginManualWriteError(req)
	if err != nil || token == 0 {
		t.Fatalf("槽位空闲应拿到 token：err=%v token=%d body=%s", err, token, rec.Body.String())
	}
	if _, ok := jobs.ClaimScanSlot("probe"); ok {
		t.Fatal("手动写入持有槽位期间其他任务不应抢到")
	}
	jobs.ReleaseScanSlot("manual-write", token)
	again, ok := jobs.ClaimScanSlot("probe")
	if !ok {
		t.Fatal("释放后槽位应可再次占用")
	}
	jobs.ReleaseScanSlot("probe", again)
}

func TestManualWriteAliveFollowsLease(t *testing.T) {
	if manualWriteAlive(true, 0) != nil {
		t.Fatal("dry_run 不应创建预检租约回调")
	}
	token, ok := jobs.ClaimScanSlot("manual-write")
	if !ok {
		t.Fatal("应能抢到空槽位")
	}
	alive := manualWriteAlive(false, token)
	if alive == nil || !alive() {
		t.Fatal("持有租约期间回调应为 true")
	}
	jobs.ReleaseScanSlot("manual-write", token)
	if alive() {
		t.Fatal("租约释放后回调应为 false")
	}
}

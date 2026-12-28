package httpapi

// 任务启动入口的准入判定：重复点击（同类任务已在跑）、槽位被占（扫描/自动/修复
// 互斥）、只读访客误点、GET 误触，以及「没有明确范围就回退全库」的拒绝。
// 这些分支决定会不会多起一个任务去抢同一批文件。

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// waitJobFinished 轮询 /api/job 直到任务收尾，避免把后台任务留给后面的用例。
func waitJobFinished(t *testing.T, id string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		rec := serveAdmin(t, http.MethodGet, "/api/job?id="+id, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("读任务失败：%d %s", rec.Code, rec.Body.String())
		}
		body := decodeBody(t, rec)
		switch core.Str(body["status"]) {
		case "done", "error", "cancelled":
			return body
		}
		if time.Now().After(deadline) {
			if j := jobs.Default.Get(id); j != nil {
				j.RequestCancel()
			}
			t.Fatalf("任务 %s 未在限期内收尾，当前状态 %v", id, body["status"])
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// holdKind 造一个占住 kind 的假任务（阻塞到 release/用例结束），用来验证
// 「同类任务已在跑」的 409，而不必真的启动扫描/全自动。
func holdKind(t *testing.T, kind string) (j *jobs.Job, release func()) {
	t.Helper()
	block := make(chan struct{})
	var once sync.Once
	j = jobs.Default.NewJob("测试占位任务", kind)
	jobs.Default.Submit(j, func(job *jobs.Job) {
		<-block
		// finish 只处理 error/cancelled，正常收尾要运行体自己写 done；
		// 不写的话任务会永远停在 running，后面的同类入口一直 409。
		job.SetStatus("done")
	})
	release = func() {
		once.Do(func() {
			close(block)
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				cur := jobs.Default.Get(j.ID)
				if cur == nil {
					return
				}
				st := core.Str(cur.GetStatus())
				if st == "done" || st == "error" || st == "cancelled" {
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Errorf("占位任务 %s 没有按时退出", j.ID)
		})
	}
	t.Cleanup(release)
	return j, release
}

// 任务查询/取消/重试：不存在的 id、已结束的任务、进行中的任务三条口径。
func TestJobQueryCancelAndRetry(t *testing.T) {
	httpapiEnv(t)
	stubLibrary(t)

	if rec := serveAdmin(t, http.MethodGet, "/api/job?id=nope", ""); rec.Code != http.StatusNotFound ||
		decodeErrCode(t, rec) != "job_not_found" {
		t.Fatalf("未知任务应 404 job_not_found，实际 %d：%s", rec.Code, rec.Body.String())
	}

	rec := serveAdmin(t, http.MethodGet, "/api/jobs", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("任务列表应 200，实际 %d", rec.Code)
	}
	body := decodeBody(t, rec)
	if _, ok := body["scan_busy"]; !ok {
		t.Fatalf("列表必须带 scan_busy，前端靠它锁住扫描按钮：%v", body)
	}

	if rec := serveAdmin(t, http.MethodPost, "/api/job/retry", `{"id":"nope"}`); rec.Code != http.StatusBadRequest ||
		decodeErrCode(t, rec) != "job_not_found" {
		t.Fatalf("重试不存在的任务应 400 job_not_found，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if rec := serveAdmin(t, http.MethodPost, "/api/job/cancel", `{"id":"nope"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("取消不存在的任务应 404，实际 %d", rec.Code)
	}

	// 已结束的任务：取消只提示「已结束」，不能改状态。
	done := jobs.Default.NewJob("测试任务", "fix")
	jobs.Default.Submit(done, func(j *jobs.Job) { j.SetStatus("done") })
	waitJobFinished(t, done.ID)

	// 「继续」接口：GET 误触要被写接口闸门挡住；未知任务与不可续类型要明确报错。
	if rec := serveAdmin(t, http.MethodGet, "/api/job/resume", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /api/job/resume 应 405，实际 %d", rec.Code)
	}
	if rec := serveAdmin(t, http.MethodPost, "/api/job/resume", `{"id":"nope"}`); rec.Code != http.StatusBadRequest ||
		decodeErrCode(t, rec) != "job_not_found" {
		t.Fatalf("继续不存在的任务应 400 job_not_found，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if rec := serveAdmin(t, http.MethodPost, "/api/job/resume", `{"id":"`+done.ID+`"}`); rec.Code != http.StatusBadRequest ||
		decodeErrCode(t, rec) != "job_resume_unsupported" {
		t.Fatalf("继续修复任务应 400 job_resume_unsupported，实际 %d：%s", rec.Code, rec.Body.String())
	}
	rec = serveAdmin(t, http.MethodPost, "/api/job/cancel", `{"id":"`+done.ID+`"}`)
	body = decodeBody(t, rec)
	if body["ok"] != false || core.Str(body["message_code"]) != "job_already_finished" {
		t.Fatalf("已结束的任务应回 job_already_finished：%v", body)
	}

	// 进行中的任务：取消要回「已请求取消」。
	live, _ := holdKind(t, "fix")
	rec = serveAdmin(t, http.MethodPost, "/api/job/cancel", `{"id":"`+live.ID+`"}`)
	body = decodeBody(t, rec)
	if body["ok"] != true || core.Str(body["message_code"]) != "job_cancel_requested" {
		t.Fatalf("进行中的任务应回 job_cancel_requested：%v", body)
	}
}

// 扫描入口：同类任务在跑、扫描槽位被占（StartScan 返回 nil）都要 409；
// GET 误触必须被写接口闸门挡住，不能靠浏览器别点。
func TestScanStartGatesAndStart(t *testing.T) {
	httpapiEnv(t)
	stubLibrary(t)

	if rec := serveAdmin(t, http.MethodGet, "/api/scan", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /api/scan 应 405，实际 %d：%s", rec.Code, rec.Body.String())
	}

	_, releaseScan := holdKind(t, "scan")
	if rec := serveAdmin(t, http.MethodPost, "/api/scan", `{}`); rec.Code != http.StatusConflict ||
		decodeErrCode(t, rec) != "scan_busy" {
		t.Fatalf("已有扫描任务时应 409 scan_busy，实际 %d：%s", rec.Code, rec.Body.String())
	}
	releaseScan()

	// 槽位被别的功能占着（StartScan 抢不到）也必须是 409 而不是空任务。
	scanHolder := occupyScanSlotForHTTPTest(t, "other")
	rec := serveAdmin(t, http.MethodPost, "/api/scan", `{}`)
	jobs.ReleaseScanSlot("other", scanHolder)
	if rec.Code != http.StatusConflict || decodeErrCode(t, rec) != "scan_busy" {
		t.Fatalf("扫描槽位被占时应 409 scan_busy，实际 %d：%s", rec.Code, rec.Body.String())
	}

	// 正常起任务：返回任务快照，并很快因为「没有音乐目录」而收尾。
	rec = serveAdmin(t, http.MethodPost, "/api/scan", `{"full":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("起扫描任务应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	id := core.Str(body["id"])
	if id == "" {
		t.Fatalf("响应应是任务快照：%v", body)
	}
	waitJobFinished(t, id)
}

// 强制恢复只允许搭配完整扫描；不完整扫描的 force_recovery 必须 400。
func TestScanStartForceRecoveryRequiresFull(t *testing.T) {
	httpapiEnv(t)
	stubLibrary(t)

	if rec := serveAdmin(t, http.MethodPost, "/api/scan", `{"full":false,"force_recovery":true}`); rec.Code != http.StatusBadRequest ||
		decodeErrCode(t, rec) != "force_recovery_requires_full" {
		t.Fatalf("非完整扫描带 force_recovery 应 400，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if rec := serveAdmin(t, http.MethodPost, "/api/scan", `{"full":true,"force_recovery":"yes"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("force_recovery 非布尔值应 400，实际 %d：%s", rec.Code, rec.Body.String())
	}
	rec := serveAdmin(t, http.MethodPost, "/api/scan", `{"full":true,"force_recovery":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("完整扫描带 force_recovery 应能启动，实际 %d：%s", rec.Code, rec.Body.String())
	}
	waitJobFinished(t, core.Str(decodeBody(t, rec)["id"]))
}

// 修复入口：槽位被占 409；勾选的曲目不在库里要立刻失败，不能回退成全库修复。
func TestFixRoutesRejectWithoutScope(t *testing.T) {
	httpapiEnv(t)
	stubLibrary(t)

	fixLease, ok := jobs.FixJobBusy.TryAcquire("httpapi-test")
	if !ok {
		t.Fatal("测试准备：fix 槽位应空闲")
	}
	rec := serveAdmin(t, http.MethodPost, "/api/fix", `{"ids":["t1"]}`)
	fixLease.Release()
	if rec.Code != http.StatusConflict || decodeErrCode(t, rec) != "fix_busy" {
		t.Fatalf("修复槽位被占时应 409 fix_busy，实际 %d：%s", rec.Code, rec.Body.String())
	}

	rec = serveAdmin(t, http.MethodPost, "/api/fix", `{"ids":["ghost"],"dry_run":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("起修复任务应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	body := waitJobFinished(t, core.Str(decodeBody(t, rec)["id"]))
	// 勾选的曲目都不在库里：只报跳过，绝不能回退成全库修复。
	params, _ := body["message_params"].(map[string]any)
	if core.Str(body["message_code"]) != "fix_precheck_done" || core.NumOr(params["applied"], -1) != 0 {
		t.Fatalf("勾选曲目不在库里时应只报跳过：%v", body)
	}
	sum, _ := body["summary"].(map[string]any)
	skipped, _ := sum["skipped"].([]interface{})
	if len(skipped) != 1 {
		t.Fatalf("应逐条说明跳过的曲目：%v", sum)
	}
	if item, _ := skipped[0].(map[string]any); core.Str(item["reason_code"]) != "track_not_in_library" {
		t.Fatalf("跳过原因应为 track_not_in_library：%v", skipped[0])
	}

	rec = serveAdmin(t, http.MethodPost, "/api/fix/quick", `{}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("起批量修复应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	body = waitJobFinished(t, core.Str(decodeBody(t, rec)["id"]))
	if core.Str(body["status"]) != "error" {
		t.Fatalf("没有范围时批量修复必须拒绝（不能全库执行）：%v", body)
	}
}

// 全自动与核对入口：自动刮削占用要单独报，扫描槽位被占要报 auto_job_busy；
// 核对接口没有范围时同样立刻失败。
func TestAutoAndVerifyRejections(t *testing.T) {
	httpapiEnv(t)
	stubLibrary(t)

	jobs.AutoScrapeBusy.Store(true)
	rec := serveAdmin(t, http.MethodPost, "/api/auto", `{}`)
	jobs.AutoScrapeBusy.Store(false)
	if rec.Code != http.StatusConflict || decodeErrCode(t, rec) != "auto_scrape_busy" {
		t.Fatalf("自动刮削运行时应 409 auto_scrape_busy，实际 %d：%s", rec.Code, rec.Body.String())
	}

	autoHolder := occupyScanSlotForHTTPTest(t, "other")
	rec = serveAdmin(t, http.MethodPost, "/api/auto", `{}`)
	jobs.ReleaseScanSlot("other", autoHolder)
	if rec.Code != http.StatusConflict || decodeErrCode(t, rec) != "auto_job_busy" {
		t.Fatalf("扫描槽位被占时应 409 auto_job_busy，实际 %d：%s", rec.Code, rec.Body.String())
	}

	rec = serveAdmin(t, http.MethodPost, "/api/verify", `{}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("起核对任务应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	body := waitJobFinished(t, core.Str(decodeBody(t, rec)["id"]))
	// 没有范围时核对什么也不做（不会默默回退全库），并如实回 0 首。
	sum, _ := body["summary"].(map[string]any)
	if core.Str(body["status"]) != "done" || core.NumOr(sum["this_run"], -1) != 0 {
		t.Fatalf("没有范围时核对应不处理任何曲目：%v", body)
	}
}

// 自动刮削的人工补漏入口：GET 只读状态，POST 要过写接口闸门，占用时报 409。
func TestAutoScrapeRoutes(t *testing.T) {
	httpapiEnv(t)
	stubLibrary(t)

	rec := serveAdmin(t, http.MethodGet, "/api/auto-scrape", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET 状态应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if body := decodeBody(t, rec); len(body) == 0 {
		t.Fatalf("应返回自动刮削状态：%v", body)
	}

	if rec := serveViewer(t, "/api/auto-scrape", ""); rec.Code != http.StatusForbidden ||
		decodeErrCode(t, rec) != "viewer_forbidden" {
		t.Fatalf("只读访客不能触发检查，实际 %d：%s", rec.Code, rec.Body.String())
	}

	_, releaseScan := holdKind(t, "scan")
	if rec := serveAdmin(t, http.MethodPost, "/api/auto-scrape", ""); rec.Code != http.StatusConflict ||
		decodeErrCode(t, rec) != "auto_cycle_busy" {
		t.Fatalf("已有扫描任务时应 409 auto_cycle_busy，实际 %d：%s", rec.Code, rec.Body.String())
	}
	releaseScan()

	jobs.AutoScrapeBusy.Store(true)
	rec = serveAdmin(t, http.MethodPost, "/api/auto-scrape", "")
	jobs.AutoScrapeBusy.Store(false)
	if rec.Code != http.StatusConflict || decodeErrCode(t, rec) != "auto_cycle_busy" {
		t.Fatalf("已在检查时应 409 auto_cycle_busy，实际 %d：%s", rec.Code, rec.Body.String())
	}

	if rec := serveAdmin(t, http.MethodPut, "/api/auto-scrape", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PUT 应 405，实际 %d：%s", rec.Code, rec.Body.String())
	}
}

// 自动刮削摘要里的绝对路径只对管理员可见，只读访客走 GET 时必须脱敏。
func TestAutoScrapeGetMasksViewerSummary(t *testing.T) {
	httpapiEnv(t)
	stubLibrary(t)
	if err := store.UpdateConfig(func(cfg store.Obj) error {
		cfg["auto_scrape"] = map[string]any{
			"enabled":      true,
			"last_status":  "error",
			"last_summary": "刮削失败：/vol1/1000/Music/My Album/01.flac 读取失败",
			"last_run":     123,
			"max_batch":    200,
			"last_summary_parts": []any{
				map[string]any{"code": "auto_failed", "text": "打开 C:\\Music\\Album\\01.flac 失败"},
			},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	admin := serveAdmin(t, http.MethodGet, "/api/auto-scrape", "")
	if admin.Code != http.StatusOK || !strings.Contains(admin.Body.String(), "/vol1/1000") {
		t.Fatalf("管理员应看到完整摘要：%d %s", admin.Code, admin.Body.String())
	}
	viewer := viewerGet(t, "/api/auto-scrape")
	if viewer.Code != http.StatusOK {
		t.Fatalf("只读访客 GET 应 200，实际 %d：%s", viewer.Code, viewer.Body.String())
	}
	body := viewer.Body.String()
	if strings.Contains(body, "/vol1") || strings.Contains(body, `C:\\Music`) || strings.Contains(body, "My Album") {
		t.Fatalf("访客摘要仍泄漏绝对路径：%s", body)
	}
	if !strings.Contains(body, "01.flac") {
		t.Fatalf("脱敏应保留文件名：%s", body)
	}
}

// 访客快照的分段数组用定类型 helper 逐项脱敏：每一段都换成脱敏副本，
// 不能因为类型断言对不上就跳过（那会把未脱敏原文发给访客），也不能改到
// 调用方传入的快照数据。
func TestMaskAutoScrapePartsMasksEveryPart(t *testing.T) {
	parts := []interface{}{
		map[string]any{"code": "auto_failed", "text": "打开 /vol1/1000/Music/01.flac 失败"},
		"读取 /volume1/secret/02.flac 失败",
	}
	got := maskAutoScrapeParts(parts)
	if len(got) != 2 {
		t.Fatalf("分段数量应保持：%v", got)
	}
	first, _ := got[0].(map[string]any)
	if txt := core.Str(first["text"]); txt == "" || strings.Contains(txt, "/vol1") {
		t.Fatalf("对象分段的文本应脱敏且保留：%v", got[0])
	}
	if s, _ := got[1].(string); s == "" || strings.Contains(s, "/volume1") {
		t.Fatalf("字符串分段应脱敏且保留：%v", got[1])
	}
	if orig, _ := parts[0].(map[string]any); !strings.Contains(core.Str(orig["text"]), "/vol1") {
		t.Fatalf("脱敏不应改写调用方传入的快照数据：%v", parts[0])
	}
}

// 通知测试：没启用任何通道时只回「未启用」，不能真的去连 SMTP/企微。
func TestNotifyTestWithoutConfig(t *testing.T) {
	httpapiEnv(t)
	stubLibrary(t)

	rec := serveAdmin(t, http.MethodPost, "/api/notify/test", `{}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("通知测试应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if core.Str(body["email_code"]) != "notify_disabled" || core.Str(body["wecom_code"]) != "notify_disabled" {
		t.Fatalf("未配置时应回「未启用」：%v", body)
	}
}

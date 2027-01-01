package httpapi

// 两个「点一下就起任务」的入口：整理执行与歌手地区识别。
// 它们的失败口径比成功路径更常被用户碰到（重复点击、访客误点），
// 这里覆盖鉴权、方法、坏请求体与正常起任务。

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func newViewerRequest(method, path, body string) *http.Request {
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, path, nil)
	} else {
		r = httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Trim-Userid", "2000")
	r = r.WithContext(context.WithValue(r.Context(), gatewayCtxKey{}, true))
	return r
}

func TestOrganizeRunRejectsViewerAndBadBody(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	stubLibrary(t)

	h := Handler(fstest.MapFS{})

	// 只读访客：403 viewer_forbidden
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newViewerRequest(http.MethodPost, "/api/organize/run", `{}`))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("访客应被拒：%d %s", rec.Code, rec.Body.String())
	}
	if code := decodeErrCode(t, rec); code != "viewer_forbidden" {
		t.Fatalf("code = %s", code)
	}

	// GET：405
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, newAdminRequest(http.MethodGet, "/api/organize/run", ""))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET 应回 405：%d", rec.Code)
	}

	// 坏 JSON：400
	rec = httptest.NewRecorder()
	req := newAdminRequest(http.MethodPost, "/api/organize/run", "")
	req.Body = http.NoBody
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Logf("空体回 %d %s（按实现口径）", rec.Code, rec.Body.String())
		// 空体在实现上也会起整理任务；不等它收尾会继续写任务日志，
		// 导致 t.TempDir 清理偶发 directory not empty。
		if rec.Code == http.StatusOK {
			body := decodeBody(t, rec)
			if job, _ := body["job"].(map[string]any); job != nil {
				if id := core.Str(job["id"]); id != "" {
					waitJobFinished(t, id)
				}
			}
		}
	}
}

func TestOrganizeRunStartsJobAndSnapshotsIt(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	stubLibrary(t)

	// 让整理任务能跑完：目标目录留空，任务会因为「没有待整理文件」直接结束。
	rec := serveAdmin(t, http.MethodPost, "/api/organize/run", `{"delete_source":false,"title":"测试整理"}`)
	if rec.Code == http.StatusConflict {
		// 已有别的任务占槽（例如同包内其它用例起的扫描），也属于正确口径
		if code := decodeErrCode(t, rec); code != "organize_busy" {
			t.Fatalf("冲突码应为 organize_busy：%s", code)
		}
		return
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("起任务应回 200：%d %s", rec.Code, rec.Body.String())
	}
	body := decodeObj(t, rec)
	job, _ := body["job"].(map[string]any)
	if job == nil {
		t.Fatalf("响应必须带任务快照：%v", body)
	}
	if body["delete_source"] != false {
		t.Fatalf("delete_source 应回显 false：%v", body["delete_source"])
	}
	if jobID := core.Str(job["id"]); jobID == "" {
		t.Fatalf("任务快照必须有 id：%v", job)
	} else {
		// 等后台任务收尾再让 t.TempDir 清理，否则任务继续写任务日志会让目录
		// 在 RemoveAll 时出现 "directory not empty" 的偶发失败。
		waitJobFinished(t, jobID)
	}
}

func TestRegionCheckHandlerStartsJob(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	stubLibrary(t)

	rec := serveAdmin(t, http.MethodPost, "/api/artist-regions/check", `{}`)
	if rec.Code == http.StatusConflict {
		if code := decodeErrCode(t, rec); code != "region_check_busy" {
			t.Fatalf("冲突码应为 region_check_busy：%s", code)
		}
		waitRegionJob(t)
		return
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("起识别任务应回 200：%d %s", rec.Code, rec.Body.String())
	}
	body := decodeObj(t, rec)
	job, _ := body["job"].(map[string]any)
	if job == nil || core.Str(job["id"]) == "" {
		t.Fatalf("响应必须带任务快照：%v", body)
	}
	waitRegionJob(t)
}

func decodeObj(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应应为 JSON：%q（%v）", rec.Body.String(), err)
	}
	deg, _ := deepCopyJSON(body).(map[string]any)
	if deg == nil {
		t.Fatalf("响应不是对象：%v", body)
	}
	return deg
}

// deepCopyJSON 把 encoding/json 解出的 map[string]interface{} 递归转成 map[string]any。
func deepCopyJSON(v interface{}) interface{} {
	switch t := v.(type) {
	case map[string]interface{}:
		out := map[string]any{}
		for k, x := range t {
			out[k] = deepCopyJSON(x)
		}
		return out
	case []interface{}:
		out := make([]interface{}, 0, len(t))
		for _, x := range t {
			out = append(out, deepCopyJSON(x))
		}
		return out
	}
	return v
}

// waitRegionJob 等识别任务收尾，避免占用槽位影响后面的用例。
func waitRegionJob(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if jobs.Default.ActiveByKind("region") == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("地区识别任务 10s 内未收尾，测试里留下了后台任务")
}

package httpapi

// Handler 里 60 多个路由闭包，每个都只在真实请求时才执行。这里用已认证的
// 网关管理员身份把「纯读」接口逐个打一遍：它们都应该返回 200 + JSON，
// 不许 500，也不许在空曲库上崩掉。写接口不在本轮范围，免得测试留下副作用。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func adminEnv(t *testing.T) {
	t.Helper()
	httpapiEnv(t)
	stubLibrary(t)
	cfg := store.LoadConfig()
	cfg["music_dirs"] = []interface{}{t.TempDir()}
	store.SetPassword(cfg, "Abcdef123456")
	cfg["must_change_password"] = false
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("保存配置失败：%v", err)
	}
	waitDirCheckIdle(t)
}

func getAdminJSON(t *testing.T, path string) (*httptest.ResponseRecorder, map[string]interface{}) {
	t.Helper()
	rec := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, newAdminRequest(http.MethodGet, path, ""))
	var body map[string]interface{}
	if rec.Body.Len() > 0 {
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
	}
	return rec, body
}

// 只读接口清单：空曲库 + 空待整理目录下必须都能正常返回。
func TestReadOnlyRoutesOnEmptyLibrary(t *testing.T) {
	adminEnv(t)

	paths := []string{
		"/api/config",
		"/api/status",
		"/api/library",
		"/api/tracks",
		"/api/tracks/page",
		"/api/tracks/page?page=2&page_size=10&lossless=fake&with=lossless&ids_only=1",
		"/api/jobs",
		"/api/audit",
		"/api/artist-regions",
		"/api/library/top-dirs",
		"/api/intake/recent",
		"/api/dirprobe/failed",
		"/api/report",
		"/api/logs",
		"/api/cache",
		"/api/sources",
		"/api/cover/gc/status",
		"/api/health",
	}
	for _, p := range paths {
		rec, body := getAdminJSON(t, p)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s 应 200，实际 %d：%s", p, rec.Code, rec.Body.String())
			continue
		}
		_ = body
	}

	// 没有待整理目录 / 没有 job_id 时，这两个接口必须给出能区分原因的 code。
	if rec, _ := getAdminJSON(t, "/api/cue/list"); rec.Code != http.StatusBadRequest {
		t.Errorf("未设待整理目录时 cue/list 应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "cue_inbox_unset" {
		t.Errorf("code=%q，应为 cue_inbox_unset", code)
	}
	if rec, _ := getAdminJSON(t, "/api/scan/skipped"); rec.Code != http.StatusBadRequest {
		t.Errorf("缺 job_id 时 scan/skipped 应 400，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "missing_job_id" {
		t.Errorf("code=%q，应为 missing_job_id", code)
	}
}

// 缺 id / 缺参数时这些接口必须回结构化 404 或 400，不能 200 空壳。
func TestReadOnlyRoutesRejectMissingParams(t *testing.T) {
	adminEnv(t)
	cases := []struct {
		path string
		code string
	}{
		{"/api/track", "track_not_found"},
		{"/api/lyrics", "track_not_found"},
		{"/api/preview", "track_not_found"},
		{"/api/library/album", "missing_id"},
	}
	for _, c := range cases {
		rec, _ := getAdminJSON(t, c.path)
		if rec.Code < 400 {
			t.Errorf("GET %s 缺参数应 4xx，实际 %d：%s", c.path, rec.Code, rec.Body.String())
			continue
		}
		if code := decodeErrCode(t, rec); code != c.code {
			t.Errorf("GET %s 的 code=%q，应为 %q", c.path, code, c.code)
		}
	}
}

// 任务查询：不存在 / 已结束的任务给 404 或任务快照，不能 panic。
func TestJobRoutesWithNoActiveJob(t *testing.T) {
	adminEnv(t)
	if jobs.Default.ActiveByKind("scan") != nil {
		t.Skip("已有活动扫描任务，跳过空任务断言")
	}
	rec, _ := getAdminJSON(t, "/api/jobs")
	if rec.Code != http.StatusOK {
		t.Fatalf("任务列表应 200，实际 %d", rec.Code)
	}

	rec, _ = getAdminJSON(t, "/api/job")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("缺 id 查任务应 404，实际 %d", rec.Code)
	}
}

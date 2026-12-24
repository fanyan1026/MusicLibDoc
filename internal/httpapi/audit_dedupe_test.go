package httpapi

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/auditmeta"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 自写明细的接口不能让中间件再补一条笼统审计，否则一次操作两条记录；
// 且 /api/lossless 的动作码必须与 auditmeta 登记的一致。
func TestAuditDetailPathsAvoidDuplicateRecords(t *testing.T) {
	for _, p := range []string{"/api/job/retry", "/api/job/resume", "/api/lossless"} {
		if !auditDetailPaths[p] {
			t.Fatalf("%s 应走明细审计，避免中间件重复记账", p)
		}
	}
	if got := auditmeta.ForPath("/api/lossless"); got.Code != "lossless_check" {
		t.Fatalf("/api/lossless 动作码应为 lossless_check，实际 %q", got.Code)
	}
	old, had := os.LookupEnv("TRIM_PKGVAR")
	if err := os.Setenv("TRIM_PKGVAR", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	store.InitPathsForTest()
	t.Cleanup(func() {
		if had {
			_ = os.Setenv("TRIM_PKGVAR", old)
		} else {
			_ = os.Unsetenv("TRIM_PKGVAR")
		}
		store.InitPathsForTest()
	})
	before := len(store.ListAudit(1000))
	h := RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		a := auditmeta.ForPath(r.URL.Path)
		auditDetail(r, a.Label, a.Code, "job-1", "标题")
		w.WriteHeader(http.StatusOK)
	})
	for _, p := range []string{"/api/job/resume", "/api/lossless"} {
		rec := httptest.NewRecorder()
		h(rec, newAdminRequest(http.MethodPost, p, `{"id":"job-1"}`))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s 应返回 200，实际 %d", p, rec.Code)
		}
	}
	list := store.ListAudit(1000)
	if len(list)-before != 2 {
		t.Fatalf("两次操作应只各记一条审计，实际新增 %d 条", len(list)-before)
	}
	for i, want := range []string{"lossless_check", "job_resume"} {
		if list[i].ActionCode != want {
			t.Fatalf("第 %d 条审计动作码应为 %s，实际 %q（后写在前）", i, want, list[i].ActionCode)
		}
	}
}

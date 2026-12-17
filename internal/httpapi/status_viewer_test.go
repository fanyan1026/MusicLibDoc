package httpapi

// 只读访客拿不到 /api/status 里的任务快照：organize 失败的详情会带音乐目录
// 绝对路径，和 handleScanSkipped 的脱敏口径必须一致。
import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func TestStatusHidesJobSnapshotsForViewer(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	req.Header.Set("X-Trim-Userid", "1001")
	req = req.WithContext(context.WithValue(req.Context(), gatewayCtxKey{}, true))
	rec := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("访客读状态应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	var out map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("状态应为 JSON：%v", err)
	}
	for _, k := range []string{"running", "queued", "job"} {
		if v, ok := out[k]; ok && v != nil {
			t.Fatalf("访客不应看到 %s：%v", k, v)
		}
	}
}

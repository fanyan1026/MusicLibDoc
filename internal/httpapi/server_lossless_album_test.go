package httpapi

// /api/lossless 的「检测所选专辑」参数入口：解析 album_ids 并透传到任务管理器。

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestLosslessStartWithAlbumIDs(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	body := `{"force":true,"album_ids":["al-a","al-b"]}`
	rec := serveAdmin(t, http.MethodPost, "/api/lossless", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("带 album_ids 的检测应启动成功，实际 %d：%s", rec.Code, rec.Body.String())
	}
	var snap map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil || snap["id"] == nil {
		t.Fatalf("响应应为任务快照：%v err=%v", snap, err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && jobs.LosslessJobBusy() {
		time.Sleep(10 * time.Millisecond)
	}
	if jobs.LosslessJobBusy() {
		t.Fatal("空库检测任务应在超时内结束")
	}
}

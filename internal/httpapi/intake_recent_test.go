package httpapi

// 待确认队列不能截断整张操作：limit=0 要返回完整队列，
// 「已确认」视图要能重新拿到确认过的记录。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func decodeIntakeRecent(t *testing.T, url string) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, url, nil)
	httpkit.Handle(NewServer().intakeRecent)(rec, req)
	if rec.Code != 200 {
		t.Fatalf("%s 返回 %d：%s", url, rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("解析响应失败：%v", err)
	}
	return out
}

func TestIntakeRecentArchivesConfirmedAfterRetention(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	led, err := intake.Default()
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().AddDate(0, 0, -40).Unix()
	e, err := led.Add(intake.Entry{
		Source: intake.SourceAuto, Src: "old", Dst: "old-dst",
		Status: intake.StatusPlaced, At: old, ReviewAt: old,
	})
	if err != nil {
		t.Fatal(err)
	}
	if hit, err := led.MarkReview(e.ID, intake.ReviewOK); !hit || err != nil {
		t.Fatalf("确认失败：hit=%v err=%v", hit, err)
	}
	// 读接口保持只读：即使记录已超期，也不会因为一次 GET 就归档。
	before := decodeIntakeRecent(t, "/api/intake/recent?scope=confirmed&limit=0")
	if before["confirmed"] != float64(1) || len(before["items"].([]any)) != 1 {
		t.Fatalf("读接口不应触发归档：%+v", before)
	}
	// 后台维护跑完后才归档，已确认计数归零。
	app.New().Intake.Maintenance()
	out := decodeIntakeRecent(t, "/api/intake/recent?scope=confirmed&limit=0")
	if out["confirmed"] != float64(0) || len(out["items"].([]any)) != 0 {
		t.Fatalf("超期已确认记录应已归档：%+v", out)
	}
	if a := led.List(0, "", intake.StatusArchived); len(a) != 1 || a[0].ID != e.ID {
		t.Fatalf("归档记录不对：%+v", a)
	}

	// 旧页面缓存里再点「取消确认」，要明确说已归档，不能误报成已撤销/已忽略。
	req := httptest.NewRequest(http.MethodPost, "/api/intake/mark",
		strings.NewReader(`{"id":"`+e.ID+`","review":""}`))
	req.Header.Set("X-Trim-Userid", "1000")
	req.Header.Set("X-Trim-Isadmin", "1")
	req = req.WithContext(context.WithValue(req.Context(), gatewayCtxKey{}, true))
	rec := httptest.NewRecorder()
	httpkit.Handle(NewServer().intakeMark).ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "已归档") {
		t.Fatalf("归档记录应返回明确的 409：%d %s", rec.Code, rec.Body.String())
	}
}

func TestIntakeRecentFullQueueAndConfirmed(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	led, err := intake.Default()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 250; i++ {
		if _, err := led.Add(intake.Entry{
			Source: intake.SourceAuto, Src: "src", Dst: "dst",
			Status: intake.StatusPlaced,
		}); err != nil {
			t.Fatal(err)
		}
	}

	all := decodeIntakeRecent(t, "/api/intake/recent?scope=queue&limit=0")
	items, _ := all["items"].([]any)
	if len(items) != 250 {
		t.Fatalf("limit=0 应返回完整 250 条，实际 %d", len(items))
	}
	if all["total"] != float64(250) || all["truncated"] != false {
		t.Fatalf("完整队列的 total/truncated 不对：%+v", all)
	}

	// 前 5 条确认后应从待确认消失，但还能在「已确认」里找到。
	for i := 0; i < 5; i++ {
		id := items[i].(map[string]any)["id"].(string)
		if hit, err := led.MarkReview(id, intake.ReviewOK); !hit || err != nil {
			t.Fatalf("确认 %s 失败：hit=%v err=%v", id, hit, err)
		}
	}
	queue := decodeIntakeRecent(t, "/api/intake/recent?scope=queue&limit=0")
	if got := queue["queue"]; got != float64(245) {
		t.Fatalf("待确认队列应为 245，实际 %v", got)
	}
	confirmed := decodeIntakeRecent(t, "/api/intake/recent?scope=confirmed&limit=0")
	citems, _ := confirmed["items"].([]any)
	if len(citems) != 5 || confirmed["confirmed"] != float64(5) {
		t.Fatalf("已确认视图应有 5 条：%+v", confirmed)
	}

	// 显式 limit=200 必须告诉前端截断了，不能假装完整。
	limited := decodeIntakeRecent(t, "/api/intake/recent?scope=queue&limit=200")
	litems, _ := limited["items"].([]any)
	if len(litems) != 200 || limited["truncated"] != true || limited["total"] != float64(245) {
		t.Fatalf("limit=200 截断标记不对：len=%d %+v", len(litems), limited)
	}
	if limited["has_more"] != true || limited["offset"] != float64(0) {
		t.Fatalf("limit=200 分页字段不对：%+v", limited)
	}
	if n := litems[0].(map[string]any)["album_count"]; n != float64(245) {
		t.Fatalf("同一目录的 album_count 应为 245，实际 %v", n)
	}
	// offset=200 取第二页，不能再重复第一页。
	page2 := decodeIntakeRecent(t, "/api/intake/recent?scope=queue&limit=200&offset=200")
	p2items, _ := page2["items"].([]any)
	if len(p2items) != 45 || page2["has_more"] != false || page2["offset"] != float64(200) {
		t.Fatalf("offset=200 第二页不对：len=%d %+v", len(p2items), page2)
	}

	// 不带 scope 的老接口同样要返回真实总数，而不是截断后的条数。
	legacy := decodeIntakeRecent(t, "/api/intake/recent?limit=200")
	legacyItems, _ := legacy["items"].([]any)
	if len(legacyItems) != 200 || legacy["total"] != float64(250) || legacy["truncated"] != true {
		t.Fatalf("老接口 total/truncated 语义不对：len=%d %+v", len(legacyItems), legacy)
	}
}

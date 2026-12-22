package httpapi

// /api/job 的事件流读取口径：默认返回全量事件，?after=N 只回 seq > N 的增量，
// 事件序号与 event_seq 必须一致，非法 after 不能把请求打成 400。

import (
	"net/http"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
)

func TestJobSnapshotEventsAndIncremental(t *testing.T) {
	httpapiEnv(t)
	j := jobs.Default.NewJob("事件流用例", "custom")
	// 任务是 queued 状态直接登记在 Default 里的：用例结束前取消掉，
	// 避免它留在任务列表里影响其它用例。
	t.Cleanup(func() { j.RequestCancel() })
	j.EmitEvent(jobs.EventStage, "scan_done", "扫描完成", map[string]any{"tracks": 2})
	j.EmitItem(jobs.EventFailed, map[string]any{
		"id": "t1", "name": "第一首", "reason_code": "platform_lyrics_failed", "reason": "取词失败",
	})
	j.EmitItem(jobs.EventDone, map[string]any{"id": "t2", "name": "第二首"})

	rec := serveAdmin(t, http.MethodGet, "/api/job?id="+j.ID, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if got := int(core.NumOr(body["event_seq"], 0)); got != 3 {
		t.Fatalf("event_seq 应为 3，实际 %d", got)
	}
	if n := len(eventList(t, body)); n != 3 {
		t.Fatalf("默认应返回全量 3 条事件，实际 %d", n)
	}

	incRec := serveAdmin(t, http.MethodGet, "/api/job?id="+j.ID+"&after=1", "")
	if incRec.Code != http.StatusOK {
		t.Fatalf("增量读取应 200，实际 %d：%s", incRec.Code, incRec.Body.String())
	}
	inc := decodeBody(t, incRec)
	events := eventList(t, inc)
	if len(events) != 2 {
		t.Fatalf("after=1 应回 2 条，实际 %d", len(events))
	}
	if got := int(core.NumOr(events[0]["seq"], 0)); got != 2 {
		t.Fatalf("增量首条 seq 应为 2，实际 %d", got)
	}
	if got := int(core.NumOr(inc["event_seq"], 0)); got != 3 {
		t.Fatalf("增量响应的 event_seq 仍应为 3，实际 %d", got)
	}

	// after 不是数字时按全量处理：查询参数写错不该让任务读取失败。
	badRec := serveAdmin(t, http.MethodGet, "/api/job?id="+j.ID+"&after=abc", "")
	if badRec.Code != http.StatusOK {
		t.Fatalf("非法 after 应仍 200，实际 %d", badRec.Code)
	}
	if n := len(eventList(t, decodeBody(t, badRec))); n != 3 {
		t.Fatalf("非法 after 应按全量返回 3 条，实际 %d", n)
	}
}

// eventList 把响应里的 events 统一成 map[string]any 列表，省掉每处类型断言。
func eventList(t *testing.T, body map[string]any) []map[string]any {
	t.Helper()
	raw, _ := body["events"].([]interface{})
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		m, _ := item.(map[string]interface{})
		if m != nil {
			out = append(out, map[string]any(m))
		}
	}
	return out
}

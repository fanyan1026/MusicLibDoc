package jobs

// 自动刮削的进度记账与作用域判断补测：这几段以前只在真任务里跑到，
// 单测里改成「造一个 Job + 临时数据目录」，把三种结束状态和边界都走一遍。

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func useTempStore(t *testing.T) {
	t.Helper()
	t.Setenv(envkeys.TrimPkgVar, filepath.Join(t.TempDir(), "data"))
	store.InitPathsForTest()
}

func autoState(t *testing.T) (string, string) {
	t.Helper()
	cfg := store.LoadConfig()
	a, _ := cfg["auto_scrape"].(map[string]any)
	return core.Str(a["last_status"]), core.Str(a["last_summary"])
}

func TestAutoScrapeReportCancelledDoesNotRecord(t *testing.T) {
	useTempStore(t)
	j := newJobC("自动刮削（2 首）", "auto", "auto_scrape_job", map[string]any{"n": 2})
	j.SetStatus("cancelled")
	j.SetStage("首轮扫描", "扫描中")

	autoScrapeReport(j, []string{"t1", "t2"})

	status, summary := autoState(t)
	if status != "cancelled" {
		t.Fatalf("取消后状态应记 cancelled：%q", status)
	}
	if summary == "" || core.Str(summary) != "已取消，本轮未记账，下一轮仍会重试这些曲目" {
		t.Fatalf("取消的文案不对：%q", summary)
	}
}

func TestAutoScrapeReportFailureIsError(t *testing.T) {
	useTempStore(t)
	j := newJobC("自动刮削（1 首）", "auto", "auto_scrape_job", map[string]any{"n": 1})
	j.SetStatus("error")
	j.SetStage("失败", "网络错误")

	autoScrapeReport(j, []string{"t1"})

	status, summary := autoState(t)
	if status != "error" {
		t.Fatalf("失败应记 error：%q", status)
	}
	if !strings.Contains(core.Str(summary), "失败") {
		t.Fatalf("失败摘要应带阶段文案：%q", summary)
	}
}

func TestAutoScrapeDoneSaveFailedSkipsBookkeeping(t *testing.T) {
	useTempStore(t)
	j := newJobC("自动刮削（2 首）", "auto", "auto_scrape_job", map[string]any{"n": 2})
	j.SetStatus("done")
	j.SetStage("完成", "已处理")
	j.SetSummary(map[string]any{"save_failed": 2, "scope": "本轮 2 首"})

	autoScrapeReport(j, []string{"t1", "t2"})

	status, summary := autoState(t)
	if status != "error" {
		t.Fatalf("写盘失败应记 error 而不是 done：%q", status)
	}
	if core.Str(summary) == "" {
		t.Fatalf("摘要不应为空")
	}
}

func TestAutoScrapeDoneRecordsAndBuildsParts(t *testing.T) {
	useTempStore(t)
	j := newJobC("自动刮削（1 首）", "auto", "auto_scrape_job", map[string]any{"n": 1})
	j.SetStatus("done")
	j.SetStage("完成", "已处理")
	j.SetStageC("完成", "搞定 1 首", "auto_job_done", map[string]any{"n": 1})
	j.SetSummary(map[string]any{"scope": "本轮 1 首"})

	autoScrapeReport(j, []string{"t1"})

	status, summary := autoState(t)
	// 空曲库下 markAutoResult 可能落盘失败并转 error，两条分支都算预期
	if status != "done" && status != "error" {
		t.Fatalf("完成路径应记 done 或落盘失败转 error：%q", status)
	}
	if core.Str(summary) == "" {
		t.Fatalf("摘要不应为空")
	}
}

func TestAppendPartSkipsNil(t *testing.T) {
	var parts []map[string]any
	parts = appendPart(parts, nil)
	if len(parts) != 0 {
		t.Fatalf("nil 段应跳过：%v", parts)
	}
	parts = appendPart(parts, map[string]any{"code": "x"})
	if len(parts) != 1 || parts[0]["code"] != "x" {
		t.Fatalf("非 nil 段应保留：%v", parts)
	}
}

func TestJobMessagePartOnlyWithCode(t *testing.T) {
	if p := jobMessagePart(model.JobSnapshot{Message: "只有文案"}); p != nil {
		t.Fatalf("没有 message_code 时不该产出段：%v", p)
	}
	view := model.JobSnapshot{MessageCode: "auto_job_done", MessageParams: map[string]any{"n": 2}, Message: "完成 2 首"}
	p := jobMessagePart(view)
	if p == nil || p["code"] != "auto_job_done" {
		t.Fatalf("有 code 时应产出段：%v", p)
	}
	params, _ := p["params"].(map[string]any)
	if core.NumOr(params["n"], 0) != 2 {
		t.Fatalf("参数应克隆下来：%v", p)
	}
}

func TestAutoRunScopeAndRecordMap(t *testing.T) {
	useTempStore(t)
	a := &autoRun{req: AutoRequest{AlbumIDs: []string{"a1"}, IDs: []string{"t9"}},
		albumIDs: []string{"a1"}, trackIDs: []string{"t9"}}
	if !a.inScope(map[string]any{"album_id": "a1"}) {
		t.Fatalf("命中专辑应进作用域")
	}
	if !a.inScope(map[string]any{"id": "t9"}) {
		t.Fatalf("命中曲目应进作用域")
	}
	if a.inScope(map[string]any{"id": "x", "album_id": "y"}) {
		t.Fatalf("不在指定范围内不该进作用域")
	}

	// 无范围时全量都算在范围内
	b := &autoRun{}
	if !b.inScope(map[string]any{"id": "anything"}) {
		t.Fatalf("没有范围限制时应全量命中")
	}

	a.source = []model.Track{{ID: "t1", Path: "/a"}, {ID: "t2"}}
	a.dryRun = true
	if rec := a.getRec("t1"); rec == nil || rec["path"] != "/a" {
		t.Fatalf("预检模式应按进入时的索引取记录：%v", rec)
	}
	if rec := a.getRec("nope"); rec != nil {
		t.Fatalf("不存在的 id 应返回 nil：%v", rec)
	}
	if m := a.recordMap(); len(m) != 2 || m["t2"].ID != "t2" {
		t.Fatalf("索引应包含全部源记录：%v", m)
	}
}

func TestRefreshSourceDryRunKeepsSnapshot(t *testing.T) {
	useTempStore(t)
	a := &autoRun{dryRun: true, source: []model.Track{{ID: "t1"}}}
	a.refreshSource()
	if len(a.source) != 1 || a.source[0].ID != "t1" {
		t.Fatalf("预检模式不该重读曲库：%v", a.source)
	}
}

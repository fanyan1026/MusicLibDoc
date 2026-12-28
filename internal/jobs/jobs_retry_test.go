package jobs

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func TestAutoRequestRawRoundTrip(t *testing.T) {
	req := AutoRequest{
		IDs: []string{"t1"}, Full: true, DryRun: true,
		Download: boolRef(false), TagFix: boolRef(true), FillMeta: boolRef(false),
		Zh: "t2s", ZhConvert: true, Bi: "inter",
		Title: "自动", TitleCode: "auto_scrape_job", TitleParams: json.RawMessage(`{"n":3}`),
	}
	raw := req.rawRequest()
	parsed := autoRequestFromRaw(raw)
	if len(parsed.IDs) != 1 || parsed.IDs[0] != "t1" || !parsed.Full || !parsed.DryRun {
		t.Fatalf("范围解析不对：%+v", parsed)
	}
	if parsed.Download == nil || *parsed.Download || parsed.TagFix == nil || !*parsed.TagFix {
		t.Fatalf("显式关闭/开启的布尔选项丢失：%+v", parsed)
	}
	if parsed.AlbumMatch != nil || parsed.FillMeta == nil || *parsed.FillMeta {
		t.Fatalf("缺省指针与显式 false 语义不对：%+v", parsed)
	}
	if parsed.Zh != "t2s" || !parsed.ZhConvert || parsed.Bi != "inter" {
		t.Fatalf("歌词选项解析不对：%+v", parsed)
	}
	if parsed.TitleCode != "auto_scrape_job" || core.NumOr(decodeRawObject(parsed.TitleParams)["n"], 0) != 3 {
		t.Fatalf("标题参数丢失：%+v", parsed)
	}
	blank := autoRequestFromRaw(map[string]any{})
	if blank.Download != nil || blank.TagFix != nil || blank.FillMeta != nil {
		t.Fatalf("缺省请求不应硬塞布尔选项：%+v", blank)
	}
	if !boolOptionValue(blank.Download, true) || !boolOptionValue(blank.AlbumMatch, true) {
		t.Fatalf("缺省选项应回退 true：%+v", blank)
	}
}

func TestFailedIDsFromSummary(t *testing.T) {
	sum := map[string]any{
		"failed": []interface{}{
			map[string]any{"id": "t1"},
			map[string]any{"id": "t1"},
			map[string]any{"id": "t2"},
		},
		"failed_detail": map[string]any{"a1": "平台未找到", "a2": "保存失败"},
	}
	tracks, albums := failedIDs(sum)
	if len(tracks) != 2 || tracks[0] != "t1" || tracks[1] != "t2" {
		t.Fatalf("失败曲目=%v", tracks)
	}
	if len(albums) != 2 {
		t.Fatalf("失败专辑=%v", albums)
	}
}

// 超过 1000 条失败时，明细仍按上限截断以控制任务快照体积，但失败 ID 清单必须完整，
// 重试失败项要能拿到第 1001 条及之后的曲目，不能悄悄漏重试。
func TestFailedIDsKeepAllBeyondSummaryCap(t *testing.T) {
	const total = maxIssueSummaryItems + 1
	items := make([]jobIssueItem, total)
	for i := range items {
		items[i] = jobIssueItem{ID: fmt.Sprintf("t-%04d", i), Reason: "失败", ReasonCode: "test_failed"}
	}
	// 重复 ID 只保留一次，避免同一曲目因多个动作被重复提交。
	items[total-1].ID = items[0].ID
	summary := model.NoteParams{"failed": issueParams(items), "failed_ids": issueIDList(items), "failed_total": total}
	if got := len(summary["failed"].([]interface{})); got != maxIssueSummaryItems {
		t.Fatalf("失败明细应截断到 %d 条，实际 %d", maxIssueSummaryItems, got)
	}
	tracks, _ := failedIDs(summary)
	if len(tracks) != total-1 {
		t.Fatalf("重试应拿到全部去重后的 %d 个失败 ID，实际 %d（首尾 %q/%q）",
			total-1, len(tracks), tracks[0], tracks[len(tracks)-1])
	}
	if tracks[total-2] != fmt.Sprintf("t-%04d", total-2) {
		t.Fatalf("第 %d 条失败曲目丢失：%q", total-1, tracks[total-2])
	}
}

func TestFixJobBusyIsExclusive(t *testing.T) {
	FixJobBusy.Revoke()
	defer FixJobBusy.Revoke()
	lease, ok := FixJobBusy.TryAcquire("fix-1")
	if !ok {
		t.Fatal("修复槽位空闲时应能抢到")
	}
	if _, ok := FixJobBusy.TryAcquire("fix-2"); ok {
		t.Fatal("已有修复任务时不能再次抢到，否则重试会并发写同一批文件")
	}
	if !lease.Release() {
		t.Fatal("持有者释放修复槽位应成功")
	}
	next, ok := FixJobBusy.TryAcquire("fix-3")
	if !ok {
		t.Fatal("修复结束后槽位必须能再次抢到")
	}
	next.Release()
}

func TestRetryFailedJobRequiresTerminalState(t *testing.T) {
	j := newTestJob()
	j.Kind = "fix"
	j.Status = "running"
	j.Request = map[string]any{"ids": []interface{}{"t1"}}
	j.Summary = map[string]any{"failed": []interface{}{map[string]any{"id": "t1"}}}
	Default.Jobs[j.ID] = j
	defer delete(Default.Jobs, j.ID)
	if _, err := Default.RetryFailedJob(j.ID); err == nil {
		t.Fatal("运行中的任务不应允许重试失败项")
	}
}

func TestFixRequestRawRoundTrip(t *testing.T) {
	req := FixRequest{
		IDs:          []string{"t1"},
		HasIDs:       true,
		Actions:      []string{"to_simplified"},
		ForceActions: []string{"to_traditional"},
		DryRun:       boolPtr(false),
		Overwrite:    true,
		Force:        true,
		Zh:           "s2t",
		ZhConvert:    true,
		Bi:           "inter",
		FillMeta:     boolPtr(false),
	}
	raw := req.rawRequest()
	got := fixRequestFromRaw(raw)
	if !got.HasIDs || len(got.IDs) != 1 || len(got.Actions) != 1 || len(got.ForceActions) != 1 {
		t.Fatalf("范围/动作回读不对：%+v（raw=%v）", got, raw)
	}
	if got.DryRun == nil || *got.DryRun || got.FillMeta == nil || *got.FillMeta {
		t.Fatalf("显式 false 应可回读：dry_run=%v fill_meta=%v", got.DryRun, got.FillMeta)
	}
	if !got.Overwrite || !got.Force || got.Zh != "s2t" || !got.ZhConvert || got.Bi != "inter" {
		t.Fatalf("选项回读不对：%+v", got)
	}

	empty := FixRequest{IDs: []string{}, HasIDs: true}.rawRequest()
	if parsed := fixRequestFromRaw(empty); !parsed.HasIDs || len(parsed.IDs) != 0 || parsed.DryRun != nil {
		t.Fatalf("显式空 ids 应保留 HasIDs=true，缺省 dry_run 应保持 nil：%+v", parsed)
	}
}

func TestDownloadRequestModeAndRawRoundTrip(t *testing.T) {
	cases := []struct {
		req  DownloadRequest
		want string
	}{
		{DownloadRequest{}, "missing"},
		{DownloadRequest{Mode: "bogus"}, "missing"},
		{DownloadRequest{Mode: "selected"}, "selected"},
		{DownloadRequest{Overwrite: true}, "all"},
		{DownloadRequest{Mode: "selected", Overwrite: true}, "all"},
	}
	for _, tc := range cases {
		if got := tc.req.normalizedMode(); got != tc.want {
			t.Fatalf("normalizedMode(%+v)=%q，want %q", tc.req, got, tc.want)
		}
	}

	req := DownloadRequest{
		IDs:          []string{"t1"},
		AlbumIDs:     []string{"a1"},
		OverwriteIDs: []string{"t2"},
		HasIDs:       true,
		DryRun:       true,
		Mode:         "selected",
		ForceManual:  true,
		Zh:           "t2s",
		ZhConvert:    true,
		Bi:           "merge",
		FillMeta:     boolPtr(false),
	}
	raw := req.rawRequest()
	if core.Str(raw["mode"]) != "selected" {
		t.Fatalf("rawRequest 应保存规范化 mode：%v", raw)
	}
	got := downloadRequestFromRaw(raw)
	if !got.HasIDs || len(got.IDs) != 1 || len(got.AlbumIDs) != 1 || len(got.OverwriteIDs) != 1 {
		t.Fatalf("范围回读不对：%+v（raw=%v）", got, raw)
	}
	if !got.DryRun || got.Mode != "selected" || !got.ForceManual || got.FillMeta == nil || *got.FillMeta {
		t.Fatalf("下载选项回读不对：%+v", got)
	}
	// 旧任务里可能只存了 ids / overwrite 这类原始字段，重试解析仍要兼容。
	legacy := downloadRequestFromRaw(map[string]any{"ids": []interface{}{"t1"}, "overwrite": true, "fill_meta": false})
	if !legacy.HasIDs || legacy.normalizedMode() != "all" || legacy.FillMeta == nil || *legacy.FillMeta {
		t.Fatalf("旧请求字段解析不对：%+v", legacy)
	}
}

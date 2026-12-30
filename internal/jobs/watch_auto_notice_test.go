package jobs

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/notify"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"github.com/fanyan1026/MusicLibDoc/internal/tracksig"
)

func roundTripTestSig(t *testing.T, v interface{}) interface{} {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCombineWatchAutoNoticeAggregatesBatches(t *testing.T) {
	views := []model.JobSnapshot{
		{Status: "done", Summary: model.NoteParams{
			"scope": "选中 2 首", "downloaded": 2, "axis_downloaded": 1, "fixed": 1,
			"formatted": 2, "tagged": 3, "covers": 4, "album_resolved": 1,
			"album_failed": 0, "save_failed": 0, "download_failed": 1,
			"failed": []interface{}{map[string]any{"reason": "超时"}},
		}},
		{Status: "done", Summary: model.NoteParams{
			"scope": "选中 1 首", "downloaded": 1, "fixed": 2, "covers": 5,
			"album_resolved": 2, "album_failed": 1, "save_failed": 1,
			"failed": []interface{}{map[string]any{"reason": "r2"}, map[string]any{"reason": "r3"}},
		}},
	}
	n := combineWatchAutoNotice(views, 3, "done")
	if n.Status != "done" || n.Kind != "auto" || n.Title != "自动刮削（实时监控 3 首）" {
		t.Fatalf("汇总通知标题/状态不对：%#v", n)
	}
	s := n.Summary
	if s.Scope != "选中 3 首" || s.Downloaded != 3 || s.AxisDownloaded != 1 || s.Fixed != 3 ||
		s.Formatted != 2 || s.Tagged != 3 || s.Covers != 9 || s.AlbumResolved != 3 ||
		s.AlbumFailed != 1 || s.SaveFailed != 1 || s.DownloadFailed != 1 ||
		s.FailedCount != 3 || s.FirstFailureReason != "超时" {
		t.Fatalf("汇总统计不对：%#v", s)
	}
}

func TestWatchAutoNoticeSendsSingleSummary(t *testing.T) {
	m := NewManager()
	var got []*notify.JobNotice
	m.notifyJob = func(n *notify.JobNotice) { got = append(got, n) }
	tr := newWatchAutoNotice(m, 5)
	tr.record(model.JobSnapshot{Status: "done", Summary: model.NoteParams{"downloaded": 1}}, "done")
	tr.record(model.JobSnapshot{Status: "done", Summary: model.NoteParams{"downloaded": 2}}, "done")
	tr.record(model.JobSnapshot{Status: "error", Summary: model.NoteParams{"error": "写库失败"}}, "error")
	tr.send()
	if len(got) != 1 {
		t.Fatalf("多批次只应汇总发一条通知，实际 %d 条", len(got))
	}
	if got[0].Status != "error" || got[0].Summary.Downloaded != 3 || got[0].Summary.Error != "写库失败" {
		t.Fatalf("汇总通知内容不对：%#v", got[0])
	}
	empty := newWatchAutoNotice(m, 0)
	empty.send()
	if len(got) != 1 {
		t.Fatalf("没有任何批次时不应发通知，实际 %d 条", len(got))
	}
}

func TestWatchAutoBatchSuppressesPerJobNotify(t *testing.T) {
	runBodyEnv(t)
	resetAutoStateThrottle()
	t.Cleanup(resetAutoStateThrottle)
	got := make(chan *notify.JobNotice, 4)
	Default.notifyJob = func(n *notify.JobNotice) { got <- n }
	notice := newWatchAutoNotice(Default, 1)
	if runWatchAutoBatch(Default, store.ConfigFromObj(store.LoadConfig()), []string{"不在曲库"}, notice) {
		t.Fatal("选中曲目不存在应失败")
	}
	Default.mu.Lock()
	last := Default.lastDone
	Default.mu.Unlock()
	if last == nil || !last.SuppressNotify {
		t.Fatal("实时监控批次任务必须设置 SuppressNotify")
	}
	if jobShouldNotify(last) || jobShouldNotify(&Job{Kind: "auto", SuppressNotify: true}) {
		t.Fatal("带 SuppressNotify 的批次任务不应单独发通知")
	}
	if !jobShouldNotify(&Job{Kind: "auto"}) || jobShouldNotify(&Job{Kind: "scan"}) {
		t.Fatal("普通自动任务应通知，非自动任务不应通知")
	}
	if len(notice.views) != 1 || notice.status != "error" {
		t.Fatalf("批次结果未记入汇总：views=%d status=%q", len(notice.views), notice.status)
	}
	snap := Default.AutoScrapeSnapshot()
	if snap.LastSummary == "" || strings.Contains(snap.LastSummary, "超过") || strings.Contains(snap.LastSummary, "完成") {
		t.Fatalf("普通失败不应记成超时：status=%q summary=%q", snap.LastStatus, snap.LastSummary)
	}
	if part := singleAutoSummaryPart(t, snap.LastSummaryParts); core.Str(part["code"]) != "auto_watch_failed" ||
		core.Str(part["message"]) != snap.LastSummary {
		t.Fatalf("实时监控失败摘要应带结构化段：%v", part)
	}
	notice.send()
	select {
	case n := <-got:
		if n.Kind != "auto" || n.Title != "自动刮削（实时监控 1 首）" {
			t.Fatalf("汇总通知内容不对：%#v", n)
		}
		if n.Status != "error" || n.Summary.Error == "" {
			t.Fatalf("失败汇总通知应带真实状态和原因：%#v", n)
		}
	case <-time.After(time.Second):
		t.Fatal("汇总通知未发出")
	}
	select {
	case n := <-got:
		t.Fatalf("批次任务不应再单独发通知：%#v", n)
	case <-time.After(100 * time.Millisecond):
	}
	freeAutoSlots(t)
}

func TestWaitJobOutcomeDistinguishesFailureAndTimeout(t *testing.T) {
	m := &Manager{}
	for _, st := range []string{"error", "cancelled"} {
		j := &Job{Status: st, Logs: []model.JobLog{}, ID: st}
		done, timedOut := waitJobOutcome(m, j, time.Hour)
		if done || timedOut || j.GetStatus() != st {
			t.Fatalf("%s 任务应判为失败终态而非超时：done=%v timedOut=%v status=%q", st, done, timedOut, j.GetStatus())
		}
	}
	doneJob := &Job{Status: "done", Logs: []model.JobLog{}, ID: "done"}
	if done, timedOut := waitJobOutcome(m, doneJob, time.Hour); !done || timedOut {
		t.Fatalf("done 任务应正常返回：%v/%v", done, timedOut)
	}
	stuck := &Job{Status: "running", Logs: []model.JobLog{}, ID: "stuck"}
	done, timedOut := waitJobOutcome(m, stuck, time.Millisecond)
	if done || !timedOut || stuck.GetStatus() != "cancelling" {
		t.Fatalf("超时任务应区分并标记 cancelling：done=%v timedOut=%v status=%q", done, timedOut, stuck.GetStatus())
	}
}

func singleAutoSummaryPart(t *testing.T, parts []interface{}) map[string]any {
	t.Helper()
	if len(parts) != 1 {
		t.Fatalf("应恰好有一段结构化摘要：%v", parts)
	}
	part, _ := parts[0].(map[string]any)
	if part == nil {
		t.Fatalf("摘要段格式不对：%#v", parts[0])
	}
	return part
}

func TestJobStopSummaryCodes(t *testing.T) {
	for _, tc := range []struct {
		codePrefix, prefix, status, wantCode, wantMsg string
	}{
		{"auto_scan", "扫描", "error", "auto_scan_failed", "扫描失败：网络错误"},
		{"auto_scan", "扫描", "cancelled", "auto_scan_cancelled", "扫描已取消"},
		{"auto_watch", "实时监控自动刮削", "error", "auto_watch_failed", "实时监控自动刮削失败：网络错误"},
		{"auto_watch", "实时监控自动刮削", "cancelled", "auto_watch_cancelled", "实时监控自动刮削已取消"},
	} {
		msg, part := jobStopSummary(tc.codePrefix, tc.prefix, model.JobSnapshot{
			Status: tc.status, Summary: model.NoteParams{"error": "网络错误"},
		})
		if msg != tc.wantMsg || part.Code != tc.wantCode || part.Message != msg {
			t.Fatalf("%s/%s 摘要不对：msg=%q part=%#v", tc.codePrefix, tc.status, msg, part)
		}
	}
}

func TestSettleWatchAutoScrapeCancelledHasSummaryPart(t *testing.T) {
	useTempStore(t)
	resetAutoStateThrottle()
	t.Cleanup(resetAutoStateThrottle)
	j := &Job{Status: "cancelled", ID: "watch-cancel"}
	ok, reason := settleWatchAutoScrape(j, []string{"t1"})
	if ok || reason != "实时监控自动刮削已取消" {
		t.Fatalf("取消应返回失败及原因：ok=%v reason=%q", ok, reason)
	}
	snap := Default.AutoScrapeSnapshot()
	if snap.LastStatus != "cancelled" || snap.LastSummary != reason {
		t.Fatalf("取消状态落盘不对：%#v", snap)
	}
	if part := singleAutoSummaryPart(t, snap.LastSummaryParts); core.Str(part["code"]) != "auto_watch_cancelled" ||
		core.Str(part["message"]) != reason {
		t.Fatalf("取消摘要应带结构化段：%v", part)
	}
}

func TestCombineWatchAutoNoticeFallbackError(t *testing.T) {
	m := NewManager()
	var got []*notify.JobNotice
	m.notifyJob = func(n *notify.JobNotice) { got = append(got, n) }
	tr := newWatchAutoNotice(m, 2)
	tr.recordFailure(model.JobSnapshot{Status: "error"}, "error", "批次失败原因")
	tr.send()
	if len(got) != 1 || got[0].Summary.Error != "批次失败原因" {
		t.Fatalf("汇总通知缺少回退失败原因：%#v", got)
	}
}

// 首批和后续批次 StartAuto 失败时都要发通知，并同步更新自动刮削状态摘要。
func TestWatchAutoStartFailureNotifiesAndUpdatesState(t *testing.T) {
	useTempStore(t)
	resetAutoStateThrottle()
	t.Cleanup(func() {
		resetAutoStateThrottle()
		AutoJobBusy.Revoke()
	})
	m := NewManager()
	var got []*notify.JobNotice
	m.notifyJob = func(n *notify.JobNotice) { got = append(got, n) }

	// 首批启动失败：views 为空，也必须发出 error 通知。
	busyLease, ok := AutoJobBusy.TryAcquire("watch-auto-test")
	if !ok {
		t.Fatal("测试准备：auto 槽位应空闲")
	}
	t.Cleanup(func() { busyLease.Release() })
	first := newWatchAutoNotice(m, 2)
	if runWatchAutoBatch(m, store.ConfigFromObj(store.LoadConfig()), []string{"t1", "t2"}, first) {
		t.Fatal("AutoJobBusy 被占用时首批启动应失败")
	}
	first.send()
	if len(got) != 1 {
		t.Fatalf("首批启动失败应发送一条汇总通知，实际 %d 条", len(got))
	}
	if n := got[0]; n.Status != "error" || n.Kind != "auto" || n.Summary.Error == "" {
		t.Fatalf("首批启动失败通知内容不对：%#v", n)
	}
	snap := m.AutoScrapeSnapshot()
	if snap.LastStatus != "error" || snap.LastSummary == "" {
		t.Fatalf("首批启动失败应更新自动刮削状态：%#v", snap)
	}
	if part := singleAutoSummaryPart(t, snap.LastSummaryParts); core.Str(part["code"]) != "auto_watch_start_failed" {
		t.Fatalf("首批启动失败摘要应带 auto_watch_start_failed：%v", part)
	}

	// 后续批次启动失败：保留已成功批次，整条汇总标记 error。
	later := newWatchAutoNotice(m, 3)
	later.record(model.JobSnapshot{Status: "done", Summary: model.NoteParams{"downloaded": 1}}, "done")
	if runWatchAutoBatch(m, store.ConfigFromObj(store.LoadConfig()), []string{"t3"}, later) {
		t.Fatal("AutoJobBusy 被占用时后续批次启动应失败")
	}
	later.send()
	if len(got) != 2 {
		t.Fatalf("后续批次启动失败应再发一条汇总通知，实际 %d 条", len(got))
	}
	if n := got[1]; n.Status != "error" || n.Summary.Downloaded != 1 || n.Summary.Error == "" {
		t.Fatalf("后续批次启动失败通知内容不对：%#v", n)
	}
}

// mergeTrackState 不能把刚迁移好的基线和 dirty 丢掉：扫描期间被编辑过的曲目
// 会走 trackKeepsWhole 整条保留分支，也必须在保留记录上完成基线规范化。
func TestMergeTrackStateKeepsWholeStillMigratesBaseline(t *testing.T) {
	oldText := fmt.Sprint([]interface{}{
		[]interface{}{int64(5), int64(1700000000)},
		[]interface{}{int64(14), int64(1700000000), "md5"},
		tracksig.RulesVer, "std",
	})
	newSig := []interface{}{
		[]interface{}{int64(5), int64(1700000000123000000)},
		[]interface{}{int64(14), int64(1700000000123000000), "md5"},
		tracksig.RulesVer, "std",
	}
	newDB := roundTripTestSig(t, newSig)
	touched := codec.TrackFromObj(map[string]any{
		"id": "t1", "path": "/m/a.flac", "sig": newDB, "title": "扫描期间刚编辑",
		"auto_sig": oldText, "auto_try_sig": oldText, "edited_at": 200,
	})
	next := codec.TrackFromObj(map[string]any{"id": "t1", "path": "/m/a.flac", "sig": newDB})
	dirty := map[string]bool{}
	got := mergeScanWithCurrentFiles([]model.Track{touched}, []model.Track{next}, 100, nil, dirty)
	want := tracksig.SigKey(newSig)
	if len(got) != 1 || got[0].AutoSig != want || got[0].AutoTrySig != want {
		t.Fatalf("整条保留分支也应迁移旧基线：%v / %v", got[0].AutoSig, got[0].AutoTrySig)
	}
	if !dirty["t1"] || got[0].Title != "扫描期间刚编辑" {
		t.Fatalf("迁移结果需落库且保留编辑内容：dirty=%v title=%q", dirty["t1"], got[0].Title)
	}
}

func TestCarryAutoStateMigratesLegacyBaseline(t *testing.T) {
	oldSig := []interface{}{
		[]interface{}{int64(5), int64(1700000000)},
		[]interface{}{int64(14), int64(1700000000), "md5"},
		tracksig.RulesVer, "std",
	}
	newSig := []interface{}{
		[]interface{}{int64(5), int64(1700000000123000000)},
		[]interface{}{int64(14), int64(1700000000123000000), "md5"},
		tracksig.RulesVer, "std",
	}
	oldDB := roundTripTestSig(t, oldSig)
	newDB := roundTripTestSig(t, newSig)
	oldText := fmt.Sprint(oldSig)
	oldTrack := codec.TrackFromObj(map[string]any{
		"id": "t1", "path": "/m/a.flac", "sig": oldDB,
		"auto_sig": oldText, "auto_try": 2, "auto_try_sig": oldText,
	})
	nextTrack := codec.TrackFromObj(map[string]any{
		"id": "t1", "path": "/m/a.flac", "sig": newSig,
	})
	wantKey := tracksig.SigKey(newSig)

	dirty := map[string]bool{}
	got := carryAutoStateTracks([]model.Track{nextTrack}, []model.Track{oldTrack}, nil, dirty)
	if got[0].AutoSig != wantKey || got[0].AutoTrySig != wantKey {
		t.Fatalf("carryAutoStateTracks 应迁移旧基线：%v / %v", got[0].AutoSig, got[0].AutoTrySig)
	}
	if !dirty["t1"] {
		t.Fatal("迁移后必须标脏")
	}

	// mergeTrackState 从当前库回填 auto 字段后也必须迁移，不能覆盖回旧文本。
	dirty2 := map[string]bool{}
	merged := mergeScanWithCurrentFiles([]model.Track{oldTrack}, []model.Track{nextTrack}, 100, nil, dirty2)
	if len(merged) != 1 || merged[0].AutoSig != wantKey || merged[0].AutoTrySig != wantKey {
		t.Fatalf("mergeTrackState 后基线仍应是规范键：%v / %v", merged[0].AutoSig, merged[0].AutoTrySig)
	}
	if !dirty2["t1"] {
		t.Fatal("merge 阶段迁移后必须标脏")
	}

	// 已经升级到纳秒 sig 的库（旧记录 sig 也是纳秒），旧秒级基线文本同样要迁移。
	upgradedOld := codec.TrackFromObj(map[string]any{
		"id": "t1", "path": "/m/a.flac", "sig": newDB, "auto_sig": oldText,
	})
	got2 := carryAutoStateTracks([]model.Track{nextTrack}, []model.Track{upgradedOld}, nil, map[string]bool{})
	if got2[0].AutoSig != wantKey {
		t.Fatalf("已升级库里的旧秒级基线应迁移：%v", got2[0].AutoSig)
	}

	// 文件真的变了：旧版本的基线不能被改写成新签名，否则会被当成已处理跳过。
	changedSig := []interface{}{
		[]interface{}{int64(6), int64(1700000000123000000)},
		[]interface{}{int64(14), int64(1700000000123000000), "md5"},
		tracksig.RulesVer, "std",
	}
	changedTrack := codec.TrackFromObj(map[string]any{
		"id": "t1", "path": "/m/a.flac", "sig": changedSig,
	})
	got3 := carryAutoStateTracks([]model.Track{changedTrack}, []model.Track{oldTrack}, nil, map[string]bool{})
	if got3[0].AutoSig != oldText {
		t.Fatalf("文件变更时不应迁移旧基线：%v", got3[0].AutoSig)
	}
}

func TestMarkAutoResultCrossFormatBaselineKeepsTry(t *testing.T) {
	initJobsTestData(t)
	sigMem := []interface{}{
		[]interface{}{int64(14), int64(1798344434123456789)},
		[]interface{}{int64(14), int64(1798344434123456791), "md5"},
		tracksig.RulesVer, "std",
	}
	sigDB := roundTripTestSig(t, sigMem)
	oldText := fmt.Sprint(sigMem)
	if err := store.DbChange(func(_ *model.Library, ch *store.Change) {
		ch.DropTable("tracks")
		ch.SetTrack("t1", codec.TrackFromObj(map[string]any{
			"id": "t1", "sig": sigDB, "lrc_path": "/m/a.lrc", "status": "bad",
			"auto_try": 2, "auto_try_sig": oldText, "auto_sig": oldText,
		}))
	}); err != nil {
		t.Fatalf("写测试曲库失败：%v", err)
	}
	if err := markAutoResult([]string{"t1"}); err != nil {
		t.Fatalf("markAutoResult 失败：%v", err)
	}
	rec := readDbForTest()["tracks"].(map[string]any)["t1"].(map[string]any)
	want := tracksig.SigKey(sigMem)
	if core.NumOr(rec["auto_try"], 0) != 3 || core.Str(rec["auto_sig"]) != want || core.Str(rec["auto_try_sig"]) != want {
		t.Fatalf("旧 int64 文本基线遇到数据库 float64 签名不应重置 try：%#v", rec)
	}
}

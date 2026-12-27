package jobs

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/notify"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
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
	if runWatchAutoBatch(Default, store.LoadConfig(), []string{"不在曲库"}, notice) {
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
	notice.send()
	select {
	case n := <-got:
		if n.Kind != "auto" || n.Title != "自动刮削（实时监控 1 首）" {
			t.Fatalf("汇总通知内容不对：%#v", n)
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

func TestCarryAutoStateMigratesLegacyBaseline(t *testing.T) {
	oldSig := []interface{}{
		[]interface{}{int64(5), int64(1700000000)},
		[]interface{}{int64(14), int64(1700000000), "md5"},
		scan.RulesVer, "std",
	}
	newSig := []interface{}{
		[]interface{}{int64(5), int64(1700000000123000000)},
		[]interface{}{int64(14), int64(1700000000123000000), "md5"},
		scan.RulesVer, "std",
	}
	oldDB := roundTripTestSig(t, oldSig)
	newDB := roundTripTestSig(t, newSig)
	oldText := fmt.Sprint(oldSig)
	oldTrack := model.TrackFromObj(map[string]any{
		"id": "t1", "path": "/m/a.flac", "sig": oldDB,
		"auto_sig": oldText, "auto_try": 2, "auto_try_sig": oldText,
	})
	nextTrack := model.TrackFromObj(map[string]any{
		"id": "t1", "path": "/m/a.flac", "sig": newSig,
	})
	wantKey := scan.SigKey(newSig)

	dirty := map[string]bool{}
	got := carryAutoStateTracks([]model.Track{nextTrack}, []model.Track{oldTrack}, nil, dirty)
	if got[0].Extra["auto_sig"] != wantKey || got[0].Extra["auto_try_sig"] != wantKey {
		t.Fatalf("carryAutoStateTracks 应迁移旧基线：%v / %v", got[0].Extra["auto_sig"], got[0].Extra["auto_try_sig"])
	}
	if !dirty["t1"] {
		t.Fatal("迁移后必须标脏")
	}

	// mergeTrackState 从当前库回填 auto 字段后也必须迁移，不能覆盖回旧文本。
	dirty2 := map[string]bool{}
	merged := mergeScanWithCurrentFiles([]model.Track{oldTrack}, []model.Track{nextTrack}, 100, nil, dirty2)
	if len(merged) != 1 || merged[0].Extra["auto_sig"] != wantKey || merged[0].Extra["auto_try_sig"] != wantKey {
		t.Fatalf("mergeTrackState 后基线仍应是规范键：%v", merged[0].Extra)
	}
	if !dirty2["t1"] {
		t.Fatal("merge 阶段迁移后必须标脏")
	}

	// 已经升级到纳秒 sig 的库（旧记录 sig 也是纳秒），旧秒级基线文本同样要迁移。
	upgradedOld := model.TrackFromObj(map[string]any{
		"id": "t1", "path": "/m/a.flac", "sig": newDB, "auto_sig": oldText,
	})
	got2 := carryAutoStateTracks([]model.Track{nextTrack}, []model.Track{upgradedOld}, nil, map[string]bool{})
	if got2[0].Extra["auto_sig"] != wantKey {
		t.Fatalf("已升级库里的旧秒级基线应迁移：%v", got2[0].Extra["auto_sig"])
	}

	// 文件真的变了：旧版本的基线不能被改写成新签名，否则会被当成已处理跳过。
	changedSig := []interface{}{
		[]interface{}{int64(6), int64(1700000000123000000)},
		[]interface{}{int64(14), int64(1700000000123000000), "md5"},
		scan.RulesVer, "std",
	}
	changedTrack := model.TrackFromObj(map[string]any{
		"id": "t1", "path": "/m/a.flac", "sig": changedSig,
	})
	got3 := carryAutoStateTracks([]model.Track{changedTrack}, []model.Track{oldTrack}, nil, map[string]bool{})
	if got3[0].Extra["auto_sig"] != oldText {
		t.Fatalf("文件变更时不应迁移旧基线：%v", got3[0].Extra["auto_sig"])
	}
}

func TestMarkAutoResultCrossFormatBaselineKeepsTry(t *testing.T) {
	initJobsTestData(t)
	sigMem := []interface{}{
		[]interface{}{int64(14), int64(1798344434123456789)},
		[]interface{}{int64(14), int64(1798344434123456791), "md5"},
		scan.RulesVer, "std",
	}
	sigDB := roundTripTestSig(t, sigMem)
	oldText := fmt.Sprint(sigMem)
	if err := store.DbChange(func(_ *model.Library, ch *store.Change) {
		ch.DropTable("tracks")
		ch.SetTrack("t1", model.TrackFromObj(map[string]any{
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
	want := scan.SigKey(sigMem)
	if core.NumOr(rec["auto_try"], 0) != 3 || core.Str(rec["auto_sig"]) != want || core.Str(rec["auto_try_sig"]) != want {
		t.Fatalf("旧 int64 文本基线遇到数据库 float64 签名不应重置 try：%#v", rec)
	}
}

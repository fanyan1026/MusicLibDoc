package jobs

// 任务事件流：seq 单调、环形上限、?after 增量过滤、逐项结果行到事件的字段映射，
// 以及修复/下载执行体真的会把逐项结果发成事件（不能只留在结束后的 summary 里）。

import (
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func snapshotEvents(t *testing.T, snap model.JobSnapshot) []model.JobEvent {
	t.Helper()
	if snap.Events == nil {
		t.Fatal("events 应为非 nil 的 []model.JobEvent")
	}
	return snap.Events
}

// 事件必须带单调 seq，缓冲超限后只留最近 maxJobEvents 条，且 after 过滤按 seq 走。
func TestEmitEventSeqRingAndIncremental(t *testing.T) {
	j := &Job{ID: "ev"}
	total := maxJobEvents + 5
	for i := 0; i < total; i++ {
		j.EmitEvent(EventFailed, "probe", "探测失败", map[string]any{"i": i})
	}
	snap := j.Snapshot()
	if got := snap.EventSeq; got != total {
		t.Fatalf("event_seq 应为 %d，实际 %d", total, got)
	}
	all := snapshotEvents(t, snap)
	if len(all) != maxJobEvents {
		t.Fatalf("事件应只保留最近 %d 条，实际 %d", maxJobEvents, len(all))
	}
	first := all[0]
	if first.Seq != total-maxJobEvents+1 {
		t.Fatalf("截断后第一条 seq 应为 %d，实际 %d", total-maxJobEvents+1, first.Seq)
	}

	// after 落在缓冲内：只回比它新的事件。
	inc := snapshotEvents(t, j.SnapshotAfter(total-3))
	if len(inc) != 3 {
		t.Fatalf("after=%d 应回 3 条，实际 %d", total-3, len(inc))
	}
	head := inc[0]
	if head.Seq != total-2 {
		t.Fatalf("增量首条 seq 应为 %d，实际 %d", total-2, head.Seq)
	}
	// after 超过当前 seq：一条都不该回，但 event_seq 仍要给出来供客户端续拉。
	tail := j.SnapshotAfter(total + 10)
	if n := len(snapshotEvents(t, tail)); n != 0 {
		t.Fatalf("after 超过当前序号不该有事件，实际 %d", n)
	}
	if got := tail.EventSeq; got != total {
		t.Fatalf("event_seq 不应被 after 截断：%d", got)
	}
	// after <= 0 等价于全量。
	if n := len(snapshotEvents(t, j.SnapshotAfter(0))); n != maxJobEvents {
		t.Fatalf("after=0 应等价全量，实际 %d", n)
	}
}

// 日志追加要推进 log_seq（即使日志被环形截断），快照带出单调序号。
func TestJobLogSeqAdvancesWithLogs(t *testing.T) {
	j := &Job{ID: "log-seq"}
	if got := j.Snapshot().LogSeq; got != 0 {
		t.Fatalf("初始 log_seq 应为 0，实际 %d", got)
	}
	j.Logf("info", "第一条")
	j.Logf("warn", "第二条")
	snap := j.Snapshot()
	if snap.LogSeq != 2 || len(snap.Logs) != 2 {
		t.Fatalf("两次日志后 log_seq 应为 2，实际 log_seq=%d logs=%d", snap.LogSeq, len(snap.Logs))
	}
}

// 逐项结果行要映射成 track_id/name/action/code/message/params 齐全的事件；
// 没有 reason_code 的行按类型给稳定默认码，前端不必为缺码写特例。
func TestEmitItemMapsOutcomeRow(t *testing.T) {
	j := &Job{ID: "ev-item"}
	j.EmitItem(EventFailed, map[string]any{
		"id": "t1", "name": "第一首", "action": "replace_lyric",
		"reason": "写歌词失败", "reason_code": "lyrics_write_failed",
		"reason_params": map[string]any{"detail": "permission denied"},
	})
	j.EmitItem(EventSkipped, map[string]any{"id": "t2", "reason": "已有歌词"})
	j.EmitItem(EventDone, map[string]any{"id": "t3", "name": "第三首", "details": "改标签"})
	j.EmitItem(EventFailed, nil) // 空行直接忽略，不能产生无主事件

	evs := snapshotEvents(t, j.Snapshot())
	if len(evs) != 3 {
		t.Fatalf("应只有 3 条事件，实际 %d", len(evs))
	}
	failed := evs[0]
	if failed.Kind != EventFailed || failed.TrackID != "t1" ||
		failed.Name != "第一首" || failed.Action != "replace_lyric" ||
		failed.Code != "lyrics_write_failed" || failed.Message != "写歌词失败" {
		t.Fatalf("失败事件字段不全：%v", failed)
	}
	if failed.Params == nil || core.Str(failed.Params["detail"]) != "permission denied" {
		t.Fatalf("reason_params 应搬进事件 params：%v", failed.Params)
	}

	if evs[1].Code != "item_skipped" {
		t.Fatalf("跳过事件应给默认码 item_skipped，实际 %v", evs[1].Code)
	}
	if evs[2].Code != "item_done" {
		t.Fatalf("成功事件应给默认码 item_done，实际 %v", evs[2].Code)
	}
	if evs[2].Params == nil || core.Str(evs[2].Params["details"]) != "改标签" {
		t.Fatalf("成功行的 details 应搬进 params：%v", evs[2].Params)
	}
}

// 事件里的 params 必须是副本：调用方随后改自己的 map 不能污染已发事件。
func TestEmitEventClonesParams(t *testing.T) {
	j := &Job{ID: "ev-clone"}
	params := map[string]any{"detail": "原始"}
	j.EmitEvent(EventFailed, "probe", "失败", params)
	params["detail"] = "被改"
	evs := snapshotEvents(t, j.Snapshot())
	ev := evs[0]
	if core.Str(ev.Params["detail"]) != "原始" {
		t.Fatalf("事件参数应深拷贝，实际 %v", ev.Params)
	}
}

// 下载执行体的本地跳过必须发事件：事件流与 summary 同源，运行中就能看到原因。
func TestDownloadRunEmitsItemEvents(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	dir := filepath.Join(root, "专辑")
	audio := filepath.Join(dir, "a.flac")
	lrc := filepath.Join(dir, "a.lrc")
	writeTestFile(t, audio, "not-audio")
	writeTestFile(t, lrc, "[00:01.00]第一句\n")
	if err := saveTestTrackObjs([]map[string]any{{
		"id": "ev-dl", "name": "a.flac", "path": audio, "lrc_path": lrc,
	}}, nil); err != nil {
		t.Fatalf("准备曲库失败：%v", err)
	}

	j := Default.StartDownload(DownloadRequest{IDs: []string{"ev-dl"}, HasIDs: true, Mode: "missing"}, "")
	if j == nil {
		t.Fatal("空闲时应当能启动下载任务")
	}
	if status := waitJobEnd(t, j); status != "done" {
		t.Fatalf("下载任务应正常结束，实际 %q", status)
	}
	found := false
	for _, ev := range snapshotEvents(t, j.Snapshot()) {
		if ev.Kind == EventSkipped && ev.Code == "lyrics_exists" && ev.TrackID == "ev-dl" {
			found = true
		}
	}
	if !found {
		t.Fatalf("已有歌词的跳过应发 skipped 事件，实际 %v", j.Snapshot().Events)
	}
}

// 修复执行体的「没有该问题」跳过同样要发事件，且状态码是 issue_absent。
func TestFixRunEmitsItemEvents(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	_, _, rec := fixTrackFixture(t, root)
	plain := filepath.Join(root, "专辑", "02.flac")
	writeTestFile(t, plain, "not-audio")
	other := map[string]any{"id": "ev-f2", "name": "02.flac", "path": plain}
	if err := saveTestTrackObjs([]map[string]any{rec, other}, nil); err != nil {
		t.Fatalf("准备曲库失败：%v", err)
	}

	j := Default.StartFix(FixRequest{
		IDs:     []string{"f1", "ev-f2"},
		HasIDs:  true,
		Actions: []string{"to_simplified"},
		DryRun:  boolPtr(true),
	}, "")
	if j == nil {
		t.Fatal("空闲时应当能启动修复任务")
	}
	if status := waitJobEnd(t, j); status != "done" {
		t.Fatalf("预检修复应正常结束，实际 %q", status)
	}
	kinds := map[string]string{}
	for _, ev := range snapshotEvents(t, j.Snapshot()) {
		kinds[ev.TrackID] = ev.Kind + "/" + ev.Code
	}
	if got := kinds["ev-f2"]; got != EventSkipped+"/issue_absent" {
		t.Fatalf("没有该问题的曲目应发 skipped/issue_absent 事件，实际 %q（全部 %v）", got, kinds)
	}
	if got := kinds["f1"]; got != EventDone+"/item_done" {
		t.Fatalf("预检命中的曲目应发 done 事件，实际 %q（全部 %v）", got, kinds)
	}
}

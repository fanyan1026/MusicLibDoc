package jobs

// 任务事件流：seq 单调、环形上限、?after 增量过滤、逐项结果行到事件的字段映射，
// 以及修复/下载执行体真的会把逐项结果发成事件（不能只留在结束后的 summary 里）。

import (
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
)

// 事件必须带单调 seq，缓冲超限后只留最近 maxJobEvents 条，且 after 过滤按 seq 走。
func TestEmitEventSeqRingAndIncremental(t *testing.T) {
	j := &Job{ID: "ev"}
	total := maxJobEvents + 5
	for i := 0; i < total; i++ {
		j.EmitEvent(EventFailed, "probe", "探测失败", core.Obj{"i": i})
	}
	snap := j.Snapshot()
	if got := int(core.NumOr(snap["event_seq"], 0)); got != total {
		t.Fatalf("event_seq 应为 %d，实际 %d", total, got)
	}
	all := objList(snap["events"])
	if len(all) != maxJobEvents {
		t.Fatalf("事件应只保留最近 %d 条，实际 %d", maxJobEvents, len(all))
	}
	first, _ := all[0].(core.Obj)
	if got := int(core.NumOr(first["seq"], 0)); got != total-maxJobEvents+1 {
		t.Fatalf("截断后第一条 seq 应为 %d，实际 %d", total-maxJobEvents+1, got)
	}

	// after 落在缓冲内：只回比它新的事件。
	inc := objList(j.SnapshotAfter(total - 3)["events"])
	if len(inc) != 3 {
		t.Fatalf("after=%d 应回 3 条，实际 %d", total-3, len(inc))
	}
	head, _ := inc[0].(core.Obj)
	if got := int(core.NumOr(head["seq"], 0)); got != total-2 {
		t.Fatalf("增量首条 seq 应为 %d，实际 %d", total-2, got)
	}
	// after 超过当前 seq：一条都不该回，但 event_seq 仍要给出来供客户端续拉。
	tail := j.SnapshotAfter(total + 10)
	if n := len(objList(tail["events"])); n != 0 {
		t.Fatalf("after 超过当前序号不该有事件，实际 %d", n)
	}
	if got := int(core.NumOr(tail["event_seq"], 0)); got != total {
		t.Fatalf("event_seq 不应被 after 截断：%d", got)
	}
	// after <= 0 等价于全量。
	if n := len(objList(j.SnapshotAfter(0)["events"])); n != maxJobEvents {
		t.Fatalf("after=0 应等价全量，实际 %d", n)
	}
}

// 逐项结果行要映射成 track_id/name/action/code/message/params 齐全的事件；
// 没有 reason_code 的行按类型给稳定默认码，前端不必为缺码写特例。
func TestEmitItemMapsOutcomeRow(t *testing.T) {
	j := &Job{ID: "ev-item"}
	j.EmitItem(EventFailed, core.Obj{
		"id": "t1", "name": "第一首", "action": "replace_lyric",
		"reason": "写歌词失败", "reason_code": "lyrics_write_failed",
		"reason_params": core.Obj{"detail": "permission denied"},
	})
	j.EmitItem(EventSkipped, core.Obj{"id": "t2", "reason": "已有歌词"})
	j.EmitItem(EventDone, core.Obj{"id": "t3", "name": "第三首", "details": "改标签"})
	j.EmitItem(EventFailed, nil) // 空行直接忽略，不能产生无主事件

	evs := objList(j.Snapshot()["events"])
	if len(evs) != 3 {
		t.Fatalf("应只有 3 条事件，实际 %d", len(evs))
	}
	failed, _ := evs[0].(core.Obj)
	if core.Str(failed["kind"]) != EventFailed || core.Str(failed["track_id"]) != "t1" ||
		core.Str(failed["name"]) != "第一首" || core.Str(failed["action"]) != "replace_lyric" ||
		core.Str(failed["code"]) != "lyrics_write_failed" || core.Str(failed["message"]) != "写歌词失败" {
		t.Fatalf("失败事件字段不全：%v", failed)
	}
	params, _ := failed["params"].(core.Obj)
	if params == nil || core.Str(params["detail"]) != "permission denied" {
		t.Fatalf("reason_params 应搬进事件 params：%v", failed["params"])
	}

	skipped, _ := evs[1].(core.Obj)
	if core.Str(skipped["code"]) != "item_skipped" {
		t.Fatalf("跳过事件应给默认码 item_skipped，实际 %v", skipped["code"])
	}
	done, _ := evs[2].(core.Obj)
	if core.Str(done["code"]) != "item_done" {
		t.Fatalf("成功事件应给默认码 item_done，实际 %v", done["code"])
	}
	doneParams, _ := done["params"].(core.Obj)
	if doneParams == nil || core.Str(doneParams["details"]) != "改标签" {
		t.Fatalf("成功行的 details 应搬进 params：%v", done["params"])
	}
}

// 事件里的 params 必须是副本：调用方随后改自己的 map 不能污染已发事件。
func TestEmitEventClonesParams(t *testing.T) {
	j := &Job{ID: "ev-clone"}
	params := core.Obj{"detail": "原始"}
	j.EmitEvent(EventFailed, "probe", "失败", params)
	params["detail"] = "被改"
	evs := objList(j.Snapshot()["events"])
	ev, _ := evs[0].(core.Obj)
	p, _ := ev["params"].(core.Obj)
	if core.Str(p["detail"]) != "原始" {
		t.Fatalf("事件参数应深拷贝，实际 %v", p)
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
	if err := library.Tracks.SaveBatch([]core.Obj{{
		"id": "ev-dl", "name": "a.flac", "path": audio, "lrc_path": lrc,
	}}, nil); err != nil {
		t.Fatalf("准备曲库失败：%v", err)
	}

	j := Default.StartDownload(core.Obj{"ids": []interface{}{"ev-dl"}, "mode": "missing"}, "")
	if j == nil {
		t.Fatal("空闲时应当能启动下载任务")
	}
	if status := waitJobEnd(t, j); status != "done" {
		t.Fatalf("下载任务应正常结束，实际 %q", status)
	}
	found := false
	for _, item := range objList(j.Snapshot()["events"]) {
		ev, _ := item.(core.Obj)
		if core.Str(ev["kind"]) == EventSkipped && core.Str(ev["code"]) == "lyrics_exists" &&
			core.Str(ev["track_id"]) == "ev-dl" {
			found = true
		}
	}
	if !found {
		t.Fatalf("已有歌词的跳过应发 skipped 事件，实际 %v", j.Snapshot()["events"])
	}
}

// 修复执行体的「没有该问题」跳过同样要发事件，且状态码是 issue_absent。
func TestFixRunEmitsItemEvents(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	_, _, rec := fixTrackFixture(t, root)
	plain := filepath.Join(root, "专辑", "02.flac")
	writeTestFile(t, plain, "not-audio")
	other := core.Obj{"id": "ev-f2", "name": "02.flac", "path": plain}
	if err := library.Tracks.SaveBatch([]core.Obj{rec, other}, nil); err != nil {
		t.Fatalf("准备曲库失败：%v", err)
	}

	j := Default.StartFix(core.Obj{
		"ids":     []interface{}{"f1", "ev-f2"},
		"actions": []interface{}{"to_simplified"},
		"dry_run": true,
	}, "")
	if j == nil {
		t.Fatal("空闲时应当能启动修复任务")
	}
	if status := waitJobEnd(t, j); status != "done" {
		t.Fatalf("预检修复应正常结束，实际 %q", status)
	}
	kinds := map[string]string{}
	for _, item := range objList(j.Snapshot()["events"]) {
		ev, _ := item.(core.Obj)
		kinds[core.Str(ev["track_id"])] = core.Str(ev["kind"]) + "/" + core.Str(ev["code"])
	}
	if got := kinds["ev-f2"]; got != EventSkipped+"/issue_absent" {
		t.Fatalf("没有该问题的曲目应发 skipped/issue_absent 事件，实际 %q（全部 %v）", got, kinds)
	}
	if got := kinds["f1"]; got != EventDone+"/item_done" {
		t.Fatalf("预检命中的曲目应发 done 事件，实际 %q（全部 %v）", got, kinds)
	}
}

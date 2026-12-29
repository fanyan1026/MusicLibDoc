package jobs

// 修复任务（fixRun）与下载任务（downloadRun）执行体的用例。
//
// 这两条主干之前覆盖率接近 0：它们决定「逐首写盘/改名」与「哪些曲目会被自动
// 覆盖歌词」。用例只走本地分支（预检、缺省跳过、取消落盘、改名回滚），
// 不触发任何平台网络请求。

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// objList 读 summary 里的 []interface{} 结果列表。
func objList(v interface{}) []interface{} {
	l, _ := v.([]interface{})
	return l
}

func boolPtr(b bool) *bool { return &b }

// fixTrack 造一条「繁简转换」可修的曲目：音频是假文件，歌词带繁体字。
func fixTrackFixture(t *testing.T, root string) (audio, lrc string, rec map[string]any) {
	t.Helper()
	dir := filepath.Join(root, "专辑")
	audio = filepath.Join(dir, "01.flac")
	lrc = filepath.Join(dir, "01.lrc")
	writeTestFile(t, audio, "not-audio")
	writeTestFile(t, lrc, "[00:01.00]繁體歌詞\n")
	return audio, lrc, map[string]any{
		"id": "f1", "name": "01.flac", "path": audio, "lrc_path": lrc,
		"issues": []interface{}{map[string]any{"code": "traditional_text", "fix": "to_simplified"}},
	}
}

// 预检：只对确实有该问题的曲目跑动作，别的曲目计入「问题不存在」跳过，
// 且一个字节都不能写进歌词文件。
func TestFixRunDryRunSkipsAbsentIssue(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	_, lrc, rec := fixTrackFixture(t, root)
	plain := filepath.Join(root, "专辑", "02.flac")
	writeTestFile(t, plain, "not-audio")
	other := map[string]any{"id": "f2", "name": "02.flac", "path": plain}
	if err := saveTestTrackObjs([]map[string]any{rec, other}, nil); err != nil {
		t.Fatalf("准备曲库失败：%v", err)
	}

	j := Default.StartFix(FixRequest{
		IDs:     []string{"f1", "f2"},
		HasIDs:  true,
		Actions: []string{"to_simplified"},
		DryRun:  boolPtr(true),
	}, "")
	if j == nil {
		t.Fatal("空闲时应当能启动修复任务")
	}
	if status := waitJobEnd(t, j); status != "done" {
		t.Fatalf("预检修复应正常结束，实际 %q（summary=%v logs=%v）", status, j.Summary, j.Logs)
	}
	if n := len(objList(j.Summary["applied"])); n != 1 {
		t.Fatalf("预检命中 1 首，实际 applied=%v", j.Summary["applied"])
	}
	if n := len(objList(j.Summary["skipped"])); n != 1 {
		t.Fatalf("没有该问题的曲目应计入跳过，实际 skipped=%v", j.Summary["skipped"])
	}
	if b, _ := j.Summary["dry_run"].(bool); !b {
		t.Fatalf("summary.dry_run 应为 true：%v", j.Summary)
	}
	if snap := j.Snapshot(); snap.MessageCode != "fix_precheck_done" {
		t.Fatalf("预检完成码应为 fix_precheck_done，实际 %v", snap.MessageCode)
	}
	raw, err := os.ReadFile(lrc)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "歌词") || !strings.Contains(string(raw), "詞") {
		t.Fatalf("预检模式不得改写歌词文件，实际内容 %q", string(raw))
	}
}

// 正式模式：歌词真的被转写、结果落回曲库，任务给出 fix_done。
func TestFixRunWritesConvertedLyric(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	_, lrc, rec := fixTrackFixture(t, root)
	if err := saveTestTrackObjs([]map[string]any{rec}, nil); err != nil {
		t.Fatalf("准备曲库失败：%v", err)
	}

	// StartFix 默认按预检运行，正式写盘必须显式传 dry_run=false。
	j := Default.StartFix(FixRequest{
		IDs:     []string{"f1"},
		HasIDs:  true,
		Actions: []string{"to_simplified"},
		DryRun:  boolPtr(false),
	}, "")
	if j == nil {
		t.Fatal("空闲时应当能启动修复任务")
	}
	if status := waitJobEnd(t, j); status != "done" {
		t.Fatalf("修复应正常结束，实际 %q（summary=%v logs=%v）", status, j.Summary, j.Logs)
	}
	if n := len(objList(j.Summary["applied"])); n != 1 {
		t.Fatalf("应修复 1 首，实际 applied=%v failed=%v", j.Summary["applied"], j.Summary["failed"])
	}
	if n := len(objList(j.Summary["failed"])); n != 0 {
		t.Fatalf("不应有失败项：%v", j.Summary["failed"])
	}
	if snap := j.Snapshot(); snap.MessageCode != "fix_done" {
		t.Fatalf("完成码应为 fix_done，实际 %v", snap.MessageCode)
	}
	raw, err := os.ReadFile(lrc)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "詞") {
		t.Fatalf("正式模式应把繁体歌词改写为简体，实际内容 %q", string(raw))
	}
	if trackObjByID("f1") == nil {
		t.Fatal("修复结果必须落回曲库，不能只改磁盘")
	}
}

// 修复范围非法时要在动文件之前停下。
func TestFixRunPrepareRejectsBadSelections(t *testing.T) {
	runBodyEnv(t)
	mk := func() *fixRun {
		j := &Job{JobState: jobState{Status: "running", Logs: []model.JobLog{}, Summary: map[string]any{}}, ID: "fix"}
		return &fixRun{j: j}
	}

	r := mk()
	r.actions = []string{"rename_lrc"}
	if r.prepare() {
		t.Fatal("指定动作却没有曲目 ID 时必须拒绝执行（否则等于全库改名）")
	}
	if core.Str(r.j.Summary["error"]) == "" {
		t.Fatalf("拒绝执行时要写清原因：%v", r.j.Summary)
	}

	r = mk()
	// ids 解析为空但调用方确实带了 ids 字段：说明勾选的曲目全都不在曲库了。
	r.hadIDs = true
	if r.prepare() {
		t.Fatal("勾选曲目都不在曲库时必须停下，不能回退全库")
	}
	if core.Str(r.j.Summary["error"]) == "" {
		t.Fatalf("拒绝执行时要写清原因：%v", r.j.Summary)
	}

	if err := saveTestTrackObjs([]map[string]any{{"id": "x1", "name": "a.flac"}}, nil); err != nil {
		t.Fatalf("准备曲库失败：%v", err)
	}
	r = mk()
	if !r.prepare() {
		t.Fatal("没给范围时应回退到整个曲库")
	}
	if len(r.targets) != 1 || r.targets[0] != "x1" {
		t.Fatalf("全库目标应为 [x1]，实际 %v", r.targets)
	}
	if r.j.Total != 1 {
		t.Fatalf("任务总数应为 1，实际 %d", r.j.Total)
	}
}

// 曲库落盘失败时必须尽量把改名搬回去，并把这一批全部计入失败：
// 否则曲库仍指向旧路径，文件却已经在新路径上，下次扫描会重建记录、人工标记全丢。
func TestFixRunReportSaveFailureRollsBackRenames(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	oldA := filepath.Join(root, "旧名.flac")
	newA := filepath.Join(root, "新名.flac")
	writeTestFile(t, newA, "audio")
	oldB := filepath.Join(root, "旧B.flac")
	goneNew := filepath.Join(root, "已不存在.flac")

	j := &Job{JobState: jobState{Status: "running", Logs: []model.JobLog{}, Summary: map[string]any{}}, ID: "fix"}
	r := &fixRun{j: j}
	r.pendingBase = []model.Track{{ID: "a", Path: oldA}, {ID: "b", Path: oldB}}
	r.pendingFresh = []model.Track{{ID: "a", Path: newA}, {ID: "b", Path: goneNew}}
	r.pendingApplied = []jobDoneItem{
		{ID: "a", Action: "rename_audio"},
		{ID: "b", Action: "rename_audio"},
	}

	r.reportSaveFailure(errors.New("磁盘已满"))
	if _, err := os.Stat(oldA); err != nil {
		t.Fatalf("改名应被回滚到旧路径：%v", err)
	}
	if _, err := os.Stat(newA); err == nil {
		t.Fatal("回滚后新路径不应继续存在")
	}
	if n := len(r.failed); n != 2 {
		t.Fatalf("整批失败应全部计入 failed，实际 %d 条：%v", n, r.failed)
	}
	// 本批里有一条改名回滚失败：整批都要按「已尽量回滚」提示，避免用户误以为
	// 磁盘和曲库已经对齐。
	for _, row := range r.failed {
		if row.ReasonCode != "library_save_failed_rollback" {
			t.Fatalf("有回滚失败时要用 rollback 原因码：%+v", row)
		}
	}
	codes := map[string]bool{}
	for _, l := range j.Logs {
		codes[l.LogCode] = true
	}
	if !codes["fix_rollback_ok"] || !codes["fix_rollback_fail"] {
		t.Fatalf("回滚成功/失败都要留日志，实际 %v", j.Logs)
	}

	// 回滚全部成功时用普通原因码。
	oldC := filepath.Join(root, "旧C.flac")
	newC := filepath.Join(root, "新C.flac")
	writeTestFile(t, newC, "audio")
	r2 := &fixRun{j: &Job{JobState: jobState{Status: "running", Logs: []model.JobLog{}, Summary: map[string]any{}}, ID: "fix2"}}
	r2.pendingBase = []model.Track{{ID: "c", Path: oldC}}
	r2.pendingFresh = []model.Track{{ID: "c", Path: newC}}
	r2.pendingApplied = []jobDoneItem{{ID: "c", Action: "rename_audio"}}
	r2.reportSaveFailure(errors.New("磁盘已满"))
	if n := len(r2.failed); n != 1 {
		t.Fatalf("应记 1 条失败，实际 %v", r2.failed)
	}
	row := r2.failed[0]
	if row.ReasonCode != "library_save_failed" {
		t.Fatalf("回滚全部成功时原因码应为 library_save_failed：%+v", row)
	}
}

// 取消时已处理的结果必须先落盘，否则磁盘上已改的标签在曲库里没有登记。
func TestFixRunCancelFlushesBeforeExit(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	j := &Job{JobState: jobState{Status: "running", Logs: []model.JobLog{}, Summary: map[string]any{}}, ID: "fix"}
	r := &fixRun{
		j:              j,
		pendingFresh:   []model.Track{{ID: "c1", Name: "a.flac"}},
		pendingApplied: []jobDoneItem{{ID: "c1", Action: "to_simplified"}},
		dryRun:         false,
	}
	r.cancel()
	if trackObjByID("c1") == nil {
		t.Fatal("取消时也要先把已处理结果写进曲库")
	}
	if j.GetStatus() != "cancelled" {
		t.Fatalf("取消后状态=%q", j.GetStatus())
	}
	if b, _ := j.Summary["cancelled"].(bool); !b {
		t.Fatalf("summary 要标出 cancelled：%v", j.Summary)
	}
	if n := len(objList(j.Summary["applied"])); n != 1 {
		t.Fatalf("已落盘的成功项应计入 applied，实际 %v", j.Summary["applied"])
	}
}

// 不带 actions 时由问题清单自动推导动作：手工确认项与「下载歌词」不自动执行，
// 已经是目标状态的曲目按 ErrNoChange 计入跳过而不是已处理。
func TestFixRunAutoActionsAndNoChange(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	dir := filepath.Join(root, "专辑")
	audio := filepath.Join(dir, "01.flac")
	lrc := filepath.Join(dir, "01.lrc")
	writeTestFile(t, audio, "not-audio")
	writeTestFile(t, lrc, "[00:01.00]已经是简体了\n")
	rec := map[string]any{
		"id": "f1", "name": "01.flac", "path": audio, "lrc_path": lrc,
		"issues": []interface{}{
			map[string]any{"code": "traditional_text", "fix": "to_simplified"},
			map[string]any{"code": "lyric_missing", "fix": "download_lyric"},
			map[string]any{"code": "filename_mismatch", "fix": "rename_lrc", "manual": true},
		},
	}
	if err := saveTestTrackObjs([]map[string]any{rec}, nil); err != nil {
		t.Fatalf("准备曲库失败：%v", err)
	}

	j := Default.StartFix(FixRequest{IDs: []string{"f1"}, HasIDs: true, Zh: "t2s", DryRun: boolPtr(true)}, "")
	if j == nil {
		t.Fatal("空闲时应当能启动修复任务")
	}
	if status := waitJobEnd(t, j); status != "done" {
		t.Fatalf("自动修复应正常结束，实际 %q（summary=%v logs=%v）", status, j.Summary, j.Logs)
	}
	if n := len(objList(j.Summary["applied"])); n != 0 {
		t.Fatalf("本来就没有繁体字，不应计入已处理：%v", j.Summary["applied"])
	}
	skipped := objList(j.Summary["skipped"])
	if len(skipped) != 1 {
		t.Fatalf("应只有 1 条「无需修改」跳过，实际 %v", skipped)
	}
	row, ok := noteRow(skipped[0])
	if !ok || core.Str(row["reason_code"]) != "no_change" {
		t.Fatalf("跳过原因码应为 no_change：%v", skipped[0])
	}
}

// 进循环前就已被取消：逐首处理必须立刻刹车，并走 cancel 收尾。
func TestFixRunCancelledBeforeLoop(t *testing.T) {
	runBodyEnv(t)
	j := &Job{JobState: jobState{Status: "running", Logs: []model.JobLog{}, Summary: map[string]any{}}, ID: "fix"}
	if !j.RequestCancel() {
		t.Fatal("运行中的任务应可取消")
	}
	r := &fixRun{j: j, targets: []string{"x1", "x2"}}
	r.run()
	if j.GetStatus() != "cancelled" {
		t.Fatalf("取消后状态=%q", j.GetStatus())
	}
}

// 取消刚好落在 run() 末尾检查之后：finish() 也必须补走 cancelled 收尾，
// 不能把任务永远留在 running，也不能覆盖成 done。
func TestFinishAfterLateCancelMarksCancelled(t *testing.T) {
	runBodyEnv(t)
	fixJob := &Job{JobState: jobState{Status: "running", Logs: []model.JobLog{}, Summary: map[string]any{}}, ID: "fix"}
	fixJob.RequestCancel()
	(&fixRun{j: fixJob}).finish()
	if fixJob.GetStatus() != "cancelled" {
		t.Fatalf("修复任务迟到取消后状态=%q", fixJob.GetStatus())
	}
	if b, _ := fixJob.Summary["cancelled"].(bool); !b {
		t.Fatalf("修复任务迟到取消后 summary 应标 cancelled：%v", fixJob.Summary)
	}

	dlJob := &Job{JobState: jobState{Status: "running", Logs: []model.JobLog{}, Summary: map[string]any{}}, ID: "dl"}
	dlJob.RequestCancel()
	(&downloadRun{j: dlJob}).finish()
	if dlJob.GetStatus() != "cancelled" {
		t.Fatalf("下载任务迟到取消后状态=%q", dlJob.GetStatus())
	}
	if b, _ := dlJob.Summary["cancelled"].(bool); !b {
		t.Fatalf("下载任务迟到取消后 summary 应标 cancelled：%v", dlJob.Summary)
	}
}

// 下载任务：已有歌词 / 纯音乐 / 不在曲库 / 已人工确认这四类都必须本地跳过，
// 一个平台请求都不发（这里没有任何网络桩，一旦发请求用例会失败或超时）。
func TestDownloadRunSkipsLocally(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	dir := filepath.Join(root, "专辑")
	aAudio := filepath.Join(dir, "a.flac")
	aLrc := filepath.Join(dir, "a.lrc")
	bAudio := filepath.Join(dir, "b.flac")
	dAudio := filepath.Join(dir, "d.flac")
	dLrc := filepath.Join(dir, "d.lrc")
	for _, p := range []string{aAudio, bAudio, dAudio} {
		writeTestFile(t, p, "not-audio")
	}
	writeTestFile(t, aLrc, "[00:01.00]第一句\n")
	writeTestFile(t, dLrc, "[00:01.00]第一句\n")
	recs := []map[string]any{
		{"id": "a", "name": "a.flac", "path": aAudio, "lrc_path": aLrc},
		{"id": "b", "name": "b.flac", "path": bAudio, "instrumental": true},
		{"id": "d", "name": "d.flac", "path": dAudio, "lrc_path": dLrc, "perfect": true},
	}
	if err := saveTestTrackObjs(recs, nil); err != nil {
		t.Fatalf("准备曲库失败：%v", err)
	}

	j := Default.StartDownload(DownloadRequest{
		IDs:          []string{"a", "b", "d", "不在曲库"},
		HasIDs:       true,
		Mode:         "selected",
		OverwriteIDs: []string{"d"},
	}, "")
	if j == nil {
		t.Fatal("空闲时应当能启动下载任务")
	}
	if status := waitJobEnd(t, j); status != "done" {
		t.Fatalf("下载任务应正常结束，实际 %q（summary=%v logs=%v）", status, j.Summary, j.Logs)
	}
	if n := len(objList(j.Summary["downloaded"])); n != 0 {
		t.Fatalf("这些曲目都不该去平台取词：%v", j.Summary["downloaded"])
	}
	if n := len(objList(j.Summary["skipped"])); n != 4 {
		t.Fatalf("4 首应全部本地跳过，实际 %v", j.Summary["skipped"])
	}
	reasons := map[string]bool{}
	for _, item := range objList(j.Summary["skipped"]) {
		row, ok := noteRow(item)
		if !ok {
			t.Fatalf("跳过项应为对象行：%v", item)
		}
		reasons[core.Str(row["reason_code"])] = true
	}
	for _, want := range []string{"lyrics_exists_no_overwrite", "instrumental_skip", "lyrics_manual_keep", "track_not_in_library"} {
		if !reasons[want] {
			t.Fatalf("缺少跳过原因 %s，实际 %v", want, reasons)
		}
	}
	if snap := j.Snapshot(); snap.MessageCode != "lyrics_download_done" {
		t.Fatalf("完成码应为 lyrics_download_done，实际 %v", snap.MessageCode)
	}
}

// 下载范围非法时不能回退成「全库补词」，否则用户点错一次就会整库重下。
func TestDownloadRunPrepareRejectsBadSelections(t *testing.T) {
	runBodyEnv(t)
	mk := func() *downloadRun {
		j := &Job{JobState: jobState{Status: "running", Logs: []model.JobLog{}, Summary: map[string]any{}}, ID: "dl"}
		return &downloadRun{j: j}
	}

	r := mk()
	r.albumIDs = []string{"不存在的专辑"}
	if r.prepare() {
		t.Fatal("选了专辑但专辑里没有曲目时必须停下")
	}
	if core.Str(r.j.Summary["error"]) == "" {
		t.Fatalf("拒绝执行时要写清原因：%v", r.j.Summary)
	}

	r = mk()
	// ids 字段存在但解析为空：勾选的曲目已经都不在曲库了。
	r.hadIDs = true
	if r.prepare() {
		t.Fatal("勾选曲目都不在曲库时必须停下")
	}

	lrc := filepath.Join(t.TempDir(), "b.lrc")
	writeTestFile(t, lrc, "[00:01.00]第一句\n")
	if err := saveTestTrackObjs([]map[string]any{
		{"id": "x1", "name": "a.flac"},
		{"id": "x2", "name": "b.flac", "lrc_path": lrc},
	}, nil); err != nil {
		t.Fatalf("准备曲库失败：%v", err)
	}
	r = mk()
	if !r.prepare() {
		t.Fatal("没给范围时应回退到缺歌词曲目")
	}
	if len(r.targets) != 1 || r.targets[0] != "x1" {
		t.Fatalf("只应补缺歌词的曲目，实际 %v", r.targets)
	}
}

// 取消时先落盘再退出：已经写入的歌词必须在曲库里登记。
func TestDownloadRunCancelFlushesPending(t *testing.T) {
	runBodyEnv(t)
	j := &Job{JobState: jobState{Status: "running", Logs: []model.JobLog{}, Summary: map[string]any{}}, ID: "dl"}
	r := &downloadRun{
		j:                 j,
		mode:              "missing",
		downloaded:        []downloadDoneItem{{ID: "old"}},
		pendingFresh:      []model.Track{{ID: "p1", Name: "a.flac"}},
		pendingDownloaded: []downloadDoneItem{{ID: "p1"}},
	}
	r.cancel()
	if trackObjByID("p1") == nil {
		t.Fatal("取消前已写入的歌词必须登记进曲库")
	}
	if j.GetStatus() != "cancelled" {
		t.Fatalf("取消后状态=%q", j.GetStatus())
	}
	if n := len(objList(j.Summary["downloaded"])); n != 2 {
		t.Fatalf("已落盘项要并入 downloaded，实际 %v", j.Summary["downloaded"])
	}
	if b, _ := j.Summary["cancelled"].(bool); !b {
		t.Fatalf("summary 要标出 cancelled：%v", j.Summary)
	}
}

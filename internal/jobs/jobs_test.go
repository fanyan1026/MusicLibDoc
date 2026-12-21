package jobs

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

func newTestJob() *Job {
	return &Job{
		ID:      "j1",
		Title:   "测试任务",
		Kind:    "scan",
		Status:  "queued",
		Started: time.Now(),
		Logs:    []core.Obj{},
		Summary: core.Obj{},
	}
}

// 扫描快照里的 full 必须来自真实启动入口：只给 Job 手工塞 Request 的测试会绕开
// 构造函数，掩盖「真入口从不保存 Request、full 永远是 false」的问题。
func TestScanSnapshotExposesFullFlag(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	file := filepath.Join(root, "album", "01 - 晴天.flac")
	writeTestFile(t, file, "not-audio")

	full := Default.StartScan(true, "", "std")
	if full == nil {
		t.Fatal("空闲时应当能启动扫描")
	}
	if v, ok := full.Snapshot()["full"]; !ok || v != true {
		t.Fatalf("全量扫描的快照应带 full=true，实际 %#v", full.Snapshot()["full"])
	}
	waitJobEnd(t, full)
	freeScanSlot(t)
	if v, ok := full.Snapshot()["full"]; !ok || v != true {
		t.Fatalf("任务结束后仍应保留 full=true，实际 %#v", full.Snapshot()["full"])
	}

	inc := Default.StartScan(false, "", "std")
	if inc == nil {
		t.Fatal("空闲时应当能启动增量扫描")
	}
	if v, ok := inc.Snapshot()["full"]; !ok || v != false {
		t.Fatalf("增量扫描的快照应带 full=false，实际 %#v", inc.Snapshot()["full"])
	}
	waitJobEnd(t, inc)
	freeScanSlot(t)

	// 非扫描任务不应带 full，避免前端误判为可续扫。
	fixJob := &Job{ID: "j3", Kind: "fix", Status: "done", Request: core.Obj{"full": true}, Logs: []core.Obj{}, Summary: core.Obj{}}
	if _, ok := fixJob.Snapshot()["full"]; ok {
		t.Fatal("非扫描任务不应带 full")
	}
}

func TestJobProgressSnapshot(t *testing.T) {
	j := newTestJob()
	j.SetTotal(10)
	j.Tick(4, "处理中")
	j.SetStage("scan", "扫描目录")
	snap := j.Snapshot()
	if snap["total"] != 10 || snap["progress"] != 4 {
		t.Fatalf("进度快照不对：%#v", snap)
	}
	if snap["stage"] != "scan" || snap["message"] != "扫描目录" {
		t.Fatalf("阶段/消息不对：%#v", snap)
	}
	if _, ok := snap["queue_pos"]; !ok {
		t.Fatal("queued 任务快照应带 queue_pos")
	}
	if j.GetStatus() != "queued" {
		t.Fatalf("状态=%q", j.GetStatus())
	}
}

// TickC 要同时写中文进度和稳定 message code；Tick / SetStage 必须把上一轮
// 的 code 清掉，否则前端会拿旧模板翻译新的纯数据进度。
func TestJobTickCarriesMessageCode(t *testing.T) {
	j := newTestJob()
	j.TickC(3, "正在匹配平台专辑（3/10）", "lyrics_album_match_progress",
		core.Obj{"done": 3, "total": 10})
	snap := j.Snapshot()
	if snap["message_code"] != "lyrics_album_match_progress" {
		t.Fatalf("TickC 未带 message_code：%#v", snap)
	}
	params, _ := snap["message_params"].(core.Obj)
	if int(core.NumOr(params["done"], 0)) != 3 {
		t.Fatalf("TickC 未带参数：%#v", snap)
	}
	j.Tick(4, "下一首.flac")
	snap = j.Snapshot()
	if _, ok := snap["message_code"]; ok {
		t.Fatalf("Tick 应清掉上一轮的 message_code：%#v", snap)
	}
}

// 动态任务标题要带稳定标题码，前端才能把「自动刮削（N 首）」翻成英文。
func TestJobTitleCodeSnapshot(t *testing.T) {
	j := newJobC("自动刮削（3 首）", "auto", "auto_scrape_job", core.Obj{"n": 3})
	snap := j.Snapshot()
	if snap["title"] != "自动刮削（3 首）" {
		t.Fatalf("中文兜底标题丢了：%#v", snap)
	}
	if snap["title_code"] != "auto_scrape_job" {
		t.Fatalf("title_code 未进快照：%#v", snap)
	}
	params, _ := snap["title_params"].(core.Obj)
	if int(core.NumOr(params["n"], 0)) != 3 {
		t.Fatalf("title_params 未进快照：%#v", snap)
	}

	// 没有标题码的静态标题不应凭空多出字段，前端继续按中文原文查表。
	plain := newTestJob().Snapshot()
	if _, ok := plain["title_code"]; ok {
		t.Fatalf("静态标题不应带 title_code：%#v", plain)
	}
}

// 扫描进度带 code 的走 TickC；逐文件进度只有文件名，必须回退到 Tick，
// 否则前端会拿「已发现 N 个音频」的模板去翻译文件名。
func TestTickScanProgressRouting(t *testing.T) {
	j := newTestJob()
	tickScanProgress(j, 0, scan.Progress{
		Text: "已发现 2 个音频 / 1 个歌词", Code: "scan_discovered",
		Params: core.Obj{"n": 2, "lrc": 1},
	})
	snap := j.Snapshot()
	if snap["message_code"] != "scan_discovered" {
		t.Fatalf("带 code 的进度未走 TickC：%#v", snap)
	}
	if params, _ := snap["message_params"].(core.Obj); int(core.NumOr(params["lrc"], 0)) != 1 {
		t.Fatalf("进度参数丢失：%#v", snap)
	}

	tickScanProgress(j, 1, scan.Progress{Text: "周杰伦 - 晴天.flac"})
	snap = j.Snapshot()
	if snap["message"] != "周杰伦 - 晴天.flac" {
		t.Fatalf("逐文件进度文案不对：%#v", snap)
	}
	if _, ok := snap["message_code"]; ok {
		t.Fatalf("逐文件进度应清掉 message_code：%#v", snap)
	}
}

func TestJobCancelAndAbort(t *testing.T) {
	j := newTestJob()
	if !j.RequestCancel() {
		t.Fatal("queued 任务应可取消")
	}
	if j.GetStatus() != "cancelled" {
		t.Fatalf("排队任务取消后状态=%q", j.GetStatus())
	}
	if !j.Cancelled() {
		t.Fatal("取消标记未生效")
	}
	if j.RequestCancel() {
		t.Fatal("已取消任务不应再次取消")
	}

	done := &Job{Status: "done", Started: time.Now()}
	if done.RequestCancel() {
		t.Fatal("已完成任务不应可取消")
	}
}

func TestEmptyScanBlocked(t *testing.T) {
	if !emptyScanBlocked(0, 10) {
		t.Fatal("新扫描 0 首、旧库非空时应阻断")
	}
	if emptyScanBlocked(5, 10) || emptyScanBlocked(0, 0) {
		t.Fatal("非空结果或空库不应阻断")
	}
}

func TestMergeWatchOrphans(t *testing.T) {
	root := filepath.Join("vol", "music")
	out := mergeWatchOrphansSkip(
		[]string{filepath.Join(root, "keep"), filepath.Join("other", "orphan")},
		[]string{filepath.Join(root, "new"), filepath.Join(root, "new")},
		[]string{root},
		nil)
	want := []string{
		filepath.Join("other", "orphan"),
		filepath.Join(root, "new"),
	}
	if !reflect.DeepEqual(out, want) {
		t.Fatalf("合并结果=%v，应为 %v", out, want)
	}
}

func TestInAnyRootAndWatchRemovalRoots(t *testing.T) {
	root := filepath.Join("vol", "music")
	if !inAnyRoot(root, []string{root}) {
		t.Fatal("根目录自身应算在范围内")
	}
	if !inAnyRoot(filepath.Join(root, "a", "b.flac"), []string{root}) {
		t.Fatal("子路径应算在范围内")
	}
	if inAnyRoot(filepath.Join("vol", "music2", "a"), []string{root}) {
		t.Fatal("同前缀的兄弟目录不应算在范围内")
	}
	if inAnyRoot("", []string{root}) {
		t.Fatal("空路径不应算在范围内")
	}

	roots := []string{root, filepath.Join("vol", "music2")}
	got := watchRemovalRoots(roots, []string{root})
	if len(got) != 1 || got[0] != roots[1] {
		t.Fatalf("删除判定范围=%v", got)
	}
	if got := watchRemovalRoots(roots, nil); len(got) != 2 {
		t.Fatalf("无坏目录时应原样返回：%v", got)
	}
}

func TestVerifyHelpers(t *testing.T) {
	if got := verifyNormBody("Hello, 世界！ 123"); got != "hello世界123" {
		t.Fatalf("verifyNormBody=%q", got)
	}
	if core.VerifySongKey("Hello") == "" {
		t.Fatal("歌名 key 不应为空")
	}
	if got := verifyBodyText("[00:01.00]第一句\n[00:03.00]第二句"); got != "第一句\n第二句" {
		t.Fatalf("verifyBodyText=%q", got)
	}
	lines := VerifyLyricLines("[00:01.00]第一句\n[00:03.00]第二句")
	if len(lines) != 2 {
		t.Fatalf("歌词行=%v", lines)
	}
}

func TestBigramsAndSimilarity(t *testing.T) {
	bg := bigrams("abc")
	if !bg["ab"] || !bg["bc"] || len(bg) != 2 {
		t.Fatalf("bigrams(abc)=%v", bg)
	}
	if bg := bigrams("a"); !bg["a"] {
		t.Fatalf("单字符 bigrams=%v", bg)
	}
	if got := LyricSimilarityPy("abc", "abc"); got != 1.0 {
		t.Fatalf("相同文本相似度=%v", got)
	}
	if got := LyricSimilarityPy("abc", "xyz"); got != 0.0 {
		t.Fatalf("完全不同文本相似度=%v", got)
	}
}

func TestRenamedScopeIDs(t *testing.T) {
	recs := []core.Obj{
		{"prev_id": "old1", "id": "new1"},
		{"prev_id": "old2", "id": ""},
	}
	got := renamedScopeIDs([]string{"old1", "old2", "keep"}, recs)
	want := []string{"new1", "old2", "keep"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("重命名后 ID=%v，应为 %v", got, want)
	}
}

func TestCompletedAutoIDs(t *testing.T) {
	j := &Job{Started: time.Now(), Summary: core.Obj{"scope_ids": []interface{}{"a", "b"}}}
	if got := completedAutoIDs(j, []string{"fallback"}); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("应优先读任务 summary：%v", got)
	}
	if got := completedAutoIDs(nil, []string{"fallback"}); !reflect.DeepEqual(got, []string{"fallback"}) {
		t.Fatalf("无任务应回退：%v", got)
	}
}

func TestShortPaths(t *testing.T) {
	paths := []string{filepath.Join("a", "1.flac"), filepath.Join("b", "2.flac"), filepath.Join("c", "3.flac")}
	got := shortPaths(paths, 2)
	if len(got) != 3 || got[0] != "1.flac" || got[2] != "等 3 个" {
		t.Fatalf("shortPaths=%v", got)
	}
}

func TestSnapshotCarriesMessageCode(t *testing.T) {
	j := newTestJob()
	j.SetStageC("扫描", "正在匹配 3 首歌词…", "lyrics_match_start", core.Obj{"n": 3})
	snap := j.Snapshot()
	if snap["message_code"] != "lyrics_match_start" {
		t.Fatalf("message_code=%v", snap["message_code"])
	}
	params, ok := snap["message_params"].(map[string]interface{})
	if !ok || core.NumOr(params["n"], 0) != 3 {
		t.Fatalf("message_params=%#v", snap["message_params"])
	}
	j.SetStage("完成", "扫描已取消，曲库未改动")
	snap = j.Snapshot()
	if _, ok := snap["message_code"]; ok {
		t.Fatalf("固定消息不应带旧 code: %#v", snap)
	}
}

func TestLogCCarriesCode(t *testing.T) {
	j := newTestJob()
	j.LogC("warn", "扫描已取消，曲库未改动", "scan_cancelled")
	last := j.Logs[len(j.Logs)-1]
	if last["log_code"] != "scan_cancelled" || last["m"] != "扫描已取消，曲库未改动" {
		t.Fatalf("log entry=%#v", last)
	}
	j.Logf("info", "扫描已取消，曲库未改动")
	last = j.Logs[len(j.Logs)-1]
	if _, ok := last["log_code"]; ok {
		t.Fatalf("Logf 不应带 log_code: %#v", last)
	}
	j.LogP("error", "下载结果：3 首曲库保存失败：磁盘已满", "lyrics_save_failed", core.Obj{"n": 3, "detail": "磁盘已满"})
	last = j.Logs[len(j.Logs)-1]
	params, ok := last["log_params"].(core.Obj)
	if last["log_code"] != "lyrics_save_failed" || !ok || core.NumOr(params["n"], 0) != 3 {
		t.Fatalf("LogP entry=%#v", last)
	}
}

func TestSetStageCAddsInternalDetailCode(t *testing.T) {
	j := newTestJob()
	params := core.Obj{"detail": "磁盘已满"}
	j.SetStageC("失败", "保存失败：磁盘已满", "scan_save_failed", params)
	snap := j.Snapshot()
	got, ok := snap["message_params"].(core.Obj)
	if !ok || got["detail_code"] != core.InternalDetailCode {
		t.Fatalf("message_params = %#v", snap["message_params"])
	}
	if _, ok := params["detail_code"]; ok {
		t.Fatalf("SetStageC 不应修改调用方 map：%#v", params)
	}

	j.SetStageC("失败", "写入失败", "lyrics_write_failed", core.Obj{"detail": "x", "detail_code": "lrc_write_io"})
	got, ok = j.Snapshot()["message_params"].(core.Obj)
	if !ok || got["detail_code"] != "lrc_write_io" {
		t.Fatalf("已有明细码不应被覆盖：%#v", got)
	}
}

func TestJobErrorAndWarnDetailsGetInternalCode(t *testing.T) {
	for _, level := range []string{"error", "warn"} {
		j := newTestJob()
		j.LogP(level, "磁盘已满", "operation_failed", core.Obj{"detail": "磁盘已满"})
		last := j.Logs[len(j.Logs)-1]
		params, ok := last["log_params"].(core.Obj)
		if !ok || params["detail_code"] != core.InternalDetailCode {
			t.Fatalf("%s 日志未补明细码：%#v", level, last)
		}
	}
	j := newTestJob()
	j.LogP("error", "写入失败", "lyrics_write_failed", core.Obj{"detail": "x", "detail_code": "lrc_write_io"})
	last := j.Logs[len(j.Logs)-1]
	params, ok := last["log_params"].(core.Obj)
	if !ok || params["detail_code"] != "lrc_write_io" {
		t.Fatalf("日志已有明细码不应被覆盖：%#v", last)
	}
}

func TestJobInfoDetailDoesNotBecomeInternalError(t *testing.T) {
	j := newTestJob()
	j.LogP("info", "Song：纯音乐", "verify_item", core.Obj{"name": "Song", "detail": "纯音乐"})
	last := j.Logs[len(j.Logs)-1]
	params, ok := last["log_params"].(core.Obj)
	if !ok || params["detail"] != "纯音乐" {
		t.Fatalf("info 日志参数丢失：%#v", last)
	}
	if _, exists := params["detail_code"]; exists {
		t.Fatalf("正常 info detail 不应变成内部错误：%#v", last)
	}
}

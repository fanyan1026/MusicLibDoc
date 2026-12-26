package jobs

// 扫描任务执行体（scanRun.execute 主轴）的端到端用例。
//
// 之前这一整条链路（扫描 → 三道保护 → 合并旧记录 → 写库 → 收尾）覆盖率为 0：
// 它决定「一次扫描到底会不会把曲库改坏」，尤其是空扫描保护与空根保留逻辑，
// 一旦回归就是整库被清空。用例把曲库与音乐目录都放到临时目录，不碰真实数据。

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// wireScanHooks 补上生产环境由 main 注入的扫描回调。单跑 jobs 包测试时它们是
// nil，一进到 buildTrack 就会空指针（被任务兜成 job_aborted）。
func wireScanHooks(t *testing.T) {
	t.Helper()
	oldClone, oldManualOf, oldManual := scan.CloneObj, scan.ManualOf, scan.ApplyManual
	oldVerdict, oldCompare := scan.ApplyVerdict, scan.ApplyCompare
	oldTracks, oldMeta := scan.TrackList, scan.LoadAlbumMeta
	t.Cleanup(func() {
		scan.CloneObj, scan.ManualOf, scan.ApplyManual = oldClone, oldManualOf, oldManual
		scan.ApplyVerdict, scan.ApplyCompare = oldVerdict, oldCompare
		scan.TrackList, scan.LoadAlbumMeta = oldTracks, oldMeta
	})
	scan.CloneObj = core.CloneObj
	scan.ManualOf = func(rec map[string]any) map[string]any { return nil }
	scan.ApplyManual = func(rec, manual, recManual map[string]any) map[string]any { return rec }
	scan.ApplyVerdict = func(rec map[string]any, rules string) bool { return false }
	scan.ApplyCompare = func(rec map[string]any, rules string) bool { return false }
	scan.TrackList = func() []map[string]any { return nil }
	scan.LoadAlbumMeta = func() map[string]any { return map[string]any{} }
}

// runBodyEnv 准备干净的曲库 + 指定音乐根，供扫描/修复/下载执行体用例共用。
func runBodyEnv(t *testing.T, roots ...string) {
	t.Helper()
	newTestManager(t)
	wireScanHooks(t)
	clearTestLibrary(t)
	dirs := make([]interface{}, 0, len(roots))
	for _, r := range roots {
		dirs = append(dirs, r)
	}
	cfg := store.LoadConfig()
	cfg["music_dirs"] = dirs
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("写配置失败：%v", err)
	}
}

// clearTestLibrary 清空内存曲库。这里故意不调 store.ResetDBForTest：它会把
// dataVersion 归零，而 sortedTrackKeys 的缓存键是 (版本号, 曲目数)，多条用例
// 各自从 0 数起就会撞上同一条键，TrackList 会读到上一条用例的键集合（表现为
// 曲库突然变 0 首）。只走 UpdateTracks 让版本号单调递增。
func clearTestLibrary(t *testing.T) {
	t.Helper()
	clear := func() {
		if err := store.UpdateTracksChange(func(_ map[string]model.Track, ch *store.Change) {
			ch.DropTable("tracks")
		}); err != nil {
			t.Fatalf("清空曲库失败：%v", err)
		}
	}
	clear()
	t.Cleanup(clear)
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// freeScanSlot 等扫描槽位真正释放。任务把状态置 done 之后还要跑 defer 才释放，
// 紧接着再启动下一个扫描会撞上「槽位仍被占」的 409。
func freeScanSlot(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !ScanJobBusy.Load() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("扫描槽位没有在 3s 内释放，后续扫描会一直被 409 挡住")
}

// 全量扫描的正常路径：曲目写进曲库、统计与完成结论都要对，槽位必须释放。
func TestScanRunFullWritesLibrary(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	album := filepath.Join(root, "周杰伦", "七里香")
	writeTestFile(t, filepath.Join(album, "01 - 晴天.flac"), "not-audio")
	writeTestFile(t, filepath.Join(album, "02 - 七里香.flac"), "not-audio")
	writeTestFile(t, filepath.Join(album, "01 - 晴天.lrc"), "[00:01.00]第一句\n[00:02.00]第二句\n")

	j := Default.StartScan(true, "", "zh")
	if j == nil {
		t.Fatal("空闲时应当能启动扫描")
	}
	if status := waitJobEnd(t, j); status != "done" {
		t.Fatalf("扫描应正常结束，实际 %q（summary=%v logs=%v）", status, j.Summary, j.Logs)
	}
	if got := int(core.NumOr(j.Summary["tracks"], -1)); got != 2 {
		t.Fatalf("summary.tracks=%d，应为 2：%v", got, j.Summary)
	}
	if got := int(core.NumOr(j.Summary["added"], -1)); got != 2 {
		t.Fatalf("首次扫描应新增 2 首，实际 added=%v", j.Summary["added"])
	}
	if b, _ := j.Summary["full"].(bool); !b {
		t.Fatalf("完整扫描的 summary.full 应为 true：%v", j.Summary)
	}
	if snap := j.Snapshot(); snap.MessageCode != "scan_done_full" {
		t.Fatalf("完整扫描应带 scan_done_full 完成码，实际 %v", snap.MessageCode)
	}
	if n := len(library.Tracks.ListTracks()); n != 2 {
		t.Fatalf("曲库应有 2 条记录，实际 %d", n)
	}
	freeScanSlot(t)
}

// 某个音乐根「上次有曲目、本次 0 首」时只保留该根的旧记录，其它根照常更新，
// 自动刮削基线（auto_*）不能因为重扫就丢掉。
func TestScanRunPreservesEmptyRootRecords(t *testing.T) {
	base := t.TempDir()
	rootA := filepath.Join(base, "根A")
	rootB := filepath.Join(base, "根B")
	runBodyEnv(t, rootA, rootB)
	a := filepath.Join(rootA, "album", "01.flac")
	b := filepath.Join(rootB, "album", "02.flac")
	writeTestFile(t, a, "not-audio")
	writeTestFile(t, b, "not-audio")

	first := Default.StartScan(true, "", "")
	if status := waitJobEnd(t, first); status != "done" {
		t.Fatalf("首次扫描应正常结束，实际 %q", status)
	}
	if n := len(library.Tracks.ListTracks()); n != 2 {
		t.Fatalf("首次扫描后曲库应有 2 首，实际 %d（summary=%v logs=%v）", n, first.Summary, first.Logs)
	}
	freeScanSlot(t)

	// 给两条记录写上自动刮削基线，验证重扫时会被 carryAutoState 带过去。
	if err := store.UpdateTracksChange(func(tracks map[string]model.Track, ch *store.Change) {
		for id, tr := range tracks {
			rec := tr.Obj()
			rec["auto_sig"] = "sig-" + core.Str(rec["id"])
			rec["auto_try"] = 3
			ch.SetTrack(id, model.TrackFromObj(rec))
		}
	}); err != nil {
		t.Fatalf("写刮削基线失败：%v", err)
	}

	// 根 B 变成空目录（挂载点掉线）：该根旧记录必须保留，否则等于误删曲库。
	if err := os.Remove(b); err != nil {
		t.Fatal(err)
	}

	j := Default.StartScan(false, "", "")
	if status := waitJobEnd(t, j); status != "done" {
		t.Fatalf("增量扫描应正常结束，实际 %q（summary=%v）", status, j.Summary)
	}
	if n := len(library.Tracks.ListTracks()); n != 2 {
		t.Fatalf("空根下的旧记录被误删：曲库只剩 %d 首", n)
	}
	kept := false
	for _, l := range j.Logs {
		if l.LogCode == "scan_empty_roots" {
			kept = true
		}
	}
	if !kept {
		t.Fatalf("应记录空根保留日志：%v", j.Logs)
	}
	rec := trackObjByID(scan.TrackID(a))
	if rec == nil {
		t.Fatal("正常根下的曲目应在第二次扫描后仍在曲库")
	}
	if got := int(core.NumOr(rec["auto_try"], 0)); got != 3 {
		t.Fatalf("自动刮削基线没有跨扫描保留：auto_try=%v", rec["auto_try"])
	}
	freeScanSlot(t)
}

// 一首都没扫到时必须拦住：曲库原样保留，并在 summary 里说明原因。
func TestScanRunEmptyResultKeepsLibrary(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	a := filepath.Join(root, "album", "01.flac")
	writeTestFile(t, a, "not-audio")

	if status := waitJobEnd(t, Default.StartScan(true, "", "")); status != "done" {
		t.Fatalf("首次扫描应正常结束，实际 %q", status)
	}
	if n := len(library.Tracks.ListTracks()); n != 1 {
		t.Fatalf("首次扫描后曲库应有 1 首，实际 %d", n)
	}
	freeScanSlot(t)

	if err := os.Remove(a); err != nil {
		t.Fatal(err)
	}
	j := Default.StartScan(true, "全量扫描", "")
	if status := waitJobEnd(t, j); status != "done" {
		t.Fatalf("空扫描应按正常结束处理，实际 %q（summary=%v）", status, j.Summary)
	}
	if core.Str(j.Summary["warning"]) == "" {
		t.Fatalf("空扫描必须给出警告：%v", j.Summary)
	}
	if got := int(core.NumOr(j.Summary["previous"], -1)); got != 1 {
		t.Fatalf("summary.previous=%d，应为 1", got)
	}
	if n := len(library.Tracks.ListTracks()); n != 1 {
		t.Fatalf("空扫描保护失效：曲库被改成 %d 首", n)
	}
	freeScanSlot(t)
}

// 目录配置缺失 / 不可读：都要在动曲库之前停住，并给出可读的原因。
func TestScanRunPrepareDirsFailures(t *testing.T) {
	base := t.TempDir()
	runBodyEnv(t)
	j := Default.StartScan(false, "", "")
	if status := waitJobEnd(t, j); status != "done" {
		t.Fatalf("没有音乐目录时应正常结束（提示去配置），实际 %q", status)
	}
	if core.Str(j.Summary["warning"]) == "" {
		t.Fatalf("没有音乐目录时必须提示：%v", j.Summary)
	}
	freeScanSlot(t)

	runBodyEnv(t, filepath.Join(base, "不存在的目录"))
	j = Default.StartScan(false, "", "")
	if status := waitJobEnd(t, j); status != "error" {
		t.Fatalf("音乐目录不可读应报错结束，实际 %q（summary=%v）", status, j.Summary)
	}
	if core.Str(j.Summary["error"]) == "" {
		t.Fatalf("应给出不可读原因：%v", j.Summary)
	}
	freeScanSlot(t)
}

// 取消与坏根这两类结果都不能写库：用同步方法直调验证保护分支本身。
func TestScanRunGuardResultBlocksWrite(t *testing.T) {
	runBodyEnv(t)

	cancelled := Default.NewJob("扫描", "scan")
	cancelled.Status = "running"
	if !cancelled.RequestCancel() {
		t.Fatal("运行中的扫描应可取消")
	}
	cr := &scanRun{j: cancelled}
	cr.res = scan.ScanResult{Tracks: []model.Track{model.TrackFromObj(map[string]any{"id": "a"})}}
	if cr.guardResult() {
		t.Fatal("已取消的扫描不得继续写库")
	}
	if cancelled.GetStatus() != "cancelled" {
		t.Fatalf("取消后状态应为 cancelled，实际 %q", cancelled.GetStatus())
	}

	bad := Default.NewJob("扫描", "scan")
	bad.Status = "running"
	br := &scanRun{j: bad}
	br.res = scan.ScanResult{BadRoots: []string{filepath.Join(t.TempDir(), "掉线目录")}}
	if br.guardResult() {
		t.Fatal("有坏根时不得用残缺结果替换曲库")
	}
	if bad.GetStatus() != "error" {
		t.Fatalf("坏根应报错结束，实际 %q", bad.GetStatus())
	}
	if core.Str(bad.Summary["error"]) == "" {
		t.Fatalf("坏根必须写进 summary：%v", bad.Summary)
	}
}

func TestScanCompleteForRecovery(t *testing.T) {
	if !scanCompleteForRecovery(scan.ScanResult{}) {
		t.Fatal("无坏根/未中断/无读取失败的扫描应判为完整")
	}
	cases := []struct {
		name string
		res  scan.ScanResult
	}{
		{"stopped", scan.ScanResult{Stopped: true}},
		{"incomplete", scan.ScanResult{Incomplete: true}},
		{"bad_roots", scan.ScanResult{BadRoots: []string{"/m/offline"}}},
	}
	for _, tc := range cases {
		if scanCompleteForRecovery(tc.res) {
			t.Fatalf("%s 结果不得用于损坏曲库恢复", tc.name)
		}
	}
}

// 写库前用户点了取消：commitDB 必须放弃提交，曲库保持不变。
func TestScanRunCommitDBCancelled(t *testing.T) {
	runBodyEnv(t)
	j := Default.NewJob("扫描", "scan")
	j.Status = "running"
	r := &scanRun{j: j, full: true, started: time.Now().Unix()}
	r.snap = model.LibraryFromObj(map[string]any{"tracks": map[string]any{}, "albums": map[string]any{}})
	r.prevTracks = []model.Track{}
	r.tracks = []model.Track{model.TrackFromObj(map[string]any{"id": "a", "path": filepath.Join(t.TempDir(), "a.flac")})}
	r.res = scan.ScanResult{Stats: map[string]any{}, Tracks: []model.Track{model.TrackFromObj(map[string]any{"id": "a"})}}
	r.buildDB()

	if !j.RequestCancel() {
		t.Fatal("运行中的扫描应可取消")
	}
	if r.commitDB() {
		t.Fatal("取消后不得提交曲库")
	}
	if j.GetStatus() != "cancelled" {
		t.Fatalf("取消后状态应为 cancelled，实际 %q", j.GetStatus())
	}
	if n := len(library.Tracks.ListTracks()); n != 0 {
		t.Fatalf("取消的扫描不应写入任何曲目，实际 %d 首", n)
	}
}

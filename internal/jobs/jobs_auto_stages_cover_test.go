package jobs

// 全自动整理管线（autoRun 各 stage）的用例。
//
// 管线里网络相关阶段（专辑匹配、标签刮削、按首取词）在单测里一律按请求开关
// 关掉，只跑「扫描 → 纯音乐占位 → 本地修复 → 统一格式 → 收尾」这条本地主干：
// 它才是决定自动整理会不会改坏文件、会不会把空扫描结果写库的部分。

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/state"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// freeAutoSlots 等全自动与扫描两个槽位都释放，否则下一个任务会直接被 409 挡住。
func freeAutoSlots(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !AutoJobBusy.Held() && !ScanSlotHeld() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("全自动/扫描槽位没有在 3s 内释放")
}

// localAutoReq 是「只跑本地阶段」的请求底座：关掉全部联网阶段。
func localAutoReq(req AutoRequest) AutoRequest {
	if req.AlbumMatch == nil {
		req.AlbumMatch = boolRef(false)
	}
	if req.TagFix == nil {
		req.TagFix = boolRef(false)
	}
	if req.Download == nil {
		req.Download = boolRef(false)
	}
	return req
}

// 选中范围的全自动：纯音乐占位、本地修复、统一格式都要在真实文件上生效。
func TestAutoRunScopedPipelineLocalStages(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	dir := filepath.Join(root, "专辑")
	aAudio := filepath.Join(dir, "01 - 晴天.flac")
	aLrc := filepath.Join(dir, "01 - 晴天.lrc")
	bAudio := filepath.Join(dir, "02 - 雨声.flac")
	writeTestFile(t, aAudio, "not-audio")
	writeTestFile(t, aLrc, "[00:01.00]繁體歌詞\n")
	writeTestFile(t, bAudio, "not-audio")
	if err := saveTestTrackObjs([]map[string]any{
		{
			"id": "a1", "name": "01 - 晴天.flac", "path": aAudio, "lrc_path": aLrc,
			"issues": []interface{}{map[string]any{"code": "traditional_text", "fix": "to_simplified"}},
		},
		{"id": "b1", "name": "02 - 雨声.flac", "path": bAudio, "instrumental": true},
	}, nil); err != nil {
		t.Fatalf("准备曲库失败：%v", err)
	}

	j := Default.StartAuto(localAutoReq(AutoRequest{IDs: []string{"a1", "b1"}, Zh: "t2s"}), "")
	if j == nil {
		t.Fatal("空闲时应当能启动全自动整理")
	}
	if status := waitJobEnd(t, j); status != "done" {
		t.Fatalf("全自动应正常结束，实际 %q（summary=%v logs=%v）", status, j.Summary, j.Logs)
	}
	if snap := j.Snapshot(); snap.MessageCode != "auto_all_done" {
		t.Fatalf("完成码应为 auto_all_done，实际 %v", snap.MessageCode)
	}
	if got := int(core.NumOr(j.Summary["instrumental"], 0)); got != 1 {
		t.Fatalf("应为 1 首纯音乐写占位歌词，实际 %v", j.Summary["instrumental"])
	}
	if got := int(core.NumOr(j.Summary["fixed"], 0)); got < 1 {
		t.Fatalf("应至少修复 1 首（繁转简），实际 %v", j.Summary["fixed"])
	}
	raw, err := os.ReadFile(aLrc)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "詞") {
		t.Fatalf("自动修复应把繁体歌词改成简体，实际 %q", string(raw))
	}
	inst := trackObjByID("b1")
	if inst == nil || core.Str(inst["lrc_path"]) == "" {
		t.Fatalf("纯音乐占位歌词必须回填曲库：%v", inst)
	}
	freeAutoSlots(t)
}

// 预检模式：不做任何写入，完成码与文案都要标明「未写入」。
func TestAutoRunDryRunPipeline(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	bAudio := filepath.Join(root, "专辑", "02 - 雨声.flac")
	writeTestFile(t, bAudio, "not-audio")
	if err := saveTestTrackObjs([]map[string]any{
		{"id": "b1", "name": "02 - 雨声.flac", "path": bAudio, "instrumental": true},
	}, nil); err != nil {
		t.Fatalf("准备曲库失败：%v", err)
	}

	j := Default.StartAuto(localAutoReq(AutoRequest{IDs: []string{"b1"}, DryRun: true}), "")
	if j == nil {
		t.Fatal("空闲时应当能启动全自动整理")
	}
	if status := waitJobEnd(t, j); status != "done" {
		t.Fatalf("预检应正常结束，实际 %q（summary=%v logs=%v）", status, j.Summary, j.Logs)
	}
	if snap := j.Snapshot(); snap.MessageCode != "auto_all_done_precheck" {
		t.Fatalf("预检完成码应为 auto_all_done_precheck，实际 %v", snap.MessageCode)
	}
	if b, _ := j.Summary["dry_run"].(bool); !b {
		t.Fatalf("summary.dry_run 应为 true：%v", j.Summary)
	}
	if _, err := os.Stat(filepath.Join(root, "专辑", "02 - 雨声.lrc")); err == nil {
		t.Fatal("预检模式不得真的写占位歌词")
	}
	freeAutoSlots(t)
}

// 选中的曲目全都不在曲库：必须报错停下，不能回退成整库。
func TestAutoRunScopedSelectionMissing(t *testing.T) {
	runBodyEnv(t)
	j := Default.StartAuto(localAutoReq(AutoRequest{IDs: []string{"不在曲库"}}), "")
	if j == nil {
		t.Fatal("空闲时应当能启动全自动整理")
	}
	if status := waitJobEnd(t, j); status != "error" {
		t.Fatalf("选中曲目不存在时应报错结束，实际 %q", status)
	}
	if core.Str(j.Summary["error"]) == "" {
		t.Fatalf("应写清失败原因：%v", j.Summary)
	}
	if snap := j.Snapshot(); snap.MessageCode != "auto_selection_missing" {
		t.Fatalf("失败码应为 auto_selection_missing，实际 %v", snap.MessageCode)
	}
	freeAutoSlots(t)
}

// 整库全自动：扫描结果必须落库，后续阶段在真实扫描记录上继续跑。
func TestAutoRunLibraryScanPipeline(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	album := filepath.Join(root, "周杰伦", "七里香")
	writeTestFile(t, filepath.Join(album, "01 - 晴天.flac"), "not-audio")
	writeTestFile(t, filepath.Join(album, "01 - 晴天.lrc"), "[00:01.00]繁體歌詞\n")

	j := Default.StartAuto(localAutoReq(AutoRequest{Zh: "t2s"}), "")
	if j == nil {
		t.Fatal("空闲时应当能启动全自动整理")
	}
	if status := waitJobEnd(t, j); status != "done" {
		t.Fatalf("整库全自动应正常结束，实际 %q（summary=%v logs=%v）", status, j.Summary, j.Logs)
	}
	if got := int(core.NumOr(j.Summary["tracks"], -1)); got != 1 {
		t.Fatalf("summary.tracks=%d，应为 1：%v", got, j.Summary)
	}
	if n := len(library.Tracks.ListTracks()); n != 1 {
		t.Fatalf("扫描结果必须写进曲库，实际 %d 首", n)
	}
	freeAutoSlots(t)
}

// 整库全自动遇到空扫描：曲库原样保留，任务按完成结束并给出警告。
func TestAutoRunLibraryScanEmptyBlocked(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	a := filepath.Join(root, "album", "01.flac")
	writeTestFile(t, a, "not-audio")

	if status := waitJobEnd(t, Default.StartAuto(localAutoReq(AutoRequest{}), "")); status != "done" {
		t.Fatalf("首次整库全自动应正常结束，实际 %q", status)
	}
	if n := len(library.Tracks.ListTracks()); n != 1 {
		t.Fatalf("首次全自动后曲库应有 1 首，实际 %d", n)
	}
	freeAutoSlots(t)

	if err := os.Remove(a); err != nil {
		t.Fatal(err)
	}
	j := Default.StartAuto(localAutoReq(AutoRequest{}), "")
	if status := waitJobEnd(t, j); status != "done" {
		t.Fatalf("空扫描应按完成结束，实际 %q（summary=%v）", status, j.Summary)
	}
	if core.Str(j.Summary["warning"]) == "" {
		t.Fatalf("空扫描必须给出警告：%v", j.Summary)
	}
	if n := len(library.Tracks.ListTracks()); n != 1 {
		t.Fatalf("空扫描保护失效：曲库被改成 %d 首", n)
	}
	freeAutoSlots(t)
}

// 各阶段按请求开关整体跳过；专辑匹配还有「预检跳过」与「没有专辑 ID」两条早退。
func TestAutoRunStageSkipsByRequest(t *testing.T) {
	runBodyEnv(t)
	j := newJobC("全自动", "auto", "", nil)
	a := newAutoRun(j, AutoRequest{})

	a.doDownload = false
	if !a.downloadStage() {
		t.Fatal("关掉下载阶段应直接放行")
	}
	a.doLocalFix = false
	if !a.fixStage() {
		t.Fatal("关掉本地修复应直接放行")
	}
	a.doTagFix = false
	if !a.tagStage() {
		t.Fatal("关掉标签刮削应直接放行")
	}
	a.doInstrumental = false
	if !a.instrumentalStage() {
		t.Fatal("关掉纯音乐占位应直接放行")
	}
	a.doAlbumMatch = false
	if !a.albumStage() {
		t.Fatal("关掉专辑匹配应直接放行")
	}

	a.doAlbumMatch = true
	a.dryRun = true
	if !a.albumStage() {
		t.Fatal("预检模式应跳过专辑匹配")
	}
	a.dryRun = false
	a.source = nil
	if !a.albumStage() {
		t.Fatal("没有专辑 ID 时应跳过专辑匹配")
	}

	// 标签阶段的取片：范围内过滤与整库两条都要能跑。
	a.scoped = true
	a.trackIDs = []string{"不在曲库"}
	if got := a.trackListInScope(); len(got) != 0 {
		t.Fatalf("范围内没有曲目时不应取到任何记录：%v", got)
	}
	a.scoped = false
	if got := a.trackListInScope(); len(got) != 0 {
		t.Fatalf("空曲库时不应取到任何记录：%v", got)
	}
}

// 用户点了取消：各阶段都要在动手之前刹车，并走 cancel 收尾。
func TestAutoRunStagesStopOnCancel(t *testing.T) {
	runBodyEnv(t)
	cases := []struct {
		name    string
		prepare func(a *autoRun)
		run     func(a *autoRun) bool
	}{
		{
			name:    "补歌词",
			prepare: func(a *autoRun) { a.doDownload = true; a.source = []model.Track{{ID: "ghost"}} },
			run:     func(a *autoRun) bool { return a.downloadStage() },
		},
		{
			name:    "本地修复",
			prepare: func(a *autoRun) { a.doLocalFix = true },
			run:     func(a *autoRun) bool { return a.fixStage() },
		},
		{
			name: "纯音乐",
			prepare: func(a *autoRun) {
				a.doInstrumental = true
				a.source = []model.Track{{ID: "ghost", ManualFlags: state.ManualFlags{Instrumental: true}}}
			},
			run: func(a *autoRun) bool { return a.instrumentalStage() },
		},
	}
	for _, c := range cases {
		j := newJobC("全自动", "auto", "", nil)
		a := newAutoRun(j, AutoRequest{})
		a.cfgSnap = store.ConfigFromObj(store.LoadConfig())
		c.prepare(a)
		j.Status = "running"
		if !j.RequestCancel() {
			t.Fatalf("%s：测试前置取消失败", c.name)
		}
		if c.run(a) {
			t.Fatalf("%s：任务已取消时该阶段不得继续", c.name)
		}
		if j.GetStatus() != "cancelled" {
			t.Fatalf("%s：取消后状态=%q", c.name, j.GetStatus())
		}
	}
}

// 取消时要把已完成的数量带出去，前端不能只看到一个空洞的「已取消」。
func TestAutoRunCancelKeepsCounts(t *testing.T) {
	runBodyEnv(t)
	j := newJobC("全自动", "auto", "", nil)
	a := newAutoRun(j, AutoRequest{})
	a.source = []model.Track{{ID: "a"}, {ID: "b"}}
	a.got, a.fixed, a.tagged, a.saveFailed = 2, 1, 3, 1
	a.cancel()
	if j.GetStatus() != "cancelled" {
		t.Fatalf("取消后状态=%q", j.GetStatus())
	}
	for _, k := range []string{"downloaded", "fixed", "tagged", "save_failed"} {
		if _, ok := j.Summary[k]; !ok {
			t.Fatalf("取消的 summary 缺少 %s：%v", k, j.Summary)
		}
	}
	if got := int(core.NumOr(j.Summary["tracks"], -1)); got != 2 {
		t.Fatalf("取消时也要给出范围内曲目数，实际 %v", j.Summary["tracks"])
	}
	if b, _ := j.Summary["cancelled"].(bool); !b {
		t.Fatalf("summary 要标出 cancelled：%v", j.Summary)
	}
}

// 补歌词队列只收「缺歌词」与「已有歌词但没时间轴」的曲目；
// 逐首执行时还要按当前记录再挡一次纯音乐/人工确认/已有完整时间轴。
func TestAutoRunDownloadCollectAndSkips(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	dir := filepath.Join(root, "专辑")
	noLrcAudio := filepath.Join(dir, "no-lrc.flac")
	instAudio := filepath.Join(dir, "inst.flac")
	lockedAudio := filepath.Join(dir, "locked.flac")
	goodAudio := filepath.Join(dir, "good.flac")
	axisAudio := filepath.Join(dir, "axis.flac")
	for _, p := range []string{noLrcAudio, instAudio, lockedAudio, goodAudio, axisAudio} {
		writeTestFile(t, p, "not-audio")
	}
	lockedLrc := filepath.Join(dir, "locked.lrc")
	writeTestFile(t, lockedLrc, "整首都没有时间轴\n")
	axisLrc := filepath.Join(dir, "axis.lrc")
	writeTestFile(t, axisLrc, "仍然没有时间轴\n")
	goodLrc := filepath.Join(dir, "good.lrc")
	writeTestFile(t, goodLrc, "[00:01.00]第一句\n")
	if err := saveTestTrackObjs([]map[string]any{
		{"id": "nolrc", "name": "no-lrc.flac", "path": noLrcAudio},
		{"id": "inst", "name": "inst.flac", "path": instAudio, "instrumental": true},
		{"id": "locked", "name": "locked.flac", "path": lockedAudio, "lrc_path": lockedLrc, "perfect": true},
		{"id": "good", "name": "good.flac", "path": goodAudio, "lrc_path": goodLrc},
		{"id": "axis", "name": "axis.flac", "path": axisAudio, "lrc_path": axisLrc},
	}, nil); err != nil {
		t.Fatalf("准备曲库失败：%v", err)
	}

	a := newAutoRun(newJobC("全自动", "auto", "", nil), AutoRequest{})
	a.cfgSnap = store.ConfigFromObj(store.LoadConfig())
	a.source = library.Tracks.ListTracks()
	got := a.collectDownloads()
	want := map[string]bool{"nolrc": true, "axis": true}
	if len(got) != len(want) {
		t.Fatalf("补词队列=%v，应只含 %v", got, want)
	}
	for _, id := range got {
		if !want[id] {
			t.Fatalf("补词队列混入了 %s：%v", id, got)
		}
	}

	// 选中范围时队列只保留范围内曲目。
	a.scoped = true
	a.trackIDs = []string{"nolrc"}
	if got := a.collectDownloads(); len(got) != 1 || got[0] != "nolrc" {
		t.Fatalf("范围过滤失效：%v", got)
	}
	a.scoped = false
	a.trackIDs = nil

	// 逐首执行的四条本地早退：曲目不在库里 / 纯音乐 / 人工确认 / 已有完整时间轴。
	b := &lyricBatch{}
	a.downloadOne(0, 4, "不在曲库", b)
	a.downloadOne(1, 4, "inst", b)
	a.downloadOne(2, 4, "locked", b)
	a.downloadOne(3, 4, "good", b)
	if len(b.pending) != 0 || b.got != 0 {
		t.Fatalf("这些曲目都不该进入取词：pending=%v got=%d", b.pending, b.got)
	}
	// 空批次不写库、也不加计数。
	a.flushLyrics(&lyricBatch{})
	if a.got != 0 {
		t.Fatalf("空批次不应累计歌词数：%d", a.got)
	}
	// 有内容时落库并累计。
	a.flushLyrics(&lyricBatch{
		pending: []model.Track{{ID: "nolrc", Name: "no-lrc.flac"}},
		got:     1, axis: 0,
	})
	if trackObjByID("nolrc") == nil || a.got != 1 {
		t.Fatalf("歌词批次应落库并累计：got=%d", a.got)
	}
}

// 自动修复的动作白名单：开关、简繁/中英选项、整理落位护栏都不能被绕过。
func TestAutoRunFixActionAllowed(t *testing.T) {
	rec := model.Track{ID: "x", Path: filepath.Join("vol", "music", "a.flac")}
	a := &autoRun{j: newJobC("全自动", "auto", "", nil), cfgSnap: store.ConfigFromObj(nil)}

	if a.actionAllowed(rec, "rename_audio") {
		t.Fatal("没打开 rename_audio_with_lrc 时不得自动改名")
	}
	renameCfg := store.ConfigFromObj(store.LoadConfig())
	renameCfg.RenameAudioWithLRC = true
	a.cfgSnap = renameCfg
	if !a.actionAllowed(rec, "rename_audio") {
		t.Fatal("打开开关后应允许自动改名")
	}
	a.ownedPaths = map[string]bool{filepath.Clean(rec.Path): true}
	if a.actionAllowed(rec, "rename_audio") {
		t.Fatal("整理落位的文件不得被自动改名")
	}
	a.ownedPaths = nil
	a.ownedErr = errors.New("账本不可用")
	if a.actionAllowed(rec, "rename_audio") {
		t.Fatal("入库账本读不出时不得自动改名")
	}
	a.ownedErr = nil

	if a.actionAllowed(rec, "fix_tags") {
		t.Fatal("没开标签写回时不得自动改标签")
	}
	a.doTagFix = true
	if !a.actionAllowed(rec, "fix_tags") {
		t.Fatal("开标签写回后应允许 fix_tags")
	}

	a.lyricOpt.Zh = "s2t"
	if a.actionAllowed(rec, "to_simplified") || !a.actionAllowed(rec, "to_traditional") {
		t.Fatal("简繁方向必须按用户选项走")
	}
	a.lyricOpt.Zh = "t2s"
	if !a.actionAllowed(rec, "to_simplified") {
		t.Fatal("t2s 时应允许繁体转简体")
	}
	a.lyricOpt.Bi = "std"
	if a.actionAllowed(rec, "merge_bilingual") {
		t.Fatal("中英模式为标准时不应整理双语")
	}
	a.lyricOpt.Bi = "inter"
	if !a.actionAllowed(rec, "merge_bilingual") {
		t.Fatal("开启双语后应允许整理")
	}
	if !a.actionAllowed(rec, "fix_lrc_meta") {
		t.Fatal("其余本地动作默认放行")
	}

	// 动作挑选：下载类、人工确认项、未知动作都不进自动修复。
	rec.Issues = []model.Issue{
		{Fix: "to_simplified"},
		{Fix: "to_simplified"},
		{Fix: "download_lyric"},
		{Fix: "rename_lrc", Extra: map[string]any{"manual": true}},
		{Fix: ""},
	}
	acts := a.autoActs(rec)
	if len(acts) != 1 || acts[0] != "to_simplified" {
		t.Fatalf("自动动作挑选结果=%v", acts)
	}
	if got := a.runActs(&rec, []string{"不存在的动作"}); len(got) != 0 {
		t.Fatalf("未知动作应被忽略：%v", got)
	}
}

// 纯音乐占位：没有路径、或任务运行期间人工取消了纯音乐标记时都不能硬写。
func TestAutoRunInstrumentalPlaceholderGuards(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	clearedPath := filepath.Join(root, "专辑", "cleared.flac")
	writeTestFile(t, clearedPath, "not-audio")
	if err := saveTestTrackObjs([]map[string]any{
		{"id": "nopath", "name": "x.flac", "instrumental": true},
		{"id": "cleared", "name": "cleared.flac", "path": clearedPath, "instrumental": false},
	}, nil); err != nil {
		t.Fatalf("准备曲库失败：%v", err)
	}

	a := newAutoRun(newJobC("全自动", "auto", "", nil), AutoRequest{})
	a.cfgSnap = store.ConfigFromObj(store.LoadConfig())
	a.source = []model.Track{
		{ID: "nopath", ManualFlags: state.ManualFlags{Instrumental: true}},
		{ID: "cleared", ManualFlags: state.ManualFlags{Instrumental: true}},
	}
	if !a.instrumentalStage() {
		t.Fatal("未被取消时该阶段应放行")
	}
	if a.instrumentalDone != 0 {
		t.Fatalf("两首都写不了占位，实际计了 %d 首", a.instrumentalDone)
	}
	if _, err := os.Stat(filepath.Join(root, "专辑", "cleared.lrc")); err == nil {
		t.Fatal("人工取消纯音乐标记后不得写占位歌词")
	}
}

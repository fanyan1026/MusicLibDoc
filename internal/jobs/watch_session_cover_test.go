package jobs

// 实时监控的执行体：增量扫描（watchRun）与订阅会话（watchSession）。
//
// 路径判定与目录归一化已有专门用例（watch_scan_path_test.go、watch_verify_path_test.go），
// 这里补的是「事件进来之后到底扫了什么、删了什么」以及「槽位被占/配置变化/
// watcher 报错时怎么收场」——这几处判错的后果是一次静默漏扫或误删。

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// watchScanReq 启一个增量扫描并等它结束。
func watchScanReq(t *testing.T, dirs []string) *Job {
	t.Helper()
	j := Default.startWatchScan(dirs)
	if j == nil {
		t.Fatal("扫描槽位空闲时应能启动增量扫描")
	}
	waitJobEnd(t, j)
	freeScanSlot(t)
	return j
}

// 增量扫描全生命周期：新增入库 → 保留刮削基线 → 删文件移除记录 → 整根变空时
// 只提示、不把旧记录删光。
func TestWatchScanIncrementalLifecycle(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	a := filepath.Join(root, "专辑", "01.flac")
	writeTestFile(t, a, "not-audio")

	j := watchScanReq(t, []string{root})
	if j.GetStatus() != "done" {
		t.Fatalf("增量扫描应正常结束，实际 %q（summary=%v logs=%v）", j.GetStatus(), j.Summary, j.Logs)
	}
	if b, _ := j.Summary["watch"].(bool); !b {
		t.Fatalf("summary.watch 应标记为增量扫描：%v", j.Summary)
	}
	if got := int(core.NumOr(j.Summary["tracks"], -1)); got != 1 {
		t.Fatalf("应更新 1 首，实际 %v", j.Summary)
	}
	if n := len(library.Tracks.ListTracks()); n != 1 {
		t.Fatalf("新增曲目必须入库，实际 %d 首", n)
	}

	// 自动刮削基线要在后续增量里保留，否则每次监听都会重刮一遍。
	if err := store.UpdateTracksChange(func(tracks map[string]model.Track, ch *store.Change) {
		id := scan.TrackID(a)
		if tr, ok := tracks[id]; ok {
			rec := tr.Obj()
			rec["auto_sig"] = "sig-a"
			ch.SetTrack(id, model.TrackFromObj(rec))
		}
	}); err != nil {
		t.Fatalf("写刮削基线失败：%v", err)
	}

	b := filepath.Join(root, "专辑", "02.flac")
	writeTestFile(t, b, "not-audio")
	j = watchScanReq(t, []string{root})
	if got := int(core.NumOr(j.Summary["tracks"], -1)); got != 2 {
		t.Fatalf("新增文件后应更新 2 首，实际 %v", j.Summary)
	}
	if rec := trackObjByID(scan.TrackID(a)); rec == nil || core.Str(rec["auto_sig"]) != "sig-a" {
		t.Fatalf("增量扫描必须保留自动刮削基线：%v", rec)
	}

	if err := os.Remove(a); err != nil {
		t.Fatal(err)
	}
	j = watchScanReq(t, []string{root})
	if got := int(core.NumOr(j.Summary["removed"], -1)); got != 1 {
		t.Fatalf("删除文件后应移除 1 首，实际 %v", j.Summary)
	}
	if trackObjByID(scan.TrackID(a)) != nil {
		t.Fatal("已删除的文件不能留在曲库（幽灵曲目）")
	}

	if err := os.Remove(b); err != nil {
		t.Fatal(err)
	}
	j = watchScanReq(t, []string{root})
	if core.Str(j.Summary["warning"]) == "" {
		t.Fatalf("整根变空必须给出警告：%v", j.Summary)
	}
	if roots := fmt.Sprint(j.Summary["empty_roots"]); !strings.Contains(roots, root) {
		t.Fatalf("应标记可疑空根：%v", j.Summary)
	}
	if trackObjByID(scan.TrackID(b)) == nil {
		t.Fatal("可疑空根下的旧记录必须保留，不能凭一次空扫就清库")
	}
}

// 变化目录全被过滤掉（都在库外）时直接结束，不能退化成全库扫描。
func TestWatchScanNoChangesRoots(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	j := watchScanReq(t, []string{t.TempDir()})
	if j.GetStatus() != "done" {
		t.Fatalf("没有有效变化目录时应正常结束，实际 %q", j.GetStatus())
	}
	codes := map[string]bool{}
	for _, l := range j.Logs {
		codes[l.LogCode] = true
	}
	if !codes["watch_no_changes"] {
		t.Fatalf("应记录「没有需要扫描的变化目录」：%v", j.Logs)
	}
}

// 取消与坏根：取消不写库；单个坏根只告警，不拦整轮扫描。
func TestWatchRunGuardResult(t *testing.T) {
	runBodyEnv(t)

	cancelled := Default.NewJob("实时监控 · 增量扫描", "watchscan")
	cancelled.Status = "running"
	if !cancelled.RequestCancel() {
		t.Fatal("运行中的任务应可取消")
	}
	cr := &watchRun{j: cancelled}
	cr.res = scan.ScanResult{Tracks: []model.Track{model.TrackFromObj(map[string]any{"id": "a"})}}
	if cr.guardResult() {
		t.Fatal("取消后不得继续写库")
	}
	if cancelled.GetStatus() != "cancelled" {
		t.Fatalf("取消后状态=%q", cancelled.GetStatus())
	}

	bad := Default.NewJob("实时监控 · 增量扫描", "watchscan")
	bad.Status = "running"
	br := &watchRun{j: bad}
	br.res = scan.ScanResult{BadRoots: []string{filepath.Join(t.TempDir(), "掉线目录")}}
	if !br.guardResult() {
		t.Fatal("增量扫描遇到坏根应继续（只跳过该目录），不能整轮放弃")
	}
	codes := map[string]bool{}
	for _, l := range bad.Logs {
		codes[l.LogCode] = true
	}
	if !codes["watch_bad_roots"] {
		t.Fatalf("坏根要留告警日志：%v", bad.Logs)
	}
}

// newWatchSessionForTest 造一个可以直接驱动方法的会话（真实 watcher，仅为
// Add/Remove 可用；事件用 fsnotify.Event 直接喂给 onEvent）。
func newWatchSessionForTest(t *testing.T, root string) *watchSession {
	t.Helper()
	cfg := store.LoadConfig()
	cfg["music_dirs"] = []interface{}{root}
	s := &watchSession{
		cfg: cfg, dirs: []string{root}, debounce: 5 * time.Millisecond,
		watched: map[string]bool{}, excludes: map[string]bool{},
		roots: &watchRootMap{}, pending: map[string]bool{},
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		t.Fatalf("创建 watcher 失败：%v", err)
	}
	s.watcher = w
	t.Cleanup(func() {
		s.stopTimer()
		_ = w.Close()
	})
	return s
}

// 事件路由：纯 Chmod 是噪音，Create/Remove 目录要补订阅并按目录防抖重扫。
func TestWatchSessionEventRouting(t *testing.T) {
	root := t.TempDir()
	// 后续断言订阅键与事件路径：用解析后的真实路径（Windows 上会展开 8.3 短名），
	// 与 fsnotify 实际回报的监听路径一致。
	root = watchRealRoot(root)
	runBodyEnv(t, root)
	s := newWatchSessionForTest(t, root)

	audio := filepath.Join(root, "专辑", "01.flac")
	writeTestFile(t, audio, "x")

	// 纯 Chmod（权限刷新）不触发扫描。
	s.onEvent(fsnotify.Event{Name: audio, Op: fsnotify.Chmod})
	if len(s.pending) != 0 {
		t.Fatalf("纯 Chmod 不应安排重扫：%v", s.pending)
	}

	// 新文件：父目录进入待扫队列并起防抖计时。
	s.onEvent(fsnotify.Event{Name: audio, Op: fsnotify.Create})
	if !s.pending[filepath.Clean(filepath.Dir(audio))] {
		t.Fatalf("新文件应安排重扫其父目录：%v", s.pending)
	}
	if s.timer == nil {
		t.Fatal("安排重扫后必须起防抖计时器")
	}

	// 新目录：补订阅，并把目录本身纳入重扫（事件空窗期由目录枚举兜住）。
	sub := filepath.Join(root, "新专辑")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	s.pending = map[string]bool{}
	s.onEvent(fsnotify.Event{Name: sub, Op: fsnotify.Create})
	if !s.pending[filepath.Clean(sub)] {
		t.Fatalf("新目录必须纳入重扫：%v", s.pending)
	}
	// 订阅键是解析软链后的真实路径（Windows 下还会展开 8.3 短名），
	// 不能拿逻辑路径直接查表：GitHub Windows runner 的临时目录就是短名。
	if !s.watched[watchRealRoot(sub)] {
		t.Fatalf("新目录必须补订阅，否则后续文件事件会丢：%v", s.watched)
	}

	// 已订阅目录被删除：退订并重扫父目录，清掉幽灵曲目。
	s.pending = map[string]bool{}
	s.onEvent(fsnotify.Event{Name: sub, Op: fsnotify.Remove})
	if !s.pending[filepath.Clean(root)] {
		t.Fatalf("目录被删后应重扫父目录：%v", s.pending)
	}

	// 库外路径、临时文件不安排重扫。
	s.pending = map[string]bool{}
	s.onEvent(fsnotify.Event{Name: filepath.Join(t.TempDir(), "x.flac"), Op: fsnotify.Create})
	s.onEvent(fsnotify.Event{Name: filepath.Join(root, "专辑", "x.flac.part"), Op: fsnotify.Create})
	if len(s.pending) != 0 {
		t.Fatalf("库外与临时文件不应触发重扫：%v", s.pending)
	}
}

// flush：槽位被手动/自动任务占着时目录必须放回队列重试，不能静默丢弃。
func TestWatchSessionFlushRetriesWhenBusy(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	s := newWatchSessionForTest(t, root)

	// 没有待扫目录：什么都不做。
	s.flush()
	if len(s.pending) != 0 {
		t.Fatalf("空队列不应产生挂起项：%v", s.pending)
	}

	if _, ok := claimScanSlotForTest("test-holder"); !ok {
		t.Skip("扫描槽位被其它用例占用，跳过槽位忙的重试断言")
	}
	t.Cleanup(resetScanSlotLeaseForTest)

	s.pending[filepath.Clean(root)] = true
	s.flush()
	if !s.pending[filepath.Clean(root)] {
		t.Fatalf("槽位被占时必须把目录放回队列：%v", s.pending)
	}
	if s.timer == nil {
		t.Fatal("重试前必须重新起防抖计时器")
	}
}

// 会话退出时槽位仍被占用：pending 必须交给外层循环带走，不能随会话销毁丢失。
func TestWatchSessionExitCarriesPendingToNextSession(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	s := newWatchSessionForTest(t, root)
	if _, ok := claimScanSlotForTest("test-holder"); !ok {
		t.Skip("扫描槽位被其它用例占用")
	}
	t.Cleanup(resetScanSlotLeaseForTest)
	s.pending[filepath.Clean(root)] = true
	s.flush() // 模拟 runWatchSessionWithManager 退出前的收尾
	carry := s.pendingList()
	if len(carry) != 1 || carry[0] != filepath.Clean(root) {
		t.Fatalf("退出会话必须把未触发目录带出：%v", carry)
	}
}

// 外层循环收到 carry 后，即使监听被关闭或槽位仍被占用，也要保留并在下一轮重试。
func TestWatchSessionOnceCarriesPendingWhenSlotBusy(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	cfg := store.LoadConfig()
	cfg["watch"] = map[string]any{"enabled": false}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if _, ok := claimScanSlotForTest("test-holder"); !ok {
		t.Skip("扫描槽位被其它用例占用")
	}
	t.Cleanup(resetScanSlotLeaseForTest)
	oldIdle := watchLoopIdle
	watchLoopIdle = time.Millisecond
	t.Cleanup(func() { watchLoopIdle = oldIdle })

	carry := watchSessionOnce(Default, []string{root})
	if len(carry) != 1 || carry[0] != filepath.Clean(root) {
		t.Fatalf("槽位忙时应继续保留 carry 等待重试：%v", carry)
	}
}

// watcher 报错：所有配置目录都安排一次兜底重扫（错误极少，不会变成周期全扫）。
func TestWatchSessionRetryAndRequeue(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	s := newWatchSessionForTest(t, root)
	s.retryAndRequeue()
	if !s.pending[filepath.Clean(root)] {
		t.Fatalf("watcher 报错后应兜底重扫全部配置目录：%v", s.pending)
	}
	if s.timer == nil {
		t.Fatal("兜底重扫同样要走防抖")
	}
}

// 配置兜底 tick：音乐根当时没订阅上要补订阅；关闭监听/目录变化要让会话退出。
func TestWatchSessionConfigTick(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	cfg := store.LoadConfig()
	cfg["watch"] = map[string]any{"enabled": true, "debounce_seconds": 1}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("保存配置失败：%v", err)
	}
	cfg = store.LoadConfig()
	w, _ := cfg["watch"].(map[string]any)

	s := newWatchSessionForTest(t, root)
	s.cfg = cfg
	sig := watchSig{
		dirs:     strings.Join(store.MusicDirs(cfg), "\x00"),
		debounce: watchDebounceOf(w),
		excludes: excludeSig(cfg),
	}
	if s.onConfigTick(&sig) {
		t.Fatal("配置没变化时会话应继续")
	}
	// 订阅键是 roots.add 归一出来的真实路径（EvalSymlinks 会改大小写/软链）。
	// 直接用 filepath.Clean(root) 比会在 GitHub 的 Windows runner 上假失败：
	// 那里 Temp 的实际大小写与配置里写的不一致，键对不上但订阅其实是成功的。
	if !s.watched[s.roots.add(root)] {
		t.Fatalf("兜底 tick 必须补订阅未订阅的音乐根：%v", s.watched)
	}
	if !s.pending[filepath.Clean(root)] {
		t.Fatalf("补订阅后要安排一次重扫补齐空窗期：%v", s.pending)
	}

	// 用户关掉实时监控：会话应结束，交给上层重建。
	cfg["watch"] = map[string]any{"enabled": false}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("保存配置失败：%v", err)
	}
	if !s.onConfigTick(&sig) {
		t.Fatal("关闭实时监控后会话必须退出")
	}
}

// 配置兜底 tick：新增音乐根应在当前会话增量订阅并补扫，删除根只摘掉自己的
// 订阅，不再整会话重建；嵌套根的重叠变化仍回退重建。
func TestWatchSessionIncrementalMusicDirs(t *testing.T) {
	r1 := watchRealRoot(t.TempDir())
	r2 := watchRealRoot(t.TempDir())
	runBodyEnv(t, r1)
	cfg := store.LoadConfig()
	cfg["music_dirs"] = []interface{}{r1}
	cfg["watch"] = map[string]any{"enabled": true, "debounce_seconds": 1}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	cfg = store.LoadConfig()
	w, _ := cfg["watch"].(map[string]any)
	s := newWatchSessionForTest(t, r1)
	if !s.subscribe() {
		t.Fatal("初始订阅失败")
	}
	sig := watchSig{
		dirs:     strings.Join(store.MusicDirs(cfg), "\x00"),
		debounce: watchDebounceOf(w),
		excludes: excludeSig(cfg),
		symlinks: allowedSymlinkSig(cfg),
	}
	r1Real := s.roots.add(r1)
	if !s.watched[r1Real] {
		t.Fatalf("初始根未订阅：%v", s.watched)
	}
	// 新增第二个根：会话继续，新根被订阅并安排一次防抖扫描。
	cfg["music_dirs"] = []interface{}{r1, r2}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if s.onConfigTick(&sig) {
		t.Fatal("仅新增音乐根不应重建会话")
	}
	r2Real := s.roots.add(r2)
	if !s.watched[r2Real] || len(s.dirs) != 2 {
		t.Fatalf("新增根未增量订阅：watched=%v dirs=%v", s.watched, s.dirs)
	}
	if !s.pending[filepath.Clean(r2)] {
		t.Fatalf("新增根应安排一次扫描：%v", s.pending)
	}
	// 删除第一个根：只摘掉 r1 的订阅，r2 保持订阅且会话继续。
	cfg["music_dirs"] = []interface{}{r2}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if s.onConfigTick(&sig) {
		t.Fatal("仅删除音乐根不应重建会话")
	}
	if s.watched[r1Real] {
		t.Fatalf("删除的根仍被订阅：%v", s.watched)
	}
	if !s.watched[r2Real] || len(s.dirs) != 1 {
		t.Fatalf("保留根丢失订阅：watched=%v dirs=%v", s.watched, s.dirs)
	}
	// 删除父根但保留子根：涉及子树重叠，明确返回重建会话。
	parent := watchRealRoot(t.TempDir())
	child := filepath.Join(parent, "child")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg["music_dirs"] = []interface{}{parent, child}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if s.onConfigTick(&sig) {
		t.Fatal("增加父根+子根不应重建会话")
	}
	cfg["music_dirs"] = []interface{}{child}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if !s.onConfigTick(&sig) {
		t.Fatal("删除包含保留子根的父根时应回退重建会话")
	}
}

func TestWatchSubscribeErrHintsInotifyLimit(t *testing.T) {
	wrapped := fmt.Errorf("add watch: %w", syscall.ENOSPC)
	got := watchSubscribeErr(wrapped)
	if !strings.Contains(got.Error(), "inotify") || !errors.Is(got, syscall.ENOSPC) {
		t.Fatalf("ENOSPC 应保留错误链并附带 inotify 提示：%v", got)
	}
	plain := errors.New("permission denied")
	if got := watchSubscribeErr(plain); got != plain {
		t.Fatalf("普通错误不应被改写：%v", got)
	}
}

// step 的三条退出/触发路径：watcher 关闭、配置 tick 要求退出、防抖到点 flush。
func TestWatchSessionStepBranches(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	cfg := store.LoadConfig()
	cfg["watch"] = map[string]any{"enabled": false}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("保存配置失败：%v", err)
	}

	// watcher 事件通道关闭：先让上层处理已聚合的变化，再结束会话。
	events := make(chan fsnotify.Event)
	closed := &watchSession{cfg: cfg, watched: map[string]bool{}, pending: map[string]bool{},
		roots: &watchRootMap{}, watcher: &fsnotify.Watcher{Events: events},
		tick: time.NewTicker(time.Hour)}
	defer closed.tick.Stop()
	close(events)
	if !closed.step(&watchSig{}) {
		t.Fatal("事件通道关闭时应结束会话")
	}

	// 配置 tick：实时监控已关闭 → 结束。watched 先标记已订阅，避免真的去
	// 重建订阅（这一步在 TestWatchSessionConfigTick 里单独验证）。
	ticked := newWatchSessionForTest(t, root)
	ticked.cfg = cfg
	ticked.watched[ticked.roots.add(root)] = true
	ticked.tick = time.NewTicker(time.Millisecond)
	defer ticked.tick.Stop()
	deadline := time.Now().Add(2 * time.Second)
	for !ticked.step(&watchSig{}) {
		if time.Now().After(deadline) {
			t.Fatal("配置 tick 未按预期结束会话")
		}
	}

	// 防抖到点：flush 后会话继续（不返回 true）。
	timed := newWatchSessionForTest(t, root)
	timed.cfg = cfg
	timed.tick = time.NewTicker(time.Hour)
	defer timed.tick.Stop()
	timed.timer = time.NewTimer(time.Millisecond)
	timed.timerC = timed.timer.C
	if timed.step(&watchSig{}) {
		t.Fatal("防抖到点只应 flush，不应结束会话")
	}
}

// 补扫队列：接口登记 → 常驻循环取走；槽位被占时 requeue 放回，下一轮还能取到。
func TestRequeueRescanKeepsDirs(t *testing.T) {
	// 先清空可能残留的登记项，避免和其它用例互相影响。
	takeRescanDirs()

	dir := filepath.Join("vol", "lib", "新专辑")
	RequestRescan("  "+dir+"  ", "")
	take := takeRescanDirs()
	if len(take) != 1 || take[0] != filepath.Clean(dir) {
		t.Fatalf("登记时应去掉空白并跳过空项，实际 %v", take)
	}
	requeueRescan(take)
	again := takeRescanDirs()
	if len(again) != 1 || again[0] != filepath.Clean(dir) {
		t.Fatalf("放回的目录下一轮必须还能取到，实际 %v", again)
	}
	if got := takeRescanDirs(); len(got) != 0 {
		t.Fatalf("取空后队列应为空，实际 %v", got)
	}
}

// open/subscribe：建 watcher；一个目录都没有时不空转，直接返回让上层重试。
func TestWatchSessionOpenAndSubscribe(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)

	empty := &watchSession{cfg: map[string]any{}, watched: map[string]bool{},
		excludes: map[string]bool{}, roots: &watchRootMap{}, pending: map[string]bool{}}
	if !empty.open() {
		t.Fatal("watcher 创建失败时不应返回可用会话")
	}
	defer empty.watcher.Close()

	oldIdle := watchLoopIdle
	watchLoopIdle = time.Millisecond
	t.Cleanup(func() { watchLoopIdle = oldIdle })
	if empty.subscribe() {
		t.Fatal("没有音乐目录时应返回 false，让上层稍后重试")
	}

	s := newWatchSessionForTest(t, root)
	if !s.subscribe() {
		t.Fatal("有音乐目录时应订阅成功")
	}
	// 同 ConfigTick：订阅键是 roots.add 归一的真实路径，别拿配置里的写法直接比。
	if !s.watched[s.roots.add(root)] {
		t.Fatalf("应订阅音乐根：%v", s.watched)
	}
}

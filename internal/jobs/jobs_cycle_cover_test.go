package jobs

// 「扫描 → 自动刮削」这条链上还有几个入口长期是 0%：StartScan、RunAutoScrapeCycle、
// startWatchScan、triggerWatchAutoScrape、autoIngestReverted。它们的成功路径要联网、
// 要平台 API，但**空输入/被占用/开关关闭**这些「不该跑就别跑」的判定全在本进程内
// 完成，而且恰恰是最容易写错的：槽位没释放会让扫描永远起不来，状态没落盘会让
// 用户点了按钮看不到任何反馈。这里把这些判定逐个钉住。

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// clearMusicDirs 让配置里没有音乐目录：扫描走「未配置音乐目录」的快速收尾分支。
func clearMusicDirs(t *testing.T) {
	t.Helper()
	if err := store.UpdateConfig(func(cfg map[string]any) error {
		cfg["music_dirs"] = []string{}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// resetAutoStateThrottle 清掉自动刮削状态的节流缓存：同一 status+summary 在 30 秒
// 窗口内只落盘一次，跨用例复用同一个进程时会把断言看到的旧值留下。
func resetAutoStateThrottle() {
	autoStateThrottle.mu.Lock()
	autoStateThrottle.status = ""
	autoStateThrottle.summary = ""
	autoStateThrottle.at = time.Time{}
	autoStateThrottle.mu.Unlock()
}

func TestStartScanWithoutMusicDirs(t *testing.T) {
	newTestManager(t)
	tempLibrary(t)
	wireAlbumMeta(t)
	clearMusicDirs(t)

	j := Default.StartScan(false, "扫描曲库", "std")
	if j == nil {
		t.Fatal("空槽位时应当启动扫描")
	}
	if status := waitJobEnd(t, j); status != "done" {
		t.Fatalf("没有音乐目录应正常收尾，实际 %q", status)
	}
	if core.Str(j.Summary["warning"]) == "" {
		t.Fatalf("应回传「尚未配置音乐目录」的提示：%v", j.Summary)
	}
	if ScanSlotHeld() {
		t.Fatal("扫描结束后必须释放槽位，否则后续扫描/自动刮削永远起不来")
	}
}

func TestStartScanRefusesBusySlot(t *testing.T) {
	newTestManager(t)
	tempLibrary(t)
	wireAlbumMeta(t)
	clearMusicDirs(t)

	occupyScanSlotForTest(t, "other")
	if j := Default.StartScan(false, "扫描曲库", "std"); j != nil {
		t.Fatalf("槽位被占时不应起任务：%v", j.ID)
	}
	if !ScanSlotHeld() {
		t.Fatal("抢不到槽位时不能把别人的标记清掉")
	}
	resetScanSlotLeaseForTest()
}

func TestRunAutoScrapeCycleEmptyLibrary(t *testing.T) {
	newTestManager(t)
	tempLibrary(t)
	wireAlbumMeta(t)
	clearMusicDirs(t)
	resetAutoStateThrottle()
	t.Cleanup(resetAutoStateThrottle)

	// 增量扫描会先跑完（没有目录时立即收尾），随后按空曲库挑候选：一首都没有，
	// 应当把「没有新增、变更或待处理曲目」落盘成 none，而不是静默返回。
	Default.RunAutoScrapeCycle()

	a, _ := store.LoadConfig()["auto_scrape"].(map[string]any)
	if a == nil {
		t.Fatal("自动刮削状态没有落盘")
	}
	if st := core.Str(a["last_status"]); st != "none" {
		t.Fatalf("空曲库应记 none，实际 %q（%v）", st, a["last_summary"])
	}
	if core.Str(a["last_summary"]) == "" {
		t.Fatal("状态摘要不能为空，否则前端没有任何反馈")
	}
	if ScanSlotHeld() {
		t.Fatal("整轮结束后扫描槽位必须已释放")
	}

	// 扫描槽位被占（例如别的代码路径刚抢到）：本轮不能硬等，直接把「本轮跳过」记成
	// scan_busy——这条分支决定用户点按钮后能不能看到一句明确解释。
	occupyScanSlotForTest(t, "other")
	Default.RunAutoScrapeCycle()
	if a2, _ := store.LoadConfig()["auto_scrape"].(map[string]any); core.Str(a2["last_status"]) != "scan_busy" {
		t.Fatalf("扫描槽位被占时应记 scan_busy，实际 %q", core.Str(a2["last_status"]))
	}
	resetScanSlotLeaseForTest()
}

func TestStartWatchScanWithoutConfiguredRoots(t *testing.T) {
	newTestManager(t)
	tempLibrary(t)
	wireAlbumMeta(t)

	dir := t.TempDir()
	if err := store.UpdateConfig(func(cfg map[string]any) error {
		cfg["music_dirs"] = []string{dir}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// 事件来自已从配置里移除的目录（改配置后 inotify 还在上报）：过滤后没有
	// 可扫的根，任务要立刻收尾并释放槽位，不能拿空根去跑一遍全库。
	j := Default.startWatchScan([]string{filepath.Join(t.TempDir(), "已移出配置")})
	if j == nil {
		t.Fatal("空槽位时应当启动增量扫描")
	}
	if status := waitJobEnd(t, j); status != "done" {
		t.Fatalf("没有可扫目录应正常收尾，实际 %q", status)
	}
	if ScanSlotHeld() {
		t.Fatal("增量扫描结束后必须释放槽位")
	}
}

func TestTriggerWatchAutoScrapeGuards(t *testing.T) {
	newTestManager(t)
	tempLibrary(t)
	wireAlbumMeta(t)
	resetAutoStateThrottle()
	t.Cleanup(resetAutoStateThrottle)

	// 1) 开关关着：连锁都不该抢
	if err := store.UpdateConfig(func(cfg map[string]any) error {
		cfg["auto_scrape"] = map[string]any{"enabled": false}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	AutoScrapeBusy.Store(false)
	triggerWatchAutoScrape(Default, tracksFromObjIndex(map[string]any{"t1": map[string]any{"id": "t1", "sig": "s1", "auto_sig": "s0", "title": "x"}}))
	if AutoScrapeBusy.Load() {
		t.Fatal("开关关闭时不该抢自动刮削锁")
	}

	// 2) 锁已被占用：同一时刻只允许一个自动刮削
	if err := store.UpdateConfig(func(cfg map[string]any) error {
		cfg["auto_scrape"] = map[string]any{"enabled": true, "max_batch": 10}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	AutoScrapeBusy.Store(true)
	triggerWatchAutoScrape(Default, tracksFromObjIndex(map[string]any{"t1": map[string]any{"id": "t1", "sig": "s1", "auto_sig": "s0", "title": "x"}}))
	if !AutoScrapeBusy.Load() {
		t.Fatal("锁被占用时不能把别人的标记清掉")
	}
	AutoScrapeBusy.Store(false)
	t.Cleanup(func() { AutoScrapeBusy.Store(false) })

	// 3) 抢到锁但没有任何候选（sig 已被记成 auto_sig）：协程跑完必须把锁还回来，
	//    否则之后所有实时监控触发的刮削都会被静默跳过。
	AutoScrapeBusy.Store(false)
	triggerWatchAutoScrape(Default, tracksFromObjIndex(map[string]any{"t1": map[string]any{"id": "t1", "sig": "s1", "auto_sig": "s1", "title": "x"}}))
	deadline := time.Now().Add(3 * time.Second)
	for AutoScrapeBusy.Load() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if AutoScrapeBusy.Load() {
		t.Fatal("没有候选时协程也必须释放自动刮削锁")
	}
}

func TestAutoIngestRevertedCollectsLatestPerSource(t *testing.T) {
	dir := t.TempDir()
	led, err := intake.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	// 同一个源路径撤销两次：只保留较晚的那次，否则新放回来的文件会被旧时间挡住。
	if _, err := led.Add(intake.Entry{Src: `C:\inbox\a.mp3`, Status: intake.StatusReverted, At: 100}); err != nil {
		t.Fatal(err)
	}
	if _, err := led.Add(intake.Entry{Src: `C:\inbox\a.mp3`, Status: intake.StatusReverted, At: 200}); err != nil {
		t.Fatal(err)
	}
	// 非撤销状态、以及源路径为空（旧账本没记 src）都不能进撤销集合。
	if _, err := led.Add(intake.Entry{Src: `C:\inbox\b.mp3`, Status: intake.StatusPlaced, At: 300}); err != nil {
		t.Fatal(err)
	}
	if _, err := led.Add(intake.Entry{Src: "   ", Status: intake.StatusReverted, At: 400}); err != nil {
		t.Fatal(err)
	}

	got := autoIngestReverted(led)
	if len(got) != 1 {
		t.Fatalf("撤销集合应只含 a.mp3，实际 %v", got)
	}
	// 同一份记录在 Windows 上大小写写法不同也必须命中同一个键；Linux 大小写敏感，
	// 按不同源路径各保留一条（SourceKey 只在 Windows 做小写折叠）。
	if _, err := led.Add(intake.Entry{Src: `c:\INBOX\A.MP3`, Status: intake.StatusReverted, At: 250}); err != nil {
		t.Fatal(err)
	}
	got = autoIngestReverted(led)
	if runtime.GOOS == "windows" {
		if len(got) != 1 {
			t.Fatalf("大小写不同仍是同一源，撤销集合应只含一条，实际 %v", got)
		}
		if at := got[intake.SourceKey(`C:\inbox\a.mp3`)]; at.At != 250 {
			t.Fatalf("同一源路径应取较晚的撤销时间，实际 %+v", at)
		}
	} else if len(got) != 2 || got[intake.SourceKey(`c:\INBOX\A.MP3`)].At != 250 {
		t.Fatalf("Linux 上大小写不同应作为两条独立源路径保留，实际 %v", got)
	}

	// 文件还在且不比撤销时间新 → 视为「用户明确撤销过」，不再自动入库。
	src := filepath.Join(dir, "a.mp3")
	if err := os.WriteFile(src, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(src, time.Unix(150, 0), time.Unix(150, 0)); err != nil {
		t.Fatal(err)
		return
	}
	if !autoIngestWasReverted(src, map[string]intake.SourceStamp{intake.SourceKey(src): {At: 200}}) {
		t.Fatal("修改时间早于撤销时间时应判为已撤销")
	}
	if err := os.Chtimes(src, time.Unix(250, 0), time.Unix(250, 0)); err != nil {
		return
	}
	if autoIngestWasReverted(src, map[string]intake.SourceStamp{intake.SourceKey(src): {At: 200}}) {
		t.Fatal("撤销之后又变了的新文件应当允许自动入库")
	}
}

func TestStartAutoSlotGuards(t *testing.T) {
	newTestManager(t)
	tempLibrary(t)
	wireAlbumMeta(t)
	clearMusicDirs(t)

	// 全自动自身互斥：已有一个在跑，直接返回 nil。
	busyLease, ok := AutoJobBusy.TryAcquire("busy-test")
	if !ok {
		t.Fatal("测试准备：auto 槽位应空闲")
	}
	if j := Default.StartAuto(AutoRequest{IDs: []string{"x"}}, "全自动"); j != nil {
		t.Fatalf("自动任务已占用时不应再起：%v", j.ID)
	}
	if !AutoJobBusy.Held() {
		t.Fatal("被占用时失败不得释放别人持有的 auto 槽位")
	}
	busyLease.Release()

	// 扫描槽被占：必须把自己刚抢到的 AutoJobBusy 还回去，否则之后再也起不来。
	occupyScanSlotForTest(t, "other")
	if j := Default.StartAuto(AutoRequest{IDs: []string{"x"}}, "全自动"); j != nil {
		t.Fatalf("扫描槽被占时不应起全自动：%v", j.ID)
	}
	if AutoJobBusy.Held() {
		t.Fatal("抢不到扫描槽时必须回滚 AutoJobBusy，否则全自动永久卡死")
	}
	resetScanSlotLeaseForTest()

	// 选中范围在空曲库里对不上：报 auto_selection_missing 并释放两个槽位，
	// 绝不能「回退全库」把整库跑一遍。
	j := Default.StartAuto(AutoRequest{IDs: []string{"不在曲库"}, DryRun: true}, "全自动")
	if j == nil {
		t.Fatal("空槽位时应当启动全自动")
	}
	if status := waitJobEnd(t, j); status != "error" {
		t.Fatalf("选中曲目不存在应报错，实际 %q", status)
	}
	if core.Str(j.Summary["error"]) == "" {
		t.Fatalf("summary 应带原因：%v", j.Summary)
	}
	if ScanSlotHeld() || AutoJobBusy.Held() {
		t.Fatalf("失败退出也必须释放两个槽位：scan=%v auto=%v", ScanSlotHeld(), AutoJobBusy.Held())
	}
}

// shrinkWatchRhythm 把实时监控的节奏调成毫秒级，用例结束后恢复生产值。
func shrinkWatchRhythm(t *testing.T) {
	t.Helper()
	oldIdle, oldTick, oldMin, oldDef := watchLoopIdle, watchConfigTick, watchDebounceMin, watchDebounceDefault
	watchLoopIdle = 5 * time.Millisecond
	watchConfigTick = 20 * time.Millisecond
	watchDebounceMin = 50 * time.Millisecond
	watchDebounceDefault = 50 * time.Millisecond
	t.Cleanup(func() {
		watchLoopIdle, watchConfigTick, watchDebounceMin, watchDebounceDefault = oldIdle, oldTick, oldMin, oldDef
	})
}

func TestRunWatchSessionWithoutDirs(t *testing.T) {
	newTestManager(t)
	tempLibrary(t)
	wireAlbumMeta(t)
	shrinkWatchRhythm(t)

	done := make(chan struct{})
	go func() {
		defer close(done)
		// 没有音乐目录：只记一条告警、空转一轮就返回，不能起 watcher 空跑。
		runWatchSession(store.LoadConfigSnapshot(), nil, watchDebounceMin)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("无目录时 runWatchSession 应立即收尾")
	}
}

func TestRunWatchSessionExitsWhenWatchDisabled(t *testing.T) {
	newTestManager(t)
	tempLibrary(t)
	wireAlbumMeta(t)
	shrinkWatchRhythm(t)

	dir := t.TempDir()
	if err := store.UpdateConfig(func(cfg map[string]any) error {
		cfg["music_dirs"] = []string{dir}
		cfg["watch"] = map[string]any{"enabled": false}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		// 会话已经订阅了目录，但配置里 watch 在这期间被关掉：configTick 必须
		// flush 后返回，让上层 StartMusicWatcher 的循环重新评估。
		runWatchSession(store.LoadConfigSnapshot(), []string{dir}, watchDebounceMin)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("watch 关闭后会话应在一次 configTick 内退出")
	}
}

func TestStartMusicWatcherIdempotent(t *testing.T) {
	// 只验证重复调用不会起第二个常驻协程：靠 Manager 自己的互斥标记。
	m := NewManager()
	m.watchRunning = true // 假装已有一个在跑，StartMusicWatcher 应立即返回

	done := make(chan struct{})
	go func() {
		m.StartMusicWatcher()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("已有监听协程时 StartMusicWatcher 应立即返回")
	}
}

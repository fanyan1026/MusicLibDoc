package jobs

// 任务队列 / 槽位 / 取消 / 收尾的路径测试。
//
// 这些分支决定「同一个扫描/自动任务会不会并发跑」「取消后槽位会不会漏放」，
// 一旦出错表现为用户点按钮永远 409 或两个任务同时改同一批文件。测试用
// 同步 Exec 驱动，不依赖 goroutine 时序。

import (
	"fmt"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// newTestManager 用干净的 Manager 替换全局 Default，测试结束后还原槽位。
func newTestManager(t *testing.T) {
	t.Helper()
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	old := Default
	Default = &Manager{Jobs: map[string]*Job{}, Running: map[string]*Job{}, MaxPar: 3}
	t.Cleanup(func() {
		Default = old
		ScanJobBusy.Store(false)
		AutoJobBusy.Store(false)
		DownloadJobBusy.Store(false)
		FixJobBusy.Store(false)
		regionSlot.Revoke()
		cueSlot.Revoke()
	})
}

// submitQueued 先占满并发槽，让 Submit 只入队；再由测试同步 Exec，
// 这样排队/认领/收尾全部在测试 goroutine 里按确定顺序发生。
func submitQueued(t *testing.T, j *Job, fn func(*Job)) *Job {
	t.Helper()
	blockers := []string{"b1", "b2", "b3"}
	for _, id := range blockers {
		Default.Running[id] = &Job{ID: id, Status: "running", Logs: []model.JobLog{}, Summary: map[string]any{}}
	}
	Default.Submit(j, fn)
	for _, id := range blockers {
		delete(Default.Running, id)
	}
	queued := false
	for _, q := range Default.Queue {
		if q.ID == j.ID {
			queued = true
		}
	}
	if !queued {
		t.Fatalf("并发槽占满时任务应进入队列，当前队列 %#v", Default.Queue)
	}
	// 从队列摘掉再同步跑：否则 finish 会把它当成「下一个任务」再启动一次。
	Default.DropQueued(j.ID)
	if !j.claimRunning() {
		t.Fatalf("排队任务应能认领为 running，状态 %q", j.GetStatus())
	}
	Default.Running[j.ID] = j
	Default.Exec(j)
	return j
}

// 正常收尾：状态、结束时间、最近完成任务快照都要落好，槽位要释放。
func TestManagerFinishReleasesSlotAndRecordsLastDone(t *testing.T) {
	newTestManager(t)
	ScanJobBusy.Store(true)
	j := Default.NewJob("扫描", "scan")
	if !j.HoldsScanSlot.Load() {
		t.Fatal("扫描任务创建时就应占住扫描槽位")
	}
	submitQueued(t, j, func(j *Job) {
		j.SetStage("扫描", "扫描中")
		j.SetStatus("done")
	})
	if j.GetStatus() != "done" {
		t.Fatalf("称职的任务跑完应保持 done，实际 %q", j.GetStatus())
	}
	if j.Ended.IsZero() {
		t.Fatal("收尾时应写 Ended，前端用它算耗时")
	}
	if ScanJobBusy.Load() {
		t.Fatal("收尾必须释放扫描槽位，否则后续扫描永远 409")
	}
	snap := Default.LastDoneSnapshot()
	if snap == nil || snap.ID != j.ID {
		t.Fatalf("LastDoneSnapshot=%#v", snap)
	}
	if Default.Get(j.ID) == nil {
		t.Fatal("任务记录应留在任务表里供前端查询")
	}
}

// 任务闭包必须在收尾时摘掉：扫描 / 全自动的闭包捕获了启动快照与整份新曲库，
// 留在历史任务上等于每扫一次就往常驻内存里留一份曲库，多次全量扫描后内存一路走高。
func TestManagerFinishDropsJobClosure(t *testing.T) {
	newTestManager(t)
	ScanJobBusy.Store(true)
	j := Default.NewJob("扫描", "scan")
	kept := 0
	submitQueued(t, j, func(j *Job) {
		kept++
		j.SetStatus("done")
	})
	if kept != 1 {
		t.Fatalf("任务闭包应执行一次，实际 %d", kept)
	}
	if j.getRun() != nil {
		t.Fatal("收尾必须摘掉任务闭包，否则历史任务会一直持有整库快照")
	}
}

// 收尾只能执行一次：看门狗与正常结束竞争时，不能让第二个完成者释放
// 下一个任务刚抢到的槽位。
func TestManagerFinishIsIdempotent(t *testing.T) {
	newTestManager(t)
	j := Default.NewJob("扫描", "scan")
	if !j.claimRunning() {
		t.Fatal("测试前置：应能认领")
	}
	Default.Running[j.ID] = j
	Default.finish(j)
	if ScanJobBusy.Load() {
		t.Fatal("首次收尾应释放槽位")
	}
	// 模拟「下一个任务刚抢到槽位」，第二次收尾不能再放。
	ScanJobBusy.Store(true)
	Default.finish(j)
	if !ScanJobBusy.Load() {
		t.Fatal("重复收尾不能释放别的任务持有的槽位")
	}
}

// 队列里已取消的任务不被复活：收尾挑下一个任务时必须先 claimRunning，
// 认领失败（已取消/已收尾）的一律跳过，不能顺手把它改成 running。
func TestManagerFinishDoesNotResurrectCancelledQueuedJob(t *testing.T) {
	newTestManager(t)
	// 队列里只有已取消的项：finish 认领失败后不能把它复活，
	// 也不能派生异步 Exec（否则 goroutine 会在测试结束后读全局 Default）。
	cancelled := Default.NewJob("已取消", "scan")
	cancelled.Status = "cancelled"
	stale := Default.NewJob("已收尾", "scan")
	stale.Status = "done"
	Default.Queue = []*Job{cancelled, stale}

	head := Default.NewJob("前一个", "scan")
	head.Status = "running"
	Default.Running[head.ID] = head
	Default.finish(head)

	if cancelled.GetStatus() != "cancelled" || stale.GetStatus() != "done" {
		t.Fatalf("已结束的任务不能被复活：%q %q", cancelled.GetStatus(), stale.GetStatus())
	}
	if Default.Running[cancelled.ID] != nil || Default.Running[stale.ID] != nil {
		t.Fatal("已结束的排队项不能被放进运行表")
	}
	if len(Default.Running) != 0 {
		t.Fatalf("收尾后运行表应为空（不能派生未结束的任务）：%#v", Default.Running)
	}
	// List 里已取消/已完成的项都不该出现在排队列表，queue_pos 不会被它们顶高。
	if _, queued := Default.List(); len(queued) != 0 {
		t.Fatalf("已结束任务不应出现在排队列表：%#v", queued)
	}
}

// 运行中的任务被取消：立刻进入 cancelling 并中断它的 ctx，最终结果等 worker 收尾。
func TestRequestCancelRunningJob(t *testing.T) {
	newTestManager(t)
	// 用 scan 类型：download/auto 收尾会派生通知 goroutine，会读到别的用例改写的全局配置。
	j := Default.NewJob("扫描", "scan")
	if !j.claimRunning() {
		t.Fatal("测试前置：应能认领")
	}
	Default.Running[j.ID] = j
	ctx := j.Context()
	if !j.RequestCancel() {
		t.Fatal("运行中的任务应可取消")
	}
	if j.GetStatus() != "cancelling" {
		t.Fatalf("运行中取消应立即进入 cancelling，实际 %q", j.GetStatus())
	}
	select {
	case <-ctx.Done():
	default:
		t.Fatal("取消应立即中断任务的 ctx，避免在途请求干等")
	}
	if !j.Cancelled() {
		t.Fatal("取消标记应生效")
	}
	Default.finish(j)
	if j.GetStatus() != "cancelled" {
		t.Fatalf("取消的任务收尾后状态应为 cancelled，实际 %q", j.GetStatus())
	}
	if _, ok := Default.Running[j.ID]; ok {
		t.Fatal("收尾后应从运行表移除")
	}
	if j.RequestCancel() {
		t.Fatal("已取消任务不应再次取消")
	}
}

// 排队任务被取消：出队 + 释放槽位，否则扫描槽位会一直被占着。
func TestRequestCancelQueuedJobDropsAndReleases(t *testing.T) {
	newTestManager(t)
	ScanJobBusy.Store(true)
	autoLease, ok := AutoJobBusy.TryAcquire("auto")
	if !ok {
		t.Fatal("测试准备：auto 槽位应空闲")
	}
	j := Default.NewJob("全自动", "auto")
	j.addSlotLease(autoLease)
	j.Status = "queued"
	Default.Queue = []*Job{j}

	if !j.RequestCancel() {
		t.Fatal("排队任务应可取消")
	}
	if len(Default.Queue) != 0 {
		t.Fatalf("取消后必须从队列移除，队列 %#v", Default.Queue)
	}
	if ScanJobBusy.Load() || AutoJobBusy.Load() {
		t.Fatal("取消排队任务必须释放它持有的扫描/自动槽位")
	}
	if j.GetStatus() != "cancelled" {
		t.Fatalf("排队任务取消后状态=%q", j.GetStatus())
	}
}

// 看门狗只标记僵尸、不抢着收尾：原 goroutine 可能还阻塞在 NAS IO 里，
// 提前释放槽位会让新任务和它同时写同一批文件。
func TestMarkZombieRunningKeepsSlot(t *testing.T) {
	newTestManager(t)
	ScanJobBusy.Store(true)
	j := Default.NewJob("扫描", "scan")
	j.Status = "running"
	Default.Running[j.ID] = j

	Default.markZombie(j, "卡住了")
	if j.GetStatus() != "cancelling" {
		t.Fatalf("运行中的僵尸任务应标成 cancelling，实际 %q", j.GetStatus())
	}
	if !j.Cancelled() {
		t.Fatal("僵尸任务应置取消标记")
	}
	if !ScanJobBusy.Load() {
		t.Fatal("标记阶段不能释放槽位")
	}
	last := j.Logs[len(j.Logs)-1]
	if last.LogCode != "job_stalled" {
		t.Fatalf("应记 job_stalled 日志，实际 %#v", last)
	}
}

// 排队任务从没被 Exec 过，看门狗必须按「取消排队任务」处理，
// 否则 finish 永远不会执行，槽位永久占用。
func TestMarkZombieQueuedCancelsAndReleases(t *testing.T) {
	newTestManager(t)
	ScanJobBusy.Store(true)
	j := Default.NewJob("扫描", "scan")
	Default.Queue = []*Job{j}

	Default.markZombie(j, "排队太久")
	if j.GetStatus() != "cancelled" {
		t.Fatalf("排队僵尸应直接 cancelled，实际 %q", j.GetStatus())
	}
	if len(Default.Queue) != 0 {
		t.Fatalf("应把排队僵尸摘出队列：%#v", Default.Queue)
	}
	if ScanJobBusy.Load() {
		t.Fatal("排队僵尸必须释放槽位")
	}
}

// 已结束的任务不再被标记，避免把 done/error 覆盖成 cancelling。
func TestMarkZombieIgnoresFinishedJob(t *testing.T) {
	newTestManager(t)
	for _, st := range []string{"done", "error", "cancelled"} {
		j := &Job{ID: "j-" + st, Status: st, Logs: []model.JobLog{}, Summary: map[string]any{}}
		Default.markZombie(j, "x")
		if j.GetStatus() != st {
			t.Fatalf("%s 任务被改成 %q", st, j.GetStatus())
		}
		if len(j.Logs) != 0 {
			t.Fatalf("%s 任务不应记僵尸日志：%#v", st, j.Logs)
		}
	}
}

// ReleaseQueuedSlots 覆盖全部槽位类型，且只生效一次。
func TestReleaseQueuedSlotsCoversAllSlots(t *testing.T) {
	newTestManager(t)
	ScanJobBusy.Store(true)
	autoLease, ok := AutoJobBusy.TryAcquire("test-auto")
	if !ok {
		t.Fatal("测试准备：auto 槽位应可占用")
	}
	downloadLease, ok := DownloadJobBusy.TryAcquire("test-download")
	if !ok {
		t.Fatal("测试准备：download 槽位应可占用")
	}
	fixLease, ok := FixJobBusy.TryAcquire("test-fix")
	if !ok {
		t.Fatal("测试准备：fix 槽位应可占用")
	}
	regionLease, ok := regionSlot.TryAcquire("test-region")
	if !ok {
		t.Fatal("测试准备：region 槽位应可占用")
	}
	cueLease, ok := cueSlot.TryAcquire("test-cue")
	if !ok {
		t.Fatal("测试准备：cue 槽位应可占用")
	}

	j := &Job{ID: "j1", Kind: "auto", Status: "queued", Logs: []model.JobLog{}, Summary: map[string]any{}}
	j.addSlotLease(autoLease)
	j.addSlotLease(downloadLease)
	j.addSlotLease(fixLease)
	j.addSlotLease(regionLease)
	j.addSlotLease(cueLease)
	j.HoldsScanSlot.Store(true)
	j.HoldsAutoSlot.Store(true)
	j.HoldsDownloadSlot.Store(true)
	j.HoldsFixSlot.Store(true)
	j.HoldsCueSlot.Store(true)
	j.HoldsRegionSlot.Store(true)
	j.ReleaseQueuedSlots()

	if ScanJobBusy.Load() || AutoJobBusy.Load() || DownloadJobBusy.Load() || FixJobBusy.Load() || regionSlot.Held() {
		t.Fatal("所有槽位都应释放")
	}
	// 已释放过的任务再次释放不应清掉新任务刚抢到的槽位。
	ScanJobBusy.Store(true)
	j.ReleaseQueuedSlots()
	if !ScanJobBusy.Load() {
		t.Fatal("重复释放不能清掉别的任务持有的槽位")
	}
}

// List 要给排队任务算 queue_pos，取消中的任务算运行中；ActiveByKind 用来挡重复任务。
func TestManagerListAndActiveByKind(t *testing.T) {
	newTestManager(t)
	running := Default.NewJob("跑着", "scan")
	running.Status = "running"
	cancelling := Default.NewJob("收尾中", "download")
	cancelling.Status = "cancelling"
	queuedA := Default.NewJob("排队1", "fix")
	queuedB := Default.NewJob("排队2", "fix")
	cancelled := Default.NewJob("已取消", "cue")
	cancelled.Status = "cancelled"
	Default.Queue = []*Job{queuedA, queuedB}

	run, q := Default.List()
	if len(run) != 2 {
		t.Fatalf("运行中（含 cancelling）应有 2 条，实际 %d：%#v", len(run), run)
	}
	if len(q) != 2 {
		t.Fatalf("排队应有 2 条（已取消的除外），实际 %d：%#v", len(q), q)
	}
	if q[1].QueuePos == nil || *q[1].QueuePos != 2 || q[0].QueuePos == nil || *q[0].QueuePos != 1 {
		t.Fatalf("queue_pos 应按队列顺序给出：%#v", q)
	}

	if got := Default.ActiveByKind("download"); got == nil || got.ID != cancelling.ID {
		t.Fatalf("cancelling 也算活跃，应返回 %#v", got)
	}
	if got := Default.ActiveByKind("fix"); got == nil || got.ID != queuedA.ID {
		t.Fatalf("排队中的同类任务应算活跃：%#v", got)
	}
	if got := Default.ActiveByKind("region"); got != nil {
		t.Fatalf("没有该类任务时应返回 nil：%#v", got)
	}
	if Default.LastDoneSnapshot() != nil {
		t.Fatal("没有完成过任务时应返回 nil")
	}
}

// NewJob 按任务类型占住对应槽位；标题码走 newJobC。
func TestNewJobHoldsSlotsByKind(t *testing.T) {
	newTestManager(t)
	cases := []struct {
		kind          string
		fix, dl, auto bool
		cue, region   bool
	}{
		{"scan", false, false, false, false, false},
		{"organize", false, false, false, false, false},
		{"watchscan", false, false, false, false, false},
		{"auto", false, false, true, false, false},
		{"download", false, true, false, false, false},
		{"fix", true, false, false, false, false},
		{"cue", false, false, false, true, false},
		{"cue_tag", false, false, false, true, false},
		{"region", false, false, false, false, true},
	}
	for _, c := range cases {
		j := Default.NewJob("t", c.kind)
		if j.HoldsFixSlot.Load() != c.fix || j.HoldsDownloadSlot.Load() != c.dl ||
			j.HoldsAutoSlot.Load() != c.auto || j.HoldsCueSlot.Load() != c.cue ||
			j.HoldsRegionSlot.Load() != c.region {
			t.Fatalf("%s 槽位标记不符：%#v", c.kind, j)
		}
		wantScan := c.kind != "region"
		if j.HoldsScanSlot.Load() != wantScan {
			t.Fatalf("%s 的扫描槽位标记应为 %v", c.kind, wantScan)
		}
		if j.Status != "queued" {
			t.Fatalf("%s 新任务状态应为 queued，实际 %q", c.kind, j.Status)
		}
		if j.ID == "" || j.Context() == nil {
			t.Fatalf("%s 任务缺少 ID 或 ctx", c.kind)
		}
	}
}

// 任务表上限 60：只淘汰已结束的任务，排队/运行中的任务即使超限也不能摘掉，
// 否则它会变成「看不见但仍在跑」的隐形任务。
func TestNewJobTrimsOnlyFinishedJobs(t *testing.T) {
	newTestManager(t)
	doneID := ""
	for i := 0; i < 70; i++ {
		j := Default.NewJob("t", "scan")
		if i < 20 {
			j.Status = "done"
			if doneID == "" {
				doneID = j.ID
			}
		}
	}
	if len(Default.Order) > 60 {
		t.Fatalf("任务表应截到 60，实际 %d", len(Default.Order))
	}
	if _, ok := Default.Jobs[doneID]; ok {
		t.Fatal("最早结束的任务应被淘汰")
	}
	kept := 0
	for _, id := range Default.Order {
		if j := Default.Jobs[id]; j != nil && j.GetStatus() == "queued" {
			kept++
		}
	}
	if kept != 50 {
		t.Fatalf("20 个 ended + 50 个 queued 应全部保留排队任务，实际 %d", kept)
	}
}

// 空闲时长以 lastBeat 为准；从未 beat 过的任务回退到开始时间。
func TestIdleForFallsBackToStarted(t *testing.T) {
	j := &Job{Status: "running", Started: time.Now().Add(-time.Minute)}
	if got := j.IdleFor(); got < 30*time.Second {
		t.Fatalf("无 lastBeat 时 IdleFor 应回退到 Started，实际 %v", got)
	}
	j.Tick(1, "x")
	if got := j.IdleFor(); got > 5*time.Second {
		t.Fatalf("刚 Tick 过 IdleFor 应接近 0，实际 %v", got)
	}
}

// 进度日志上限 400 条、live_items 上限 40 条：长任务不能把快照撑爆。
func TestLogsAndLiveItemsAreCapped(t *testing.T) {
	j := newTestJob()
	for i := 0; i < 450; i++ {
		j.Logf("info", "x")
	}
	if len(j.Logs) != 400 {
		t.Fatalf("日志应截到 400 条，实际 %d", len(j.Logs))
	}
	for i := 0; i < 50; i++ {
		j.AddLiveItem(model.LiveItem{AlbumID: fmt.Sprintf("a%d", i)})
	}
	if len(j.LiveItems) != 40 {
		t.Fatalf("live_items 应截到 40 条，实际 %d", len(j.LiveItems))
	}
	if j.LiveItems[0].AlbumID != "a10" {
		t.Fatalf("应保留最近的条目，首条为 %v", j.LiveItems[0])
	}
}

// Abort 只在任务尚未结束时生效，并且要让 Exec 的 defer 看到终止原因。
func TestAbortMarksError(t *testing.T) {
	newTestManager(t)
	j := Default.NewJob("t", "scan")
	j.Status = "running"
	j.abort("任务异常：boom")
	if j.GetStatus() != "error" {
		t.Fatalf("abort 后状态应为 error，实际 %q", j.GetStatus())
	}
	if j.abortMsg == "" || !j.Cancelled() {
		t.Fatalf("abort 应记录原因并置取消标记：%#v", j)
	}
	Default.finish(j)
	if j.GetStatus() != "error" {
		t.Fatalf("带 abortMsg 的任务收尾后应为 error，实际 %q", j.GetStatus())
	}
	// 已结束任务再 abort 不应改状态，也不应再记日志。
	before := len(j.Logs)
	j.abort("again")
	if len(j.Logs) != before {
		t.Fatal("已结束任务不应再记 abort 日志")
	}
}

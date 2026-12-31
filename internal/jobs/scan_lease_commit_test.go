package jobs

import (
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

// armScanLeaseClock 在已占用的扫描租约上注入时钟：前 validCalls 次校验仍有效，
// 之后立即过期，用来模拟“预检查之后、写库锁内校验之前”租约刚好失效的竞态。
func armScanLeaseClock(t *testing.T, validCalls int32) *atomic.Int32 {
	t.Helper()
	snap := scanSlot.Snapshot()
	if !snap.Held || snap.Expires.IsZero() {
		t.Fatal("测试准备：扫描槽位应已持有且带 TTL")
	}
	validAt := snap.Expires.Add(-scanSlotLeaseTTL / 2)
	expiredAt := snap.Expires.Add(time.Second)
	var calls atomic.Int32
	old := scanSlotNowForTest
	scanSlotNowForTest = func() time.Time {
		if calls.Add(1) <= validCalls {
			return validAt
		}
		return expiredAt
	}
	t.Cleanup(func() { scanSlotNowForTest = old })
	return &calls
}

// 全量扫描提交前的检查通过后，租约在写库锁内回调时失效：必须返回错误并放弃
// 提交，曲库保持原样，不能等写盘后再记 scan_committed_after_cancel。
func TestScanCommitAbortsWhenLeaseLapsesInsideWriteLock(t *testing.T) {
	runBodyEnv(t)
	resetScanSlotLeaseForTest()

	j := Default.NewJob("扫描", "scan")
	j.Status = string(JobRunning)
	j.claimScanSlotLease()
	if j.scanSlotLeaseToken() == 0 {
		t.Fatal("测试准备：扫描任务应登记扫描租约")
	}
	calls := armScanLeaseClock(t, 2)

	root := t.TempDir()
	track := codec.TrackFromObj(map[string]any{
		"id":   "t1",
		"path": filepath.Join(root, "a.flac"),
		"name": "A",
	})
	r := &scanRun{j: j, full: false, started: time.Now().Unix()}
	r.snap = codec.LibraryFromObj(map[string]any{"tracks": map[string]any{}, "albums": map[string]any{}})
	r.prevTracks = []model.Track{}
	r.tracks = []model.Track{track}
	r.res = scan.ScanResult{
		Stats:      map[string]any{},
		Tracks:     []model.Track{track},
		ChangedIDs: map[string]bool{"t1": true},
	}
	r.buildDB()

	if r.commitDB() {
		t.Fatal("租约在写库锁内失效时不得提交曲库")
	}
	if calls.Load() < 3 {
		t.Fatalf("写库锁内应再次校验租约，实际扫描时钟只被查询 %d 次", calls.Load())
	}
	if got := len(library.Tracks.ListTracks()); got != 0 {
		t.Fatalf("租约失效后曲库不应被改写，实际写入 %d 首", got)
	}
	if j.GetStatus() != string(JobCancelled) {
		t.Fatalf("提交被租约拦下后任务应落 cancelled，实际 %q", j.GetStatus())
	}
}

// 增量扫描同样必须在写库锁内复核租约；预检查通过后租约失效必须放弃写库。
func TestWatchScanCommitAbortsWhenLeaseLapsesInsideWriteLock(t *testing.T) {
	runBodyEnv(t)
	resetScanSlotLeaseForTest()

	j := Default.NewJob("实时监控 · 增量扫描", "watchscan")
	j.Status = string(JobRunning)
	j.claimScanSlotLease()
	if j.scanSlotLeaseToken() == 0 {
		t.Fatal("测试准备：增量扫描任务应登记扫描租约")
	}
	calls := armScanLeaseClock(t, 1)

	rec := codec.TrackFromObj(map[string]any{
		"id":   "w1",
		"path": filepath.Join(t.TempDir(), "w.flac"),
	})
	r := &watchRun{
		j:    j,
		tmap: []model.Track{rec},
	}
	if r.commitDB() {
		t.Fatal("租约在写库锁内失效时增量扫描不得提交曲库")
	}
	if calls.Load() < 2 {
		t.Fatalf("增量扫描写库锁内应再次校验租约，实际扫描时钟只被查询 %d 次", calls.Load())
	}
	if got := len(library.Tracks.ListTracks()); got != 0 {
		t.Fatalf("租约失效后曲库不应被改写，实际写入 %d 首", got)
	}
	if j.GetStatus() != string(JobCancelled) {
		t.Fatalf("提交被租约拦下后任务应落 cancelled，实际 %q", j.GetStatus())
	}
}

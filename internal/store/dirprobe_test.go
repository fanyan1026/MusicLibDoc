package store

import (
	"testing"
	"time"
)

// 等待一轮探测完整结束。探测空配置只需几毫秒，running=true 可能在两次
// 轮询之间一闪而过，因此以「dirty 清空且 running=false」作为收敛条件。
func waitProbeCycle(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !DirProbeDirty() && !DirProbeRunning() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("探测未在 3 秒内结束")
}

func TestManualProbeClearsDirty(t *testing.T) {
	oldEnabled, oldGuard := AutoProbeEnabled.Load(), AutoProbeGuard
	AutoProbeEnabled.Store(false) // 关掉自动补跑，避免干扰本用例
	AutoProbeGuard = nil
	t.Cleanup(func() {
		AutoProbeEnabled.Store(oldEnabled)
		AutoProbeGuard = oldGuard
		dirProbeDirty.Store(false)
	})
	dirProbeDirty.Store(true)
	if !ProbeMusicDirsOnce() {
		t.Fatal("抢锁失败：不应有别的探测在跑")
	}
	waitProbeCycle(t)
	if DirProbeDirty() {
		t.Fatal("手动刷新也是完整一轮，完成后 dirty 应清空（否则 UI 永远提示排队）")
	}
}

func TestConfigChangeDuringProbeIsRetried(t *testing.T) {
	// 占住锁模拟「探测进行中」。
	if !dirProbeBusy.TryLock() {
		t.Fatal("锁被占用：用例之间不应有探测在跑")
	}
	oldEnabled, oldGuard := AutoProbeEnabled.Load(), AutoProbeGuard
	AutoProbeEnabled.Store(true)
	AutoProbeGuard = nil
	t.Cleanup(func() {
		AutoProbeEnabled.Store(oldEnabled)
		AutoProbeGuard = oldGuard
		dirProbeDirty.Store(false)
	})
	dirProbeDirty.Store(false)
	// 配置在探测期间变化：抢锁失败必须置 dirty，否则这轮变化被静默丢失。
	maybeReprobeMusicDirs()
	if !DirProbeDirty() {
		t.Fatal("探测进行中配置变化应置 dirty 等待补跑")
	}
	dirProbeBusy.Unlock()
	MaybeRetryDirProbe()
	waitProbeCycle(t)
	if DirProbeDirty() {
		t.Fatal("补跑完成后 dirty 应清空")
	}
}

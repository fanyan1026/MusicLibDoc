package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func resetSweepGateForTest(t *testing.T) {
	t.Helper()
	resetWriteTempSweepGate()
	t.Cleanup(resetWriteTempSweepGate)
}

func writeStaleSweepTemp(t *testing.T, dir, name string) string {
	t.Helper()
	full := filepath.Join(dir, name)
	if err := os.WriteFile(full, []byte("tmp"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(full, old, old); err != nil {
		t.Fatal(err)
	}
	return full
}

func setSweepGateState(t *testing.T, dir string, age time.Duration, failed bool) {
	t.Helper()
	key := sweepGateKey(dir)
	g := &writeTempSweepGate
	g.mu.Lock()
	g.last[key] = time.Now().Add(-age)
	g.failed[key] = failed
	g.mu.Unlock()
}

func sweepGateLast(dir string) time.Time {
	key := sweepGateKey(dir)
	g := &writeTempSweepGate
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.last[key]
}

func sweepGateFailed(dir string) bool {
	key := sweepGateKey(dir)
	g := &writeTempSweepGate
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.failed[key]
}

func assertSweepGone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("超龄 staging 应被清理：%s err=%v", path, err)
	}
}

func assertSweepKept(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("staging 不应被清理：%s err=%v", path, err)
	}
}

func TestMaybeSweepThrottlesSameDirAndIsolatesDirs(t *testing.T) {
	resetSweepGateForTest(t)
	dirA, dirB := t.TempDir(), t.TempDir()
	first := writeStaleSweepTemp(t, dirA, ".ldtmp-first.flac")
	MaybeSweepStaleWriteTemps(dirA)
	assertSweepGone(t, first)

	second := writeStaleSweepTemp(t, dirA, ".ldtmp-second.flac")
	MaybeSweepStaleWriteTemps(dirA)
	assertSweepKept(t, second)

	other := writeStaleSweepTemp(t, dirB, ".ldtmp-other.flac")
	MaybeSweepStaleWriteTemps(dirB)
	assertSweepGone(t, other)

	setSweepGateState(t, dirA, writeTempSweepInterval+time.Second, false)
	MaybeSweepStaleWriteTemps(dirA)
	assertSweepGone(t, second)
}

func TestMaybeSweepSkipsBusyDir(t *testing.T) {
	resetSweepGateForTest(t)
	dir := t.TempDir()
	stale := writeStaleSweepTemp(t, dir, ".ldtmp-busy.flac")
	key := sweepGateKey(dir)
	g := &writeTempSweepGate
	g.mu.Lock()
	g.busy[key] = true
	g.mu.Unlock()

	MaybeSweepStaleWriteTemps(dir)
	assertSweepKept(t, stale)

	g.mu.Lock()
	if !g.busy[key] {
		g.mu.Unlock()
		t.Fatal("busy 标记不应被被跳过的调用清掉")
	}
	delete(g.busy, key)
	g.mu.Unlock()
	MaybeSweepStaleWriteTemps(dir)
	assertSweepGone(t, stale)
}

func TestMaybeSweepFailureUsesShortBackoffAndRecovers(t *testing.T) {
	resetSweepGateForTest(t)
	bad := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(bad, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	MaybeSweepStaleWriteTemps(bad)
	if !sweepGateFailed(bad) {
		t.Fatal("目录枚举失败应标记失败")
	}

	setSweepGateState(t, bad, 30*time.Second, true)
	saved := sweepGateLast(bad)
	MaybeSweepStaleWriteTemps(bad)
	if !sweepGateLast(bad).Equal(saved) {
		t.Fatal("失败目录 1 分钟内不应重试")
	}

	before := time.Now()
	setSweepGateState(t, bad, 2*time.Minute, true)
	MaybeSweepStaleWriteTemps(bad)
	if sweepGateLast(bad).Before(before) {
		t.Fatal("失败退避 1 分钟后应重试")
	}
	if !sweepGateFailed(bad) {
		t.Fatal("仍无法枚举目录时应保持失败状态")
	}

	if err := os.Remove(bad); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(bad, 0o755); err != nil {
		t.Fatal(err)
	}
	stale := writeStaleSweepTemp(t, bad, ".ldtmp-recover.flac")
	setSweepGateState(t, bad, 2*time.Minute, true)
	MaybeSweepStaleWriteTemps(bad)
	assertSweepGone(t, stale)
	if sweepGateFailed(bad) {
		t.Fatal("恢复成功后应清除失败标记")
	}
}

func TestMaybeSweepSuccessKeepsTenMinuteThrottle(t *testing.T) {
	resetSweepGateForTest(t)
	dir := t.TempDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	MaybeSweepStaleWriteTemps(dir)
	if sweepGateFailed(dir) {
		t.Fatal("正常目录首次扫描不应标记失败")
	}

	stale := writeStaleSweepTemp(t, dir, ".ldtmp-within.flac")
	setSweepGateState(t, dir, 2*time.Minute, false)
	MaybeSweepStaleWriteTemps(dir)
	assertSweepKept(t, stale)

	setSweepGateState(t, dir, writeTempSweepInterval+time.Second, false)
	MaybeSweepStaleWriteTemps(dir)
	assertSweepGone(t, stale)
}

func TestResetWriteTempSweepGateClearsState(t *testing.T) {
	resetSweepGateForTest(t)
	dir := t.TempDir()
	writeStaleSweepTemp(t, dir, ".ldtmp-reset.flac")
	MaybeSweepStaleWriteTemps(dir)
	if sweepGateLast(dir).IsZero() {
		t.Fatal("扫描后应记录最近清扫时间")
	}
	resetWriteTempSweepGate()
	g := &writeTempSweepGate
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.last) != 0 || len(g.busy) != 0 || len(g.failed) != 0 {
		t.Fatalf("重置后 gate 应为空：last=%d busy=%d failed=%d", len(g.last), len(g.busy), len(g.failed))
	}
}

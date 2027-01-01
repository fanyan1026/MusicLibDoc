package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/pathguard"
)

func TestSweepGateKeyFollowsPlatformCaseSemantics(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "Album")
	b := filepath.Join(dir, "album")
	ka, kb := sweepGateKey(a), sweepGateKey(b)
	if pathguard.CaseInsensitive(dir) {
		if ka != kb {
			t.Fatalf("大小写不敏感文件系统上同一目录不同大小写应归一为同一 key：%q vs %q", ka, kb)
		}
		if ka != strings.ToLower(ka) {
			t.Fatalf("大小写不敏感文件系统上 key 应为小写：%q", ka)
		}
	} else if ka == kb {
		t.Fatalf("大小写敏感文件系统不应合并不同目录 key：%q", ka)
	}
}

func TestSweepGateKeyUsesCaseInsensitiveProbe(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "Album")
	b := filepath.Join(dir, "album")
	insensitive := func(string) bool { return true }
	if sweepGateKeyFor(a, insensitive) != sweepGateKeyFor(b, insensitive) {
		t.Fatal("探针判定大小写不敏感时应归一为同一 key")
	}
	sensitive := func(string) bool { return false }
	if sweepGateKeyFor(a, sensitive) == sweepGateKeyFor(b, sensitive) {
		t.Fatal("探针判定大小写敏感时不应折叠路径")
	}
}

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
	old := time.Now().Add(-(TxSweepMaxAge + time.Hour))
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

func TestMaybeSweepGateKeeps2049ActiveDirs(t *testing.T) {
	resetSweepGateForTest(t)
	base := filepath.Join(t.TempDir(), "lib")
	keys := make([]string, sweepGatePruneThreshold)
	now := time.Now()
	g := &writeTempSweepGate
	g.mu.Lock()
	for i := range keys {
		keys[i] = sweepGateKey(filepath.Join(base, fmt.Sprintf("dir-%04d", i)))
		g.last[keys[i]] = now.Add(-time.Duration(len(keys)-i) * time.Millisecond)
		g.failed[keys[i]] = true
	}
	g.mu.Unlock()

	dir := t.TempDir()
	MaybeSweepStaleWriteTemps(dir)
	cur := sweepGateKey(dir)

	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.last) != sweepGatePruneThreshold+1 {
		t.Fatalf("2049 个活跃目录不应丢失节流状态，实际保留 %d 项", len(g.last))
	}
	if _, ok := g.last[keys[0]]; !ok {
		t.Fatal("清理过期时不应淘汰仍在窗口内的最旧活跃目录")
	}
	if _, ok := g.failed[keys[0]]; !ok {
		t.Fatal("活跃失败目录的失败标记不应被误删")
	}
	if _, ok := g.last[cur]; !ok {
		t.Fatal("当前目录应保留清扫记录")
	}
	if g.lastPrune.IsZero() {
		t.Fatal("超过软阈值后应执行过期清理")
	}
}

func TestMaybeSweepGatePrunesExpiredBeforeEvictingActive(t *testing.T) {
	resetSweepGateForTest(t)
	base := filepath.Join(t.TempDir(), "lib")
	total := sweepGatePruneThreshold
	activeCount := 100
	now := time.Now()
	activeKeys := make([]string, activeCount)
	expiredKeys := make([]string, 0, total-activeCount)
	g := &writeTempSweepGate
	g.mu.Lock()
	for i := 0; i < total; i++ {
		key := sweepGateKey(filepath.Join(base, fmt.Sprintf("dir-%04d", i)))
		failed := i%2 == 1
		if i < activeCount {
			activeKeys[i] = key
			if failed {
				g.last[key] = now.Add(-30 * time.Second)
				g.failed[key] = true
			} else {
				g.last[key] = now.Add(-9 * time.Minute)
			}
			continue
		}
		expiredKeys = append(expiredKeys, key)
		if failed {
			g.last[key] = now.Add(-2 * time.Minute)
			g.failed[key] = true
		} else {
			g.last[key] = now.Add(-11 * time.Minute)
		}
	}
	g.mu.Unlock()

	dir := t.TempDir()
	MaybeSweepStaleWriteTemps(dir)
	cur := sweepGateKey(dir)

	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.last) != activeCount+1 {
		t.Fatalf("应先清掉全部过期条目并保留活跃目录，期望 %d 项，实际 %d", activeCount+1, len(g.last))
	}
	for _, key := range expiredKeys {
		if _, ok := g.last[key]; ok {
			t.Fatalf("过期条目不应继续占用节流表：%s", key)
		}
		if _, ok := g.failed[key]; ok {
			t.Fatalf("过期条目的失败标记应一并清除：%s", key)
		}
	}
	for _, key := range activeKeys {
		if _, ok := g.last[key]; !ok {
			t.Fatalf("仍在节流窗口内的目录不应被淘汰：%s", key)
		}
	}
	if _, ok := g.last[cur]; !ok {
		t.Fatal("当前目录应保留清扫记录")
	}
}

func TestMaybeSweepGateEvictsOldestAtHardCap(t *testing.T) {
	resetSweepGateForTest(t)
	base := filepath.Join(t.TempDir(), "lib")
	keys := make([]string, sweepGateMaxKeys)
	now := time.Now()
	g := &writeTempSweepGate
	g.mu.Lock()
	for i := range keys {
		keys[i] = sweepGateKey(filepath.Join(base, fmt.Sprintf("dir-%05d", i)))
		g.last[keys[i]] = now.Add(-time.Duration(len(keys)-i) * time.Microsecond)
		g.failed[keys[i]] = true
	}
	g.lastPrune = now
	g.mu.Unlock()

	dir := t.TempDir()
	MaybeSweepStaleWriteTemps(dir)
	cur := sweepGateKey(dir)

	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.last) != sweepGateMaxKeys {
		t.Fatalf("极端超限后应只保留 %d 项，实际 %d", sweepGateMaxKeys, len(g.last))
	}
	if _, ok := g.last[keys[0]]; ok {
		t.Fatal("硬上限淘汰应移除最旧目录")
	}
	if _, ok := g.failed[keys[0]]; ok {
		t.Fatal("被淘汰目录的失败标记应一并删除")
	}
	if _, ok := g.last[keys[1]]; !ok {
		t.Fatal("硬上限淘汰不应批量清掉其他目录")
	}
	if _, ok := g.last[cur]; !ok {
		t.Fatal("当前目录应保留")
	}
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

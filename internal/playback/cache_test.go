package playback

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
)

func testCache(t *testing.T) (*Cache, string) {
	t.Helper()
	root := t.TempDir()
	c := NewCache(func() string { return root }, func() string { return "" }, func(string, string) {})
	dir := filepath.Join(root, "playcache")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return c, dir
}

func TestCacheClearSkipsFreshWithoutWaitingTranscode(t *testing.T) {
	c, dir := testCache(t)
	fresh := filepath.Join(dir, "fresh.mp3")
	stale := filepath.Join(dir, "stale.mp3")
	for _, p := range []string{fresh, stale} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c.markFresh(fresh)
	t.Cleanup(func() {
		c.freshMu.Lock()
		delete(c.fresh, filepath.Clean(fresh))
		c.freshMu.Unlock()
	})
	// 占满全部转码槽位；清缓存只取路径锁，不能被转码卡住。
	c.buildSema <- struct{}{}
	c.buildSema <- struct{}{}
	defer func() {
		<-c.buildSema
		<-c.buildSema
	}()
	done := make(chan struct{})
	var files, skipped int
	var failed []string
	go func() {
		files, _, skipped, failed = c.Clear()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("转码槽位占满时 Clear 被阻塞")
	}
	if files != 1 || skipped != 1 || len(failed) != 0 {
		t.Fatalf("清理结果异常：files=%d skipped=%d failed=%v", files, skipped, failed)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("刚使用中的缓存应保留：%v", err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("旧缓存应被删除，err=%v", err)
	}
}

func TestCacheClearSkipsActivePathLockWithoutWaiting(t *testing.T) {
	c, dir := testCache(t)
	active := filepath.Join(dir, "active.mp3")
	idle := filepath.Join(dir, "idle.mp3")
	for _, p := range []string{active, idle} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// 模拟正在转码：路径锁被占用（不碰全局槽位，确保测的是路径锁本身）。
	unlock := c.lockPath(active)
	done := make(chan struct{})
	var files, skipped int
	var failed []string
	go func() {
		files, _, skipped, failed = c.Clear()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		unlock()
		t.Fatal("Clear 不应等待正在转码文件的路径锁")
	}
	unlock()
	if files != 1 || skipped != 1 || len(failed) != 0 {
		t.Fatalf("清理结果异常：files=%d skipped=%d failed=%v", files, skipped, failed)
	}
	if _, err := os.Stat(active); err != nil {
		t.Fatalf("活动缓存文件应保留：%v", err)
	}
	if _, err := os.Stat(idle); !os.IsNotExist(err) {
		t.Fatalf("空闲缓存文件应删除，err=%v", err)
	}
}

func TestCacheFreshAndLocks(t *testing.T) {
	c, dir := testCache(t)
	target := filepath.Join(dir, "x.mp3")
	if c.recentlyBuilt(target) {
		t.Fatal("未登记的文件不应算最近构建")
	}
	c.markFresh("")
	c.markFresh(target)
	if !c.recentlyBuilt(target) {
		t.Fatal("登记后应算最近构建")
	}
	unlock := c.lock(target)
	if _, ok := c.tryLock(target); ok {
		t.Fatal("已持有的键不能被二次加锁")
	}
	unlock()
	unlock2, ok := c.tryLock(target)
	if !ok {
		t.Fatal("释放后应能加锁")
	}
	unlock2()
	touchCache(target)
}

func TestCacheFreshSurvivesGCWithoutKeep(t *testing.T) {
	c, dir := testCache(t)
	t.Setenv(envkeys.PlayCacheMaxMB, "500")
	t.Setenv(envkeys.PlayCacheWatermarkMB, "350")
	oldPath := filepath.Join(dir, "old.nopic.flac")
	freshPath := filepath.Join(dir, "fresh.mp3")
	for path, size := range map[string]int64{oldPath: 200 << 20, freshPath: 400 << 20} {
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Truncate(size); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	oldTime := time.Now().Add(-time.Hour)
	if err := os.Chtimes(oldPath, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	c.markFresh(freshPath)
	t.Cleanup(func() {
		c.freshMu.Lock()
		delete(c.fresh, filepath.Clean(freshPath))
		c.freshMu.Unlock()
	})
	freed, saved := c.GCKeep("")
	if freed != 1 || saved != 200<<20 {
		t.Fatalf("GC freed=%d saved=%d，应只删旧文件", freed, saved)
	}
	if _, err := os.Stat(freshPath); err != nil {
		t.Fatalf("新鲜缓存被 GC 删除：%v", err)
	}
}

func TestCacheFreshExpires(t *testing.T) {
	c, _ := testCache(t)
	p := filepath.Join(t.TempDir(), "a.mp3")
	c.markFresh(p)
	defer func() {
		c.freshMu.Lock()
		delete(c.fresh, filepath.Clean(p))
		c.freshMu.Unlock()
	}()
	if !c.recentlyBuilt(p) {
		t.Fatal("刚登记应判定为新鲜")
	}
	c.freshMu.Lock()
	c.fresh[filepath.Clean(p)] = time.Now().Add(-freshTTL - time.Second)
	c.freshMu.Unlock()
	if c.recentlyBuilt(p) {
		t.Fatal("超过 TTL 后不应再算新鲜")
	}
}

func TestCacheStatsClearAndGC(t *testing.T) {
	c, dir := testCache(t)
	t.Setenv(envkeys.PlayCacheMaxMB, "50")
	t.Setenv(envkeys.PlayCacheWatermarkMB, "20")
	mk := func(name string, size int64) string {
		p := filepath.Join(dir, name)
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Truncate(size); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		return p
	}
	keep := mk("keep.mp3", 20<<20)
	mk("old.nopic.flac", 20<<20)
	oldFast := mk("old.fast.m4a", 20<<20)
	other := mk("user-note.txt", 20<<20)
	if files, size := c.Stats(); files != 4 || size != 80<<20 {
		t.Fatalf("Stats 应包含全部普通文件：files=%d size=%d", files, size)
	}
	if freed, saved := c.GCKeep(keep); freed == 0 || saved == 0 {
		t.Fatalf("超过上限应触发回收：freed=%d saved=%d", freed, saved)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("keep 必须保留：%v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("非缓存文件不能删：%v", err)
	}
	if _, err := os.Stat(oldFast); err == nil {
		t.Fatal("超限后旧缓存应被清掉")
	}
	if freed, _ := c.GC(); freed != 0 {
		t.Fatalf("低于水位不应再回收：%d", freed)
	}
	if files, _, skipped, failed := c.Clear(); files != 2 || skipped != 0 || len(failed) != 0 {
		t.Fatalf("Clear 应删掉剩余普通文件：files=%d skipped=%d failed=%v", files, skipped, failed)
	}
	if _, err := os.Stat(other); err == nil {
		t.Fatal("Clear 应清掉目录内全部普通文件")
	}
	_ = os.RemoveAll(dir)
	if files, size := c.Stats(); files != 0 || size != 0 {
		t.Fatalf("目录不存在时 Stats 应为 0：%d %d", files, size)
	}
	if files, size, skipped, failed := c.Clear(); files != 0 || size != 0 || skipped != 0 || failed != nil {
		t.Fatalf("目录不存在时 Clear 应为 0：%d %d %d %v", files, size, skipped, failed)
	}
	if freed, saved := c.GC(); freed != 0 || saved != 0 {
		t.Fatalf("目录不存在时 GC 应为 0：%d %d", freed, saved)
	}
}

func TestCacheFlacFixAndNoFFmpeg(t *testing.T) {
	c, _ := testCache(t)
	src, _ := flacWithPicture(t)
	out := c.FlacFix(src)
	if out == "" {
		t.Fatal("坏封面 FLAC 应生成去封面缓存")
	}
	if again := c.FlacFix(src); again != out {
		t.Fatalf("同一源文件应命中同一缓存：%q vs %q", out, again)
	}
	// 命中不能再改缓存文件的 mtime；预探测缓存依赖稳定状态。
	st1, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Unix(1700000000, 123000000)
	if err := os.Chtimes(out, old, old); err != nil {
		t.Fatal(err)
	}
	_ = c.FlacFix(src)
	st2, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if !st2.ModTime().Equal(old) {
		t.Fatalf("FlacFix 命中不应刷新 mtime：%v -> %v (was %v)", old, st2.ModTime(), st1.ModTime())
	}
	bad := filepath.Join(t.TempDir(), "bad.bin")
	if err := os.WriteFile(bad, []byte("not flac"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := c.FlacFix(bad); got != "" {
		t.Fatalf("非 FLAC 不应生成缓存：%q", got)
	}
	if got := c.Mp3From(src, src); got != "" {
		t.Fatalf("没有 ffmpeg 时不应转码：%q", got)
	}
}

func TestListCacheEntriesReclaimsStaleOrphanTemp(t *testing.T) {
	c, dir := testCache(t)
	oldTmp := filepath.Join(dir, "abc123.mp3.998877.tmp")
	youngTmp := filepath.Join(dir, "def456.mp3.112233.tmp")
	for _, p := range []string{oldTmp, youngTmp} {
		if err := os.WriteFile(p, []byte("partial"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-2 * transcodeTimeout)
	if err := os.Chtimes(oldTmp, old, old); err != nil {
		t.Fatal(err)
	}
	items, total := c.listCacheEntries()
	if len(items) != 1 || items[0].path != oldTmp || total != int64(len("partial")) {
		t.Fatalf("应只回收超龄构建残留并忽略新临时文件：%+v total=%d", items, total)
	}
	if orphanCacheTemp("notatemp.txt", old) {
		t.Fatal("非 .tmp 文件不应被当成构建残留")
	}
}

func TestLimitsAndHumanBytes(t *testing.T) {
	t.Setenv(envkeys.PlayCacheMaxMB, "100")
	t.Setenv(envkeys.PlayCacheWatermarkMB, "60")
	maxBytes, watermark := Limits()
	if maxBytes != 100<<20 || watermark != 60<<20 {
		t.Fatalf("Limits=%d/%d", maxBytes, watermark)
	}
	t.Setenv(envkeys.PlayCacheMaxMB, "1")
	t.Setenv(envkeys.PlayCacheWatermarkMB, "1")
	maxBytes, watermark = Limits()
	if maxBytes != 50<<20 || watermark != 10<<20 {
		t.Fatalf("非法下限应夹到 50MB/10MB：%d/%d", maxBytes, watermark)
	}
	if HumanBytes(512) != "512 B" || HumanBytes(2<<20) != "2.0 MB" {
		t.Fatalf("HumanBytes 格式错误")
	}
}

package httpapi

// 试听缓存（转码/去封面/LRU）的路径测试。
//
// 缓存层判错的代价是「明明能放的歌放不出来」：键算错会复用别的曲目的转码结果，
// LRU 判错会删掉正在打开的文件，转码判据错会把浏览器原生支持的格式也转一遍。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 清缓存不能被正在进行的转码卡住；刚使用中的缓存要明确计入 skipped，而不是静默留着。
func TestClearPlayCacheSkipsFreshWithoutWaitingTranscode(t *testing.T) {
	cacheDir := initPlayCacheTest(t)
	fresh := filepath.Join(cacheDir, "fresh.mp3")
	stale := filepath.Join(cacheDir, "stale.mp3")
	if err := os.WriteFile(fresh, []byte("fresh"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stale, []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	markPlayCacheFresh(fresh)
	t.Cleanup(func() {
		playCacheFreshMu.Lock()
		delete(playCacheFresh, filepath.Clean(fresh))
		playCacheFreshMu.Unlock()
	})

	// 占满全部转码信号量；旧实现调用 lockPlayCache 会永久等到这里释放。
	playCacheBuildSema <- struct{}{}
	playCacheBuildSema <- struct{}{}
	defer func() {
		<-playCacheBuildSema
		<-playCacheBuildSema
	}()
	type clearResult struct {
		files, skipped int
		failed         []string
	}
	done := make(chan clearResult, 1)
	go func() {
		files, _, skipped, failed := ClearPlayCache()
		done <- clearResult{files: files, skipped: skipped, failed: failed}
	}()
	select {
	case got := <-done:
		if got.files != 1 || got.skipped != 1 || len(got.failed) != 0 {
			t.Fatalf("清理结果异常：%+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("转码槽位占满时 ClearPlayCache 被阻塞")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("刚使用中的缓存应保留：%v", err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("旧缓存应被删除，err=%v", err)
	}
}

func initPlayCacheTest(t *testing.T) string {
	t.Helper()
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	dir := filepath.Join(store.DataDir(), "playcache")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("建缓存目录失败：%v", err)
	}
	return dir
}

// 转码判据：只有浏览器确实放不了的（超高采样率/位深/多声道/ALAC/AC3/DSD）才转码，
// FLAC 与 16bit/44.1k 一律直出，避免每次试听都白转一遍。
func TestNeedsTranscode(t *testing.T) {
	cases := []struct {
		name string
		info core.Obj
		want bool
	}{
		{"没有探测信息", core.Obj{}, false},
		{"普通 flac", core.Obj{"codec": "flac", "sample_rate": 44100, "bits": 16, "channels": 2}, false},
		{"高采样率", core.Obj{"codec": "flac", "sample_rate": 384000}, true},
		{"24bit 以上", core.Obj{"codec": "flac", "bits": 32}, true},
		{"多声道", core.Obj{"codec": "flac", "channels": 6}, true},
		{"alac", core.Obj{"codec": "ALAC"}, true},
		{"ac3", core.Obj{"codec": "ac-3"}, true},
		{"dsd", core.Obj{"codec": "dsd64"}, true},
		{"dst", core.Obj{"codec": "dst"}, true},
		{"字符串数值", core.Obj{"sample_rate": "96000", "bits": "16"}, false},
		{"非法数值", core.Obj{"sample_rate": "x", "bits": "y"}, false},
	}
	for _, c := range cases {
		if got := NeedsTranscode(c.info); got != c.want {
			t.Errorf("%s: NeedsTranscode=%v，应为 %v", c.name, got, c.want)
		}
	}
}

func TestIntOfAndHumanBytesAndCtype(t *testing.T) {
	intCases := []struct {
		in   interface{}
		want int
		ok   bool
	}{
		{float64(3), 3, true},
		{int(7), 7, true},
		{"9", 9, true},
		{" 10 ", 10, true},
		{"x", 0, false},
		{nil, 0, false},
		{true, 0, false},
		// JSON 解出来的数值只会是 float64，其它数值类型不支持是既定契约。
		{float32(2), 0, false},
		{int64(8), 0, false},
	}
	for _, c := range intCases {
		got, ok := intOf(c.in)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("intOf(%v)=(%d,%v)，应为 (%d,%v)", c.in, got, ok, c.want, c.ok)
		}
	}

	byteCases := map[int64]string{
		512:                    "512 B",
		2 * 1024:               "2.0 KB",
		3 * 1024 * 1024:        "3.0 MB",
		5 * 1024 * 1024 * 1024: "5.00 GB",
	}
	for in, want := range byteCases {
		if got := humanBytes(in); got != want {
			t.Errorf("humanBytes(%d)=%q，应为 %q", in, got, want)
		}
	}

	ctypeCases := map[string]string{
		"a.MP3": "audio/mpeg", "a.flac": "audio/flac", "a.m4a": "audio/mp4",
		"a.aac": "audio/aac", "a.opus": "audio/ogg", "a.wav": "audio/wav",
		"a.ape": "audio/x-ape", "a.wma": "audio/x-ms-wma", "a.dsf": "audio/x-dsf",
		"a.dff": "audio/x-dff", "a.txt": "application/octet-stream",
	}
	for in, want := range ctypeCases {
		if got := audioCtype(in); got != want {
			t.Errorf("audioCtype(%q)=%q，应为 %q", in, got, want)
		}
	}
}

// 环境变量上限：非法/越界值一律回落到默认或边界，避免把 max 调成 0 后
// 每次试听都把整个缓存清空。
func TestPlayCacheLimitsEnv(t *testing.T) {
	if _, wm := playCacheLimits(); wm != int64(defaultPlayCacheMaxMB*7/10)*1024*1024 {
		t.Fatalf("默认水位应为 70%% 上限，实际 %d", wm)
	}
	t.Setenv(envkeys.PlayCacheMaxMB, "not-a-number")
	if max, _ := playCacheLimits(); max != int64(defaultPlayCacheMaxMB)*1024*1024 {
		t.Fatalf("非法值应回落默认，实际 %d", max)
	}
	t.Setenv(envkeys.PlayCacheMaxMB, "1")
	if max, _ := playCacheLimits(); max != int64(playCacheMinMB)*1024*1024 {
		t.Fatalf("低于下限应抬到下限，实际 %d", max)
	}
	t.Setenv(envkeys.PlayCacheMaxMB, "999999")
	if max, _ := playCacheLimits(); max != int64(playCacheMaxMBLimit)*1024*1024 {
		t.Fatalf("超过上限应压到上限，实际 %d", max)
	}
	// 水位 >= 上限时回落到 70%，否则 GC 会一直认为「已达标」而不清理。
	t.Setenv(envkeys.PlayCacheMaxMB, "100")
	t.Setenv(envkeys.PlayCacheWatermarkMB, "100")
	max, wm := playCacheLimits()
	if max != int64(100)*1024*1024 || wm != int64(70)*1024*1024 {
		t.Fatalf("水位应回落到 70%%：max=%d wm=%d", max, wm)
	}
	t.Setenv(envkeys.PlayCacheWatermarkMB, "5")
	if _, wm := playCacheLimits(); wm != int64(playCacheMinWatermarkMB)*1024*1024 {
		t.Fatalf("水位低于下限应抬到下限，实际 %d", wm)
	}
}

// 缓存键必须随内容变化：同一路径换文件（mtime/size 变）绝不能复用旧转码结果。
func TestPlayCacheKeyTracksFileIdentity(t *testing.T) {
	initPlayCacheTest(t)
	src := filepath.Join(t.TempDir(), "a.flac")
	if err := os.WriteFile(src, []byte("fLaC-1"), 0o644); err != nil {
		t.Fatal(err)
	}
	key1, err := playCacheKeyOf(src)
	if err != nil || len(key1) != 20 {
		t.Fatalf("键应为 20 位 hex：%q %v", key1, err)
	}
	if err := os.WriteFile(src, []byte("fLaC-2-longer"), 0o644); err != nil {
		t.Fatal(err)
	}
	key2, err := playCacheKeyOf(src)
	if err != nil || key1 == key2 {
		t.Fatalf("文件变化后键必须变化：%q %q %v", key1, key2, err)
	}
	if _, err := playCacheKeyOf(filepath.Join(t.TempDir(), "missing.flac")); err == nil {
		t.Fatal("不存在的文件应返回错误")
	}

	out, ok := playCachePath(src, ".nopic.flac")
	if !ok || !strings.HasSuffix(out, ".nopic.flac") {
		t.Fatalf("缓存路径应带后缀：%q %v", out, ok)
	}
	if filepath.Dir(out) != filepath.Join(store.DataDir(), "playcache") {
		t.Fatalf("缓存必须落在 data/playcache：%q", out)
	}
	if _, ok := playCachePath(filepath.Join(t.TempDir(), "gone.flac"), ".mp3"); ok {
		t.Fatal("源文件不存在时不应给缓存路径")
	}
}

// 最近构建登记与构建锁：GC 依赖它们避免删掉「刚 rename 完、还没被 open」的文件。
func TestPlayCacheFreshAndLocks(t *testing.T) {
	initPlayCacheTest(t)
	target := filepath.Join(store.DataDir(), "playcache", "x.mp3")
	if playCacheRecentlyBuilt(target) {
		t.Fatal("未登记的文件不应算最近构建")
	}
	markPlayCacheFresh("")
	markPlayCacheFresh(target)
	if !playCacheRecentlyBuilt(target) {
		t.Fatal("登记后应算最近构建")
	}

	unlock := lockPlayCache(target)
	if _, ok := tryLockPlayCache(target); ok {
		t.Fatal("已持有的键不能被二次加锁")
	}
	unlock()
	unlock2, ok := tryLockPlayCache(target)
	if !ok {
		t.Fatal("释放后应能加锁")
	}
	unlock2()

	// touchCache：文件存在时刷新 mtime，不存在时静默返回。
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	touchCache(target)
	touchCache(filepath.Join(store.DataDir(), "playcache", "missing.mp3"))
}

// LRU：只清自己生成的三类文件，总量降到水位以下即停，keep 指向的文件保留。
func TestPlayCacheStatsClearAndGC(t *testing.T) {
	dir := initPlayCacheTest(t)
	t.Setenv(envkeys.PlayCacheMaxMB, "50")       // 下限 50MB
	t.Setenv(envkeys.PlayCacheWatermarkMB, "20") // 水位 20MB

	// 用稀疏文件把容量撑过上限，避免真的写 50MB。
	mk := func(name string, size int64) string {
		p := filepath.Join(dir, name)
		f, err := os.Create(p)
		if err != nil {
			t.Fatalf("建缓存文件失败：%v", err)
		}
		if err := f.Truncate(size); err != nil {
			t.Fatalf("扩展失败：%v", err)
		}
		_ = f.Close()
		return p
	}
	keep := mk("keep.mp3", 20<<20)
	mk("old.nopic.flac", 20<<20)
	mk("old.fast.m4a", 20<<20)
	other := mk("user-note.txt", 20<<20) // 不是缓存产物，绝不能删

	if files, size := PlayCacheStats(); files != 4 || size != 80<<20 {
		t.Fatalf("统计应包含全部普通文件：files=%d size=%d", files, size)
	}

	freed, saved := PlayCacheGCKeep(keep)
	if freed == 0 || saved == 0 {
		t.Fatalf("超过上限应触发回收：freed=%d saved=%d", freed, saved)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("keep 指向的文件必须保留：%v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("非缓存文件不能被删：%v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "old.fast.m4a")); err == nil {
		t.Fatal("超出上限后旧缓存应被清掉")
	}

	// 再跑一次：总量已低于水位，不应再删（keep 之外都清空也算达标）。
	if freed, _ := PlayCacheGC(); freed != 0 {
		t.Fatalf("低于水位时不应再回收，实际 %d", freed)
	}

	files, size, skipped, failed := ClearPlayCache()
	if files != 2 || size == 0 || skipped != 0 || len(failed) != 0 {
		t.Fatalf("清空应删掉剩下的两个文件：files=%d size=%d skipped=%d failed=%v", files, size, skipped, failed)
	}
	if _, err := os.Stat(other); err == nil {
		t.Fatal("ClearPlayCache 应清掉目录内全部普通文件（含非缓存产物）")
	}

	// 目录不存在时统计/清空/GC 都应为 0 而不是报错。
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if files, size := PlayCacheStats(); files != 0 || size != 0 {
		t.Fatalf("目录不存在时统计应为 0：%d %d", files, size)
	}
	if files, size, skipped, failed := ClearPlayCache(); files != 0 || size != 0 || skipped != 0 || failed != nil {
		t.Fatalf("目录不存在时清空应为 0：%d %d %d %v", files, size, skipped, failed)
	}
	if freed, saved := PlayCacheGC(); freed != 0 || saved != 0 {
		t.Fatalf("目录不存在时 GC 应为 0：%d %d", freed, saved)
	}
}

// FLAC 坏封面判据：非 FLAC、过短文件直接 false，真坏封面要能识别且结果缓存。
func TestFlacBadPicture(t *testing.T) {
	dir := t.TempDir()
	notFlac := filepath.Join(dir, "a.flac")
	if err := os.WriteFile(notFlac, []byte("ID3-not-a-flac"), 0o644); err != nil {
		t.Fatal(err)
	}
	if FlacBadPicture(notFlac) {
		t.Fatal("非 FLAC 文件不应判为坏封面")
	}
	short := filepath.Join(dir, "short.flac")
	if err := os.WriteFile(short, []byte("fLa"), 0o644); err != nil {
		t.Fatal(err)
	}
	if FlacBadPicture(short) {
		t.Fatal("过短文件不应判为坏封面")
	}
	// 第二次调用命中缓存，结论必须与首次一致（不能一次坏一次好）。
	if FlacBadPicture(notFlac) {
		t.Fatal("缓存复用时仍不应判为坏封面")
	}
}

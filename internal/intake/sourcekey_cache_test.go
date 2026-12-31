package intake

import (
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func resetSourceKeyCaseCacheForTest(t *testing.T) {
	t.Helper()
	oldProbe := sourceKeyCaseProbe
	t.Cleanup(func() {
		sourceKeyCaseProbe = oldProbe
		sourceKeyCaseMu.Lock()
		sourceKeyCaseCache = map[string]sourceKeyCaseEntry{}
		sourceKeyCaseMu.Unlock()
	})
	sourceKeyCaseMu.Lock()
	sourceKeyCaseCache = map[string]sourceKeyCaseEntry{}
	sourceKeyCaseMu.Unlock()
}

func TestSourceDirCaseInsensitiveCachesProbePerDirectory(t *testing.T) {
	resetSourceKeyCaseCacheForTest(t)
	root := t.TempDir()
	smb := filepath.Join(root, "smb")
	calls := map[string]int{}
	sourceKeyCaseProbe = func(dir string) bool {
		calls[dir]++
		return dir == smb
	}
	for i := 0; i < 200; i++ {
		if sourceDirCaseInsensitive(smb) != true {
			t.Fatal("注入探针应返回大小写不敏感")
		}
	}
	if calls[smb] != 1 {
		t.Fatalf("同目录 200 次只探测一次，实际 %d：%v", calls[smb], calls)
	}
	other := filepath.Join(root, "music", "artist")
	if sourceDirCaseInsensitive(other) {
		t.Fatal("未注入为不敏感的目录应返回 false")
	}
	if calls[other] != 1 {
		t.Fatalf("不同目录应分别探测：%v", calls)
	}
}

func TestSourceKeyCachesCaseProbePerDirectory(t *testing.T) {
	resetSourceKeyCaseCacheForTest(t)
	if runtime.GOOS == "windows" {
		// Windows 直接按大小写不敏感处理，不走挂载探测；仍需验证折叠语义。
		if got := SourceKey(filepath.Join(t.TempDir(), "Music", "A.FLAC")); got != strings.ToLower(got) {
			t.Fatalf("Windows SourceKey 应折叠为小写：%q", got)
		}
		return
	}
	root := t.TempDir()
	smb := filepath.Join(root, "smb")
	calls := map[string]int{}
	sourceKeyCaseProbe = func(dir string) bool {
		calls[dir]++
		return dir == smb
	}
	// 同目录 200 个文件只探测一次。
	for i := 0; i < 200; i++ {
		_ = SourceKey(filepath.Join(root, "Music", "Artist", "track-"+strings.Repeat("x", i%5)+".flac"))
	}
	dir := filepath.Join(root, "Music", "Artist")
	if calls[dir] != 1 {
		t.Fatalf("同目录应只探测一次，实际 %d 次：%v", calls[dir], calls)
	}
	// 嵌套挂载目录单独缓存为大小写不敏感，不误用父目录结论。
	got := SourceKey(filepath.Join(smb, "A.FLAC"))
	if got != strings.ToLower(filepath.Join(smb, "A.FLAC")) {
		t.Fatalf("大小写不敏感挂载下应折叠小写：%q", got)
	}
	if calls[smb] != 1 {
		t.Fatalf("嵌套目录应单独探测一次，实际 %d", calls[smb])
	}
	if got := SourceKey(filepath.Join(smb, "B.FLAC")); !strings.HasPrefix(got, strings.ToLower(smb)) {
		t.Fatalf("第二次调用应命中目录缓存：%q", got)
	}
	if calls[smb] != 1 {
		t.Fatalf("目录缓存应命中，实际探测 %d 次", calls[smb])
	}
}

func TestSourceDirCaseInsensitiveEvictsOldestLRUOnly(t *testing.T) {
	resetSourceKeyCaseCacheForTest(t)
	probed := map[string]int{}
	sourceKeyCaseProbe = func(dir string) bool { probed[dir]++; return false }
	base := time.Now().Add(-2 * time.Second)
	sourceKeyCaseMu.Lock()
	for i := 0; i < sourceKeyCaseCacheMax; i++ {
		ts := base.Add(time.Duration(i) * time.Millisecond)
		key := "k" + strconv.Itoa(i)
		sourceKeyCaseCache[key] = sourceKeyCaseEntry{insensitive: false, at: base, last: ts}
	}
	sourceKeyCaseMu.Unlock()
	// 访问最旧的 k0 使其成为最近使用；不得触发重新探测。
	if sourceDirCaseInsensitive("k0") {
		t.Fatal("缓存命中应返回原值 false")
	}
	if probed["k0"] != 0 {
		t.Fatalf("缓存命中不应重新探测：%v", probed)
	}
	if sourceDirCaseInsensitive("fresh") {
		t.Fatal("fresh 应探测为 false")
	}
	sourceKeyCaseMu.Lock()
	_, hasK0 := sourceKeyCaseCache["k0"]
	_, hasK1 := sourceKeyCaseCache["k1"]
	_, hasFresh := sourceKeyCaseCache["fresh"]
	n := len(sourceKeyCaseCache)
	sourceKeyCaseMu.Unlock()
	if n != sourceKeyCaseCacheMax {
		t.Fatalf("容量应保持 %d，实际 %d", sourceKeyCaseCacheMax, n)
	}
	if !hasK0 {
		t.Fatal("刚访问过的 k0 不应被淘汰")
	}
	if hasK1 {
		t.Fatal("最久未使用的 k1 应被淘汰")
	}
	if !hasFresh {
		t.Fatal("新项 fresh 应写入缓存")
	}
}

func TestSourceDirCaseInsensitiveExpiresAndBoundsCache(t *testing.T) {
	resetSourceKeyCaseCacheForTest(t)
	calls := 0
	sourceKeyCaseProbe = func(string) bool { calls++; return false }
	old := time.Now().Add(-2 * sourceKeyCaseCacheTTL)
	sourceKeyCaseMu.Lock()
	sourceKeyCaseCache["expired"] = sourceKeyCaseEntry{at: old}
	sourceKeyCaseMu.Unlock()
	if sourceDirCaseInsensitive("expired") {
		t.Fatal("过期项应重新探测")
	}
	if calls != 1 {
		t.Fatalf("过期后应探测一次，实际 %d", calls)
	}
	// 填满未过期缓存后再加入新目录：清理过期项后仍超限时只能重建，不能无限增长。
	sourceKeyCaseMu.Lock()
	sourceKeyCaseCache = map[string]sourceKeyCaseEntry{}
	for i := 0; i < sourceKeyCaseCacheMax; i++ {
		sourceKeyCaseCache[filepath.Join("d", "k"+strconv.Itoa(i))] = sourceKeyCaseEntry{at: time.Now()}
	}
	sourceKeyCaseCache[filepath.Join("d", "extra")] = sourceKeyCaseEntry{at: old}
	sourceKeyCaseMu.Unlock()
	_ = sourceDirCaseInsensitive("fresh")
	sourceKeyCaseMu.Lock()
	n := len(sourceKeyCaseCache)
	_, hasExpired := sourceKeyCaseCache[filepath.Join("d", "extra")]
	_, hasFresh := sourceKeyCaseCache["fresh"]
	sourceKeyCaseMu.Unlock()
	if n > sourceKeyCaseCacheMax || hasExpired || !hasFresh {
		t.Fatalf("缓存应清理过期项并保持有界：len=%d expired=%v fresh=%v", n, hasExpired, hasFresh)
	}
}

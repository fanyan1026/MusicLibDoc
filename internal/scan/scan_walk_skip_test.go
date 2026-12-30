package scan

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// walkWithBlocked 模拟某些子目录读不了：用带 err 的方式回调一次，
// 再返回 SkipDir 阻止深入。模拟真实 filepath.Walk 读目录失败的行为。
func walkWithBlocked(blocked map[string]bool) func(string, filepath.WalkFunc) error {
	return func(root string, fn filepath.WalkFunc) error {
		return filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
			if err != nil {
				return fn(p, info, err)
			}
			if info.IsDir() && blockedDir(blocked, p) {
				r := fn(p, info, errors.New("open "+p+": permission denied"))
				if r != nil {
					return r
				}
				return filepath.SkipDir
			}
			return fn(p, info, nil)
		})
	}
}

// blockedDir 判断目录是否在屏蔽名单里。Windows 的 TEMP 可能是 8.3 短名
// （RUNNER~1），而扫描拿到的是解析后的长名，字符串比不上时按文件身份比较。
func blockedDir(blocked map[string]bool, p string) bool {
	if blocked[filepath.Clean(p)] {
		return true
	}
	pi, err := os.Stat(p)
	if err != nil {
		return false
	}
	for b := range blocked {
		bi, err := os.Stat(b)
		if err == nil && os.SameFile(pi, bi) {
			return true
		}
	}
	return false
}

// 隐藏目录无条件跳过：即使 skip_hidden=false 也不进入、不报错。
func TestIterFilesSkipsHiddenDirUnconditionally(t *testing.T) {
	root := t.TempDir()
	hidden := filepath.Join(root, ".acltest")
	if err := os.MkdirAll(hidden, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hidden, "hidden.flac"), []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "song.flac"), []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}

	files, skipped, err := iterFiles(root, false, map[string]bool{}, nil)
	if err != nil {
		t.Fatalf("隐藏目录不应导致遍历失败: %v", err)
	}
	if len(skipped) != 0 {
		t.Fatalf("隐藏目录应被静默跳过，不应计入 skipped: %v", skipped)
	}
	for _, f := range files {
		if f == filepath.Join(hidden, "hidden.flac") {
			t.Fatal("隐藏目录里的文件不应被扫描")
		}
	}
	found := false
	for _, f := range files {
		if f == filepath.Join(root, "song.flac") {
			found = true
		}
	}
	if !found {
		t.Fatal("正常文件应被扫描")
	}
}

// 单个子目录读不了：不判 BadRoots，其余曲目照常扫描。
func TestScanSubdirDeniedDoesNotBlockWholeLibrary(t *testing.T) {
	wireScanHooks(t)
	root := t.TempDir()
	blocked := filepath.Join(root, "blocked")
	if err := os.MkdirAll(blocked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blocked, "bad.flac"), []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}
	ok := filepath.Join(root, "ok")
	if err := os.MkdirAll(ok, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ok, "good.flac"), []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}

	oldWalk := WalkFiles
	WalkFiles = walkWithBlocked(map[string]bool{filepath.Clean(blocked): true})
	defer func() { WalkFiles = oldWalk }()

	res := ScanLibraryIn(Config{}, nil, true, []string{root}, nil, nil)
	if len(res.BadRoots) != 0 {
		t.Fatalf("单个子目录不可读不应判 BadRoots: %v", res.BadRoots)
	}
	if len(res.Tracks) != 1 {
		t.Fatalf("其余曲目应照常扫描，期望 1 首，实际 %d", len(res.Tracks))
	}
	if got := res.Stats["skipped"]; got != 1 {
		t.Fatalf("skipped 计数期望 1，实际 %v", got)
	}
	if !res.Incomplete {
		t.Fatal("有子目录读取失败被跳过时，扫描结果必须标记为不完整")
	}
}

// 不可访问目录涉及旧曲库比例再高也不拦截：直接跳过 + 日志列出路径。
func TestScanSubdirDeniedNeverBlocksAndLogsPath(t *testing.T) {
	wireScanHooks(t)
	root := t.TempDir()
	blocked := filepath.Join(root, "blocked")
	if err := os.MkdirAll(blocked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blocked, "a.flac"), []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}
	ok := filepath.Join(root, "ok")
	if err := os.MkdirAll(ok, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ok, "keep.flac"), []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}

	// 收集日志：不可访问的目录必须被列出来。
	var logs []string
	oldLog := logFallback
	logFallback = func(level, msg string) { logs = append(logs, msg) }
	defer func() { logFallback = oldLog }()

	// 旧曲库 10 首，其中 3 首在不可访问目录下 → 30%，也不应拦。
	prevTracks := map[string]any{}
	for i := 0; i < 10; i++ {
		p := filepath.Join(ok, "old"+string(rune('a'+i))+".flac")
		if i < 3 {
			p = filepath.Join(blocked, "gone"+string(rune('a'+i))+".flac")
		}
		prevTracks[string(rune('k'+i))] = map[string]any{"path": p}
	}
	prev := map[string]any{"tracks": prevTracks}

	oldWalk := WalkFiles
	WalkFiles = walkWithBlocked(map[string]bool{filepath.Clean(blocked): true})
	defer func() { WalkFiles = oldWalk }()

	res := ScanLibraryIn(Config{}, prevLib(prev), true, []string{root}, nil, nil)
	if len(res.BadRoots) != 0 {
		t.Fatalf("子目录不可访问不应判 BadRoots 拦截（即使涉及旧曲库 30%%）: %v", res.BadRoots)
	}
	// 正常曲目仍照常扫描（blocked 里只是旧曲库记录，本次实际文件只有 keep）。
	if len(res.Tracks) != 1 {
		t.Fatalf("其余曲目应照常扫描，期望 1 首，实际 %d", len(res.Tracks))
	}
	// 日志里写的是扫描实际走过的路径：Windows 上短名会展开成长名，两种写法都算命中。
	blockedForms := []string{filepath.Clean(blocked)}
	if long, err := filepath.EvalSymlinks(blocked); err == nil {
		blockedForms = append(blockedForms, long)
	}
	logged := false
	for _, line := range logs {
		for _, form := range blockedForms {
			if strings.Contains(line, form) {
				logged = true
			}
		}
	}
	if !logged {
		t.Fatalf("日志应列出不可访问的目录 %s，实际日志：%v", blocked, logs)
	}
	if got := res.Stats["skipped"]; got != 1 {
		t.Fatalf("skipped 计数期望 1，实际 %v", got)
	}
}

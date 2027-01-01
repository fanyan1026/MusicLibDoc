package scan

// 目录软链/授权软链不能绕过隐藏目录与 exclude_dirs：判定必须落到解析后的
// 真实目标路径，而不是只看链接自身的名字；显式配置的根自身仍豁免。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestIterFilesSkipsSymlinkToHiddenTarget(t *testing.T) {
	root := t.TempDir()
	hidden := filepath.Join(root, ".hidden")
	if err := os.MkdirAll(filepath.Join(hidden, "album"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hidden, "album", "song.flac"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "normal-name")
	symlinkDirOrSkip(t, hidden, link)

	files, skipped, err := iterFiles(root, true, nil, nil)
	if err != nil {
		t.Fatalf("遍历失败：%v", err)
	}
	if len(files) != 0 {
		t.Fatalf("正常名字软链指向隐藏目录必须跳过，实际 %v", files)
	}
	if len(skipped) != 1 || filepath.Clean(skipped[0].path) != filepath.Clean(link) || !skipped[0].benign || !strings.Contains(skipped[0].err, "hidden or excluded") {
		t.Fatalf("应把这条软链按 benign 跳过记录：%+v", skipped)
	}
}

func TestIterFilesSkipsSymlinkToExcludedTarget(t *testing.T) {
	root := t.TempDir()
	excluded := filepath.Join(root, "excluded")
	if err := os.MkdirAll(excluded, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(excluded, "song.flac"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "alias")
	symlinkDirOrSkip(t, excluded, link)

	files, skipped, err := iterFiles(root, true, map[string]bool{"excluded": true}, nil)
	if err != nil {
		t.Fatalf("遍历失败：%v", err)
	}
	if len(files) != 0 {
		t.Fatalf("软链指向 exclude_dirs 目录必须跳过，实际 %v", files)
	}
	if len(skipped) != 1 || filepath.Clean(skipped[0].path) != filepath.Clean(link) || !skipped[0].benign {
		t.Fatalf("应记录跳过这条软链：%+v", skipped)
	}
}

func TestIterFilesSkipsAuthorizedExternalSymlinkToHiddenTarget(t *testing.T) {
	root := t.TempDir()
	pool := t.TempDir()
	hidden := filepath.Join(pool, ".hidden", "album")
	if err := os.MkdirAll(hidden, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hidden, "song.flac"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "album-link")
	symlinkDirOrSkip(t, filepath.Join(pool, ".hidden"), link)
	store.SetAllowedSymlinkTargetsForTest([]string{pool})
	t.Cleanup(func() { store.SetAllowedSymlinkTargetsForTest(nil) })

	files, skipped, err := iterFiles(root, true, nil, nil)
	if err != nil {
		t.Fatalf("遍历失败：%v", err)
	}
	if len(files) != 0 {
		t.Fatalf("allowed_symlink_dirs 只决定能否越出音乐根，不能绕过隐藏目录：%v", files)
	}
	if len(skipped) != 1 || filepath.Clean(skipped[0].path) != filepath.Clean(link) || !skipped[0].benign {
		t.Fatalf("授权软链指向隐藏目录应 benign 跳过：%+v", skipped)
	}
}

func TestIterFilesSkipsAuthorizedExternalSymlinkToExcludedTarget(t *testing.T) {
	root := t.TempDir()
	pool := t.TempDir()
	target := filepath.Join(pool, "excluded")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "song.flac"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "album-link")
	symlinkDirOrSkip(t, target, link)
	store.SetAllowedSymlinkTargetsForTest([]string{pool})
	t.Cleanup(func() { store.SetAllowedSymlinkTargetsForTest(nil) })

	files, skipped, err := iterFiles(root, true, map[string]bool{"excluded": true}, nil)
	if err != nil {
		t.Fatalf("遍历失败：%v", err)
	}
	if len(files) != 0 {
		t.Fatalf("allowed_symlink_dirs 不能绕过 exclude_dirs：%v", files)
	}
	if len(skipped) != 1 || !skipped[0].benign {
		t.Fatalf("授权软链指向排除目录应 benign 跳过：%+v", skipped)
	}
}

func TestIterFilesExplicitHiddenRootStillScanned(t *testing.T) {
	root := filepath.Join(t.TempDir(), ".music-root")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "song.flac"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	files, skipped, err := iterFiles(root, true, nil, nil)
	if err != nil {
		t.Fatalf("遍历失败：%v", err)
	}
	if len(files) != 1 || len(skipped) != 0 {
		t.Fatalf("显式配置的隐藏根自身必须豁免：files=%v skipped=%+v", files, skipped)
	}
}

func TestPathBlockedByScanRules(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "music")
	hidden := filepath.Join(root, ".hidden")
	excluded := filepath.Join(root, "skip")
	for _, d := range []string{hidden, excluded} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	alias := filepath.Join(root, "alias")
	symlinkDirOrSkip(t, hidden, alias)
	cfg := Config{MusicDirs: []string{root}, ExcludeDirs: []string{"skip"}}

	if PathBlockedByScanRules(cfg, root, nil) {
		t.Fatal("显式配置根自身应豁免")
	}
	if !PathBlockedByScanRules(cfg, hidden, nil) || !PathBlockedByScanRules(cfg, filepath.Join(hidden, "x"), nil) {
		t.Fatal("隐藏目录及其子目录必须被拦截")
	}
	if !PathBlockedByScanRules(cfg, excluded, nil) || !PathBlockedByScanRules(cfg, filepath.Join(excluded, "x"), nil) {
		t.Fatal("排除目录及其子目录必须被拦截")
	}
	if !PathBlockedByScanRules(cfg, alias, nil) {
		t.Fatal("指向隐藏目录的软链必须按真实目标拦截")
	}
	if PathBlockedByScanRules(cfg, filepath.Join(root, "album"), nil) {
		t.Fatal("普通子目录不应被拦截")
	}

	// 父根和隐藏子根同时配置时，以最外层父根为基准检查，隐藏组件仍被拦截。
	both := Config{MusicDirs: []string{root, hidden}}
	if !PathBlockedByScanRules(both, filepath.Join(hidden, "x"), nil) {
		t.Fatal("父根扫描视角下隐藏子根仍应被拦截")
	}
	// 只配置隐藏根自身：根自身豁免，普通子目录可扫。
	onlyHidden := Config{MusicDirs: []string{hidden}}
	if PathBlockedByScanRules(onlyHidden, hidden, nil) || PathBlockedByScanRules(onlyHidden, filepath.Join(hidden, "x"), nil) {
		t.Fatal("显式配置的隐藏根自身及其普通子目录应豁免隐藏检查")
	}
}

func TestPathBlockedByScanRulesSymlinkRootWithMissingDescendants(t *testing.T) {
	base := t.TempDir()
	realRoot := filepath.Join(base, "real-music")
	if err := os.MkdirAll(filepath.Join(realRoot, ".hidden"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(realRoot, "skip"), 0o755); err != nil {
		t.Fatal(err)
	}
	linkRoot := filepath.Join(base, "music-link")
	symlinkDirOrSkip(t, realRoot, linkRoot)

	cfg := Config{MusicDirs: []string{linkRoot}, ExcludeDirs: []string{"skip"}}
	if PathBlockedByScanRules(cfg, linkRoot, nil) {
		t.Fatal("软链音乐根自身应豁免")
	}
	if !PathBlockedByScanRules(cfg, filepath.Join(linkRoot, ".hidden", "new-album"), nil) {
		t.Fatal("经软链根访问尚未创建的隐藏子目录必须拦截")
	}
	if !PathBlockedByScanRules(cfg, filepath.Join(linkRoot, "skip", "new-album"), nil) {
		t.Fatal("经软链根访问尚未创建的排除子目录必须拦截")
	}
	if PathBlockedByScanRules(cfg, filepath.Join(linkRoot, "new-album"), nil) {
		t.Fatal("软链根下尚未创建的普通子目录不应被拦截")
	}
}

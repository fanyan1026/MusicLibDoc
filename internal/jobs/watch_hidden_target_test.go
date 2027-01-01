package jobs

// 监听根归一与监听树订阅必须复用扫描的隐藏/排除目录规则：正常名字的软链
// 指向 .hidden 或 exclude_dirs 目录时，不能因为链接自身名字合规就成为新的
// watch 根或订阅目标；显式配置的根自身仍豁免。

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

func TestNormalizeWatchRootsSkipsHiddenAndExcludedTargets(t *testing.T) {
	initJobsTestData(t)
	root := t.TempDir()
	hidden := filepath.Join(root, ".hidden")
	excluded := filepath.Join(root, "skip")
	for _, d := range []string{hidden, excluded} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	aliasHidden := filepath.Join(root, "alias-hidden")
	aliasExcluded := filepath.Join(root, "alias-excluded")
	symlinkDirOrSkip(t, hidden, aliasHidden)
	symlinkDirOrSkip(t, excluded, aliasExcluded)
	cfg := map[string]any{
		"music_dirs":   []interface{}{root},
		"exclude_dirs": []interface{}{"skip"},
	}

	got := normalizeWatchRoots(cfg, []string{
		hidden,
		filepath.Join(hidden, "album"),
		excluded,
		filepath.Join(excluded, "album"),
		aliasHidden,
		aliasExcluded,
	})
	if len(got) != 0 {
		t.Fatalf("隐藏/排除目录及指向它们的软链都不能成为 watch 根：%v", got)
	}
	// 显式配置根自身仍保留（即使名字以点开头/命中排除名）。
	explicitHidden := map[string]any{
		"music_dirs":   []interface{}{hidden},
		"exclude_dirs": []interface{}{},
	}
	if got := normalizeWatchRoots(explicitHidden, []string{hidden}); len(got) != 1 || filepath.Clean(got[0]) != filepath.Clean(hidden) {
		t.Fatalf("显式配置的隐藏根自身应豁免：%v", got)
	}
}

func TestWatchRuleConfigBlocksSymlinkTargets(t *testing.T) {
	root := t.TempDir()
	hidden := filepath.Join(root, ".hidden")
	excluded := filepath.Join(root, "skip")
	for _, d := range []string{hidden, excluded} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	aliasHidden := filepath.Join(root, "alias-hidden")
	aliasExcluded := filepath.Join(root, "alias-excluded")
	symlinkDirOrSkip(t, hidden, aliasHidden)
	symlinkDirOrSkip(t, excluded, aliasExcluded)
	ruleCfg := watchRuleConfig([]string{root}, map[string]bool{"skip": true})

	if !scan.PathBlockedByScanRules(ruleCfg, aliasHidden, nil) {
		t.Fatal("watch 订阅规则必须拦截指向隐藏目录的软链")
	}
	if !scan.PathBlockedByScanRules(ruleCfg, aliasExcluded, nil) {
		t.Fatal("watch 订阅规则必须拦截指向排除目录的软链")
	}
	if scan.PathBlockedByScanRules(ruleCfg, filepath.Join(root, "album"), nil) {
		t.Fatal("普通目录不应被拦截")
	}
}

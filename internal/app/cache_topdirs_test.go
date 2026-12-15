package app

// 服务层补测：库根第一层目录候选（TopDirs）与投影缓存失效。
// TopDirs 直接读 store.LoadConfig，所以这里把数据目录指到临时目录再落一份配置，
// 不依赖真实曲库；目录用 t.TempDir 造，排除项与不可读根都各来一份。

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// waitProbeIdle 等后台「新增目录写权限探测」收敛：探针文件是在音乐目录里
// 建了再删，不等它跑完就结束用例，t.TempDir 的 RemoveAll 会偶发报
// "directory is not empty"（全量并发跑时最容易撞上）。
func waitProbeIdle(t *testing.T) {
	t.Helper()
	t.Cleanup(func() { store.WaitDirCheckIdle(2 * time.Second) })
}

func useTempConfig(t *testing.T, cfg core.Obj) {
	t.Helper()
	if cfg == nil {
		dir := t.TempDir()
		t.Setenv(envkeys.TrimPkgVar, filepath.Join(dir, "data"))
		store.InitPathsForTest()
		waitProbeIdle(t)
		return
	}
	dir := t.TempDir()
	t.Setenv(envkeys.TrimPkgVar, filepath.Join(dir, "data"))
	store.InitPathsForTest()
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("写临时配置失败：%v", err)
	}
	waitProbeIdle(t)
}

func mkDirs(t *testing.T, parent string, names ...string) {
	t.Helper()
	for _, n := range names {
		if err := os.MkdirAll(filepath.Join(parent, n), 0o755); err != nil {
			t.Fatalf("造目录 %s 失败：%v", n, err)
		}
	}
}

func TestTopDirsListsDedupSortedAndExcluded(t *testing.T) {
	base := t.TempDir()
	rootA := filepath.Join(base, "a")
	rootB := filepath.Join(base, "b")
	mkDirs(t, rootA, "中文", "A", ".hidden", "skipme")
	mkDirs(t, rootB, "中文", "1")
	// 一个不存在的根：读不到就应该只体现在 roots 里、不 panic
	missing := filepath.Join(base, "gone")

	useTempConfig(t, core.Obj{
		"music_dirs":   []string{rootA, rootB, missing},
		"exclude_dirs": []string{"skipme"},
		"organize":     core.Obj{"root": ""},
	})

	names, roots := New().TopDirs()
	want := []string{"1", "A", "中文"}
	if len(names) != len(want) {
		t.Fatalf("候选目录数量不对：%v（想要 %v）", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("候选目录第 %d 个是 %q，想要 %q（全量：%v）", i, names[i], want[i], names)
		}
	}
	for _, n := range []string{".hidden", "skipme"} {
		for _, got := range names {
			if got == n {
				t.Fatalf("不该出现在候选里：%q", n)
			}
		}
	}
	if len(roots) != 2 || roots[0] != rootA || roots[1] != rootB {
		t.Fatalf("可用根应是两个真实目录：%v", roots)
	}
}

func TestTopDirsIncludesOrganizeRootWhenSet(t *testing.T) {
	base := t.TempDir()
	orgRoot := filepath.Join(base, "org")
	mkDirs(t, orgRoot, "整理区")

	useTempConfig(t, core.Obj{
		"organize": core.Obj{"root": "  " + orgRoot + "  "},
	})
	names, roots := New().TopDirs()
	if len(roots) != 1 || roots[0] != orgRoot {
		t.Fatalf("整理根应去空白后进 roots：%v", roots)
	}
	if len(names) != 1 || names[0] != "整理区" {
		t.Fatalf("整理根下的目录没被列出来：%v", names)
	}
}

// 投影缓存：同版本同参数命中同一份对象；失效后必须重算。
func TestLibrarySnapshotCacheHitAndInvalidate(t *testing.T) {
	withLibrary(t, fixtureLibrary())
	s := New()

	first := s.LibrarySnapshot(false, true)
	again := s.LibrarySnapshot(false, true)
	if mapPtr(first) != mapPtr(again) {
		t.Fatalf("同参数应命中缓存、返回同一份对象")
	}
	// viewer 参数不同就不能复用
	other := s.LibrarySnapshot(true, false)
	if mapPtr(other) == mapPtr(first) {
		t.Fatalf("不同投影参数不该复用同一份缓存")
	}
	s.InvalidateLibrary()
	after := s.LibrarySnapshot(false, true)
	if mapPtr(after) == mapPtr(first) {
		t.Fatalf("InvalidateLibrary 之后应重新投影")
	}
}

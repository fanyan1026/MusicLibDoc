package scan

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCanonicalRootsUsesConfiguredAlias(t *testing.T) {
	base := t.TempDir()
	realRoot := filepath.Join(base, "pool", "music")
	if err := os.MkdirAll(realRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "music-link")
	if err := os.Symlink(realRoot, link); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	cfg := testScanConfig(map[string]any{"music_dirs": []interface{}{realRoot, link}})
	got := CanonicalRoots(cfg, []string{link, realRoot})
	if len(got) != 1 || got[0] != realRoot {
		t.Fatalf("同一真实根的多个别名应映射到配置第一个逻辑根 %q，得到 %v", realRoot, got)
	}
}

func TestCanonicalRootsCompactsNestedConfiguredRoots(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "album")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	// 故意把子根放在配置前面：父根仍应覆盖子根，不能因为配置顺序漏掉去重。
	cfg := testScanConfig(map[string]any{"music_dirs": []interface{}{sub, root}})
	got := CanonicalRoots(cfg, []string{sub, root})
	if len(got) != 1 || got[0] != root {
		t.Fatalf("父根应覆盖子根，得到 %v", got)
	}
}

func TestCanonicalRootsResolvesSymlinkedParent(t *testing.T) {
	base := t.TempDir()
	realRoot := filepath.Join(base, "pool", "music")
	realSub := filepath.Join(realRoot, "album")
	if err := os.MkdirAll(realSub, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "music-link")
	if err := os.Symlink(realRoot, link); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	cfg := testScanConfig(map[string]any{"music_dirs": []interface{}{realRoot}})
	got := CanonicalRoots(cfg, []string{filepath.Join(link, "album")})
	want := filepath.Join(realRoot, "album")
	if len(got) != 1 || got[0] != want {
		t.Fatalf("父目录软链应解析为 %q，得到 %v", want, got)
	}
}

// 父根虽然物理上包含子根，但父扫描会因为 exclude_dirs 跳过子目录时，
// 用户显式配置的子根不能被静默压缩掉。
func TestCanonicalRootsKeepsExcludedConfiguredChild(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "excluded")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := testScanConfig(map[string]any{
		"music_dirs":   []interface{}{root, sub},
		"exclude_dirs": []interface{}{"excluded"},
	})
	got := CanonicalRoots(cfg, []string{root, sub})
	if len(got) != 2 {
		t.Fatalf("被排除的显式子根应保留，得到 %v", got)
	}
	if got[0] != root || got[1] != sub {
		t.Fatalf("根顺序应为 %v，得到 %v", []string{root, sub}, got)
	}
}

// 子根指向普通文件时不是有效目录，不能因为父根存在就从结果里消失；
// 保留下来让 scanLibraryIn 把它记入 BadRoots。
func TestCanonicalRootsKeepsFileRootAsBadRoot(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "cover.jpg")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := testScanConfig(map[string]any{"music_dirs": []interface{}{root, file}})
	got := CanonicalRoots(cfg, []string{root, file})
	if len(got) != 2 {
		t.Fatalf("文件根应保留下来交给坏根预检，得到 %v", got)
	}
	if got[0] != root || got[1] != file {
		t.Fatalf("根顺序应为 %v，得到 %v", []string{root, file}, got)
	}
}

// 被 exclude_dirs 排除后单独配置的子根指向的是另一批文件，不是软链别名；
// 否则它下面的旧记录会被错误地映射到父根下同名的另一个文件上。
func TestSameFileAliasesIgnoresConfiguredChild(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "skipme")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := testScanConfig(map[string]any{
		"music_dirs":   []interface{}{root, child},
		"exclude_dirs": []interface{}{"skipme"},
	})
	if got := sameFileAliases(cfg, root); len(got) != 0 {
		t.Fatalf("普通子根不是软链别名，得到 %v", got)
	}
}

func TestAliasRootsMapsConfiguredAliasSubpath(t *testing.T) {
	base := t.TempDir()
	realRoot := filepath.Join(base, "pool", "music")
	album := filepath.Join(realRoot, "album")
	if err := os.MkdirAll(album, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "music-link")
	if err := os.Symlink(realRoot, link); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	cfg := testScanConfig(map[string]any{"music_dirs": []interface{}{realRoot, link}})
	got := AliasRoots(cfg, []string{album})
	want := map[string]bool{
		album:                        true,
		filepath.Join(link, "album"): true,
	}
	if len(got) != len(want) {
		t.Fatalf("删除别名范围应包含 %v，得到 %v", want, got)
	}
	for _, p := range got {
		if !want[filepath.Clean(p)] {
			t.Fatalf("出现意外删除根 %q，全部结果 %v", p, got)
		}
	}
}

// 父扫描会因 exclude_dirs 跳过子根时，子根不能进入父根的别名删除范围，
// 否则用户显式排除的目录会被 watch 增量误删旧记录。
func TestAliasRootsSkipsExcludedConfiguredChild(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "skipme")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := testScanConfig(map[string]any{
		"music_dirs":   []interface{}{root, child},
		"exclude_dirs": []interface{}{"skipme"},
	})
	aliases := AliasRoots(cfg, []string{root})
	for _, a := range aliases {
		if filepath.Clean(a) == child {
			t.Fatalf("被排除的子根不应进入父根别名范围: %v", aliases)
		}
	}
}

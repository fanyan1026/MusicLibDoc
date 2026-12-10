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
	cfg := Obj{"music_dirs": []interface{}{realRoot, link}}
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
	cfg := Obj{"music_dirs": []interface{}{sub, root}}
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
	cfg := Obj{"music_dirs": []interface{}{realRoot}}
	got := CanonicalRoots(cfg, []string{filepath.Join(link, "album")})
	want := filepath.Join(realRoot, "album")
	if len(got) != 1 || got[0] != want {
		t.Fatalf("父目录软链应解析为 %q，得到 %v", want, got)
	}
}

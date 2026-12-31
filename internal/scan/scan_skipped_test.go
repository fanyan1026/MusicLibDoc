package scan

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUnderSkipped(t *testing.T) {
	skipped := []string{"/music/broken", `/music/other/readonly`}
	cases := []struct {
		path string
		want bool
	}{
		{"/music/broken/01.flac", true},
		{"/music/broken/sub/01.flac", true},
		{"/music/broken", true},
		{"/music/broken2/01.flac", false},
		{"/music/ok/01.flac", false},
		{"", false},
	}
	for _, c := range cases {
		if got := UnderSkipped(c.path, skipped); got != c.want {
			t.Errorf("UnderSkipped(%q)=%v want %v", c.path, got, c.want)
		}
	}
}

// 音乐根是软链时，遍历真实目录后必须把路径映射回配置里的逻辑根，
// 否则曲目 ID 全部变化，旧记录（含人工标记）会被当成另一批曲目。
func TestRemapPathsKeepsLogicalRoot(t *testing.T) {
	realRoot := filepath.Join("pool", "real")
	logical := filepath.Join("mnt", "music")
	paths := []string{filepath.Join(realRoot, "a", "01.flac"), filepath.Join("elsewhere", "x.flac")}
	out := remapPaths(paths, realRoot, logical)
	if out[0] != filepath.Join(logical, "a", "01.flac") {
		t.Fatalf("应映射回逻辑根，得到 %s", out[0])
	}
	if out[1] != paths[1] {
		t.Fatalf("不在真实根下的路径应原样保留，得到 %s", out[1])
	}
	// "..foo.flac" 只是以两个点开头的普通文件名，仍应映射回逻辑根。
	dotFile := filepath.Join(realRoot, "..foo.flac")
	got := remapPaths([]string{dotFile}, realRoot, logical)
	if got[0] != filepath.Join(logical, "..foo.flac") {
		t.Fatalf("以 .. 开头的文件名不应被当成越界：%s", got[0])
	}
	if sk := remapSkipped([]skippedDir{{path: filepath.Join(realRoot, "..bar")}}, realRoot, logical); sk[0].path != filepath.Join(logical, "..bar") {
		t.Fatalf("跳过目录以 .. 开头也不应被当成越界：%s", sk[0].path)
	}
}

// 软链根能被扫到：本机不允许建软链时跳过（Windows 未开开发者模式）。
func TestScanSymlinkRootFindsFiles(t *testing.T) {
	real := t.TempDir()
	if err := os.WriteFile(filepath.Join(real, "a.lrc"), []byte("[00:01]x"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkParent := t.TempDir()
	link := filepath.Join(linkParent, "music-link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	cfg := Config{}
	res := ScanLibraryIn(cfg, nil, true, []string{link}, nil, nil)
	if len(res.BadRoots) != 0 {
		t.Fatalf("软链根不应被判为不可访问：%v", res.BadRoots)
	}
	// 只有一个 .lrc、没有音频：用在 Orphans 里出现来证明树被遍历到了。
	if len(res.Orphans) != 1 {
		t.Fatalf("软链根下的文件应被枚举到，实际 orphans=%v", res.Orphans)
	}
	// 枚举出的路径必须仍是逻辑根下的路径。
	if filepath.Dir(res.Orphans[0]) != link {
		t.Fatalf("应使用逻辑根路径，得到 %s", res.Orphans[0])
	}
}

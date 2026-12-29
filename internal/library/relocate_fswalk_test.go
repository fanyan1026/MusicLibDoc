package library

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 迁移到 fswalk 后的行为夹具：根目录可为软链并回写逻辑前缀，嵌套软链文件/
// 目录跳过，普通音频文件仍被索引。
func TestBuildAudioIndexFswalkSymlinkBoundary(t *testing.T) {
	base := t.TempDir()
	realRoot := filepath.Join(base, "real")
	album := filepath.Join(realRoot, "album")
	writeRelocateFile(t, filepath.Join(album, "keep.mp3"), "ID3")
	writeRelocateFile(t, filepath.Join(album, "notes.txt"), "x")

	outsideDir := filepath.Join(base, "outside")
	writeRelocateFile(t, filepath.Join(outsideDir, "secret.flac"), "fLaC")
	outsideFile := filepath.Join(outsideDir, "secret.mp3")
	if err := os.WriteFile(outsideFile, []byte("ID3"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideFile, filepath.Join(album, "link.mp3")); err != nil {
		t.Skipf("当前系统不允许创建软链文件: %v", err)
	}
	if err := os.Symlink(outsideDir, filepath.Join(album, "linkdir")); err != nil {
		t.Skipf("当前系统不允许创建目录软链: %v", err)
	}
	logicalRoot := filepath.Join(base, "music-link")
	if err := os.Symlink(realRoot, logicalRoot); err != nil {
		t.Skipf("当前系统不允许创建软链目录: %v", err)
	}

	idx := NewRelocator().buildIndex([]string{logicalRoot})
	keep := idx["keep.mp3"]
	wantKeep := filepath.Join(logicalRoot, "album", "keep.mp3")
	if len(keep) != 1 || keep[0] != wantKeep {
		t.Fatalf("根目录软链应保留逻辑前缀：got=%v want=[%s]", keep, wantKeep)
	}
	for key, hits := range idx {
		for _, p := range hits {
			if strings.Contains(p, "secret") || strings.HasSuffix(p, "link.mp3") ||
				strings.Contains(p, "linkdir") || strings.HasSuffix(p, ".txt") {
				t.Fatalf("索引不应收录越界/非音频条目：key=%q path=%q", key, p)
			}
		}
	}
}

package organize

// 撤销入库时，专辑级封面必须留在原地：它整张专辑共用，搬回待整理目录等于
// 把唯一一份封面拿走，其余曲目集体失去封面。名单漏掉一个常见文件名就会发生。

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsAlbumCoverNameCoversCommonAliases(t *testing.T) {
	for _, name := range []string{
		"cover.jpg", "folder.png", "albumart.jpg", "albumart.png", "cover.bmp",
		"front.bmp", "封面.jpg", "某某专辑 - cover.jpg", "Album Art.jpg",
	} {
		if !IsAlbumCoverName(name) {
			t.Errorf("%q 应被识别为专辑级封面", name)
		}
	}
	// 歌词/曲目文件不是封面
	for _, name := range []string{"a.lrc", "track.flac", "notes.txt", "cover.txt"} {
		if IsAlbumCoverName(name) {
			t.Errorf("%q 不该被当成封面", name)
		}
	}
}

func TestRevertSidecarsKeepsAlbumCover(t *testing.T) {
	src := t.TempDir() // 待整理目录（撤销的落点）
	out := t.TempDir() // 整理目录
	cover := filepath.Join(out, "封面.jpg")
	if err := os.WriteFile(cover, []byte("img"), 0o644); err != nil {
		t.Fatal(err)
	}
	lrc := filepath.Join(out, "a.lrc")
	if err := os.WriteFile(lrc, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	moved, kept, shared, leftover := RevertSidecars([]string{cover, lrc}, src)
	if len(leftover) != 0 {
		t.Fatalf("不应有源残留，实际 %v", leftover)
	}
	if len(shared) != 1 || !IsAlbumCoverName(filepath.Base(shared[0])) {
		t.Fatalf("封面应被留在原地（shared），实际 shared=%v kept=%v moved=%v", shared, kept, moved)
	}
	if _, err := os.Stat(cover); err != nil {
		t.Fatalf("封面不该被搬走：%v", err)
	}
	if len(moved) != 1 || filepath.Base(moved[0]) != "a.lrc" {
		t.Fatalf("歌词应被搬回待整理目录，实际 %v", moved)
	}
}

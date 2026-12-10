package organize

import (
	"os"
	"path/filepath"
	"testing"
)

// 待整理目录本身是软链时，预览必须跟随到真实目录取文件；但返回给上层的
// 路径仍要使用用户配置的逻辑前缀，否则后续 insideDir/落位会把文件判成库外。
func TestCollectAudioFollowsSymlinkRootAndKeepsLogicalPath(t *testing.T) {
	base := t.TempDir()
	realRoot := filepath.Join(base, "pool", "inbox")
	album := filepath.Join(realRoot, "album")
	if err := os.MkdirAll(album, 0o755); err != nil {
		t.Fatal(err)
	}
	audio := filepath.Join(album, "01.flac")
	if err := os.WriteFile(audio, []byte("flac"), 0o644); err != nil {
		t.Fatal(err)
	}
	logical := filepath.Join(base, "inbox-link")
	if err := os.Symlink(realRoot, logical); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}

	files, err := collectAudio(logical)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(logical, "album", "01.flac")
	if len(files) != 1 || files[0] != want {
		t.Fatalf("软链根应返回逻辑路径 %s，实际 %v", want, files)
	}
}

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

// 待整理目录内嵌套的软链文件/目录必须跳过：只允许根目录本身是软链，
// 否则预览会读取目录外文件，改标签还会沿 EvalSymlinks 写穿到目标文件。
func TestCollectAudioSkipsNestedSymlinks(t *testing.T) {
	base := t.TempDir()
	inbox := filepath.Join(base, "inbox")
	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	okFile := filepath.Join(inbox, "ok.flac")
	outsideFile := filepath.Join(outside, "secret.flac")
	outsideDirFile := filepath.Join(outside, "dir.flac")
	for _, p := range []string{okFile, outsideFile, outsideDirFile} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outsideFile, filepath.Join(inbox, "link.flac")); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(inbox, "linkdir")); err != nil {
		t.Skipf("当前系统不允许创建目录软链: %v", err)
	}

	files, err := collectAudio(inbox)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0] != okFile {
		t.Fatalf("嵌套软链应被跳过，只返回 %s，实际 %v", okFile, files)
	}
}

package organize

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// 迁移到 fswalk 后的行为夹具：只收录普通音频文件，跳过隐藏项、系统目录、
// 写入事务残留、非音频文件，并继续递归子目录。
func TestCollectAudioFswalkFiltersAndRecurses(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{filepath.Join(root, "album", "disc1"), filepath.Join(root, ".hidden"), filepath.Join(root, "@eaDir")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	filesToWrite := []string{
		filepath.Join(root, "album", "keep.flac"),
		filepath.Join(root, "album", "disc1", "deep.MP3"),
		filepath.Join(root, "album", "notes.txt"),
		filepath.Join(root, "album", ".hidden.flac"),
		filepath.Join(root, "album", ".half.mldtmp.mp3"),
		filepath.Join(root, ".hidden", "secret.flac"),
		filepath.Join(root, "@eaDir", "thumb.flac"),
	}
	for _, p := range filesToWrite {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	files, err := collectAudio(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		filepath.Join(root, "album", "disc1", "deep.MP3"),
		filepath.Join(root, "album", "keep.flac"),
	}
	if !reflect.DeepEqual(files, want) {
		t.Fatalf("fswalk 收集结果不符：got=%v want=%v", files, want)
	}
}

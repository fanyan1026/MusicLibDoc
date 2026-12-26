package organize

// 批内重名判断必须跟目标文件系统的大小写语义一致：大小写不敏感挂载上
// 折叠比较，大小写敏感文件系统上 Song.flac 与 song.flac 是两个目标。

import (
	"path/filepath"
	"runtime"
	"testing"
)

func TestBatchSeenKeyCaseInsensitive(t *testing.T) {
	a := batchSeenKey(filepath.Join("Music", "Artist", "Song.flac"), true)
	b := batchSeenKey(filepath.Join("music", "artist", "song.flac"), true)
	if a != b {
		t.Fatalf("大小写不敏感文件系统上，大小写不同的同一目标应视为重复：%q vs %q", a, b)
	}
}

func TestBatchSeenKeyCaseSensitiveKeepsDistinctPaths(t *testing.T) {
	a := batchSeenKey(filepath.Join("Music", "Artist", "Song.flac"), false)
	b := batchSeenKey(filepath.Join("Music", "Artist", "song.flac"), false)
	if a == b {
		t.Fatalf("大小写敏感文件系统上，Song.flac 与 song.flac 不应被判重复：%q", a)
	}
}

func TestCaseInsensitiveFSPlatformSemantics(t *testing.T) {
	if runtime.GOOS != "windows" {
		return
	}
	if !caseInsensitiveFS(t.TempDir()) {
		t.Fatal("Windows 本地目录应判定为大小写不敏感")
	}
}

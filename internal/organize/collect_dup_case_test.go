package organize

// 批内重名判断要跟大小写不敏感文件系统（SMB/Windows/macOS）保持同一口径。

import (
	"path/filepath"
	"testing"
)

func TestBatchSeenKeyCaseInsensitive(t *testing.T) {
	a := batchSeenKey(filepath.Join("Music", "Artist", "Song.flac"))
	b := batchSeenKey(filepath.Join("music", "artist", "song.flac"))
	if a != b {
		t.Fatalf("大小写不同的同一目标应视为重复：%q vs %q", a, b)
	}
}
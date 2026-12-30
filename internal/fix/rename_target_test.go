package fix

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func TestAudioRenameTargetUsesMetadata(t *testing.T) {
	track := codec.TrackFromObj(map[string]any{
		"path":       filepath.Join("music", "old.flac"),
		"tag_track":  "7/12",
		"tag_title":  "晴天",
		"tag_artist": "周杰伦",
		"title":      "文件名兜底",
		"track_no":   "99",
	})
	if got, want := AudioRenameTarget(track), "007 - 晴天 - 周杰伦.flac"; got != want {
		t.Fatalf("AudioRenameTarget=%q，应为 %q", got, want)
	}
	track.SetTagTitle("")
	if got := AudioRenameTarget(track); got != "" {
		t.Fatalf("标签标题为空时不应回落到文件名: %q", got)
	}
	track.SetTagTitle(strings.Repeat("歌", 300))
	if got := AudioRenameTarget(track); len([]byte(got)) > 255 {
		t.Fatalf("目标文件名超过 255 字节: %d", len([]byte(got)))
	}
}

package albummeta

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// 「手动匹配专辑」弹窗的搜索词：库里 artist/tag_album 是扫描时用多层目录名
// 兜底留下的旧值，检索与搜索框都应改用文件真实标签。
func TestRealTagsForTrack(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "01 - 天灰.mp3")
	raw := make([]byte, 1024)
	copy(raw, []byte{0xFF, 0xFB, 0x90, 0x64})
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := media.WriteAudioTagsWithCover(path, map[string]string{
		"title": "天灰", "artist": "S.H.E", "album": "Forever 新歌+精选",
	}, nil, nil, false); err != nil {
		t.Fatalf("写标签失败: %v", err)
	}

	old := TrackList
	defer func() { TrackList = old }()
	TrackList = func() []model.Track {
		return []model.Track{model.TrackFromObj(map[string]any{
			"id": "t1", "album_id": "a1", "path": path,
			// title 是扫描时按文件名兜底取错段的旧值（写成歌手名）。
			"title": "S.H.E", "artist": "2006 - Forever 新歌+精选 2CD",
			"tag_artist": "2006 - Forever 新歌+精选 2CD",
			"album":      "S.H.E_Forever 新歌+精选", "tag_album": "S.H.E_Forever 新歌+精选",
		})}
	}

	got := realTagsForTrack(TrackList()[0])
	if core.Str(got.Extra["tag_artist"]) != "S.H.E" {
		t.Fatalf("歌手应取文件真实标签 S.H.E，实际 %q", core.Str(got.Extra["tag_artist"]))
	}
	// 库里 title 被写成歌手名（扫描时文件名兜底取错段）时，必须纠正成真实
	// 歌名——「本地多出」和命中率都用它，否则整张专辑 0 命中。
	if got.Title != "天灰" {
		t.Fatalf("歌名应取文件真实标签，实际 %q", got.Title)
	}
	if core.Str(got.Extra["tag_album"]) != "Forever 新歌+精选" {
		t.Fatalf("专辑应取文件真实标签，实际 %q", core.Str(got.Extra["tag_album"]))
	}

	// albumQueryHint 用纠正后的 first 应得到干净专辑名。
	if h := albumQueryHint(got, ""); h != "Forever 新歌+精选" {
		t.Fatalf("专辑检索词应为真实标签，实际 %q", h)
	}

	// 相对路径不改，沿用库值。
	got = realTagsForTrack(model.TrackFromObj(map[string]any{"path": "relative/song.mp3", "tag_artist": "旧歌手"}))
	if core.Str(got.Extra["tag_artist"]) != "旧歌手" {
		t.Fatalf("相对路径应沿用库值，实际 %q", core.Str(got.Extra["tag_artist"]))
	}
}

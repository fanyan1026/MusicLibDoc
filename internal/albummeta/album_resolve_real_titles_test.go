package albummeta

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

// 批量解析与版本查询必须用同一套真实标签取词：库里的 title 被文件名兜底
// 污染时，仍要按音频真实歌名与平台曲目表比对，否则 title_hits 变成 0。
func TestResolveAlbumsExUsesRealTitles(t *testing.T) {
	srv := neteaseResolveFixture()
	defer srv.Close()
	withAlbumEndpoints(t, srv.URL)
	setupTempDataDir(t)

	dir := t.TempDir()
	realTitles := []string{"第一首", "第二首", "第三首"}
	var tracks []model.Track
	for i, title := range realTitles {
		p := filepath.Join(dir, fmt.Sprintf("%d.mp3", i+1))
		raw := make([]byte, 1024)
		copy(raw, []byte{0xFF, 0xFB, 0x90, 0x64})
		if err := os.WriteFile(p, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := media.WriteAudioTagsWithCover(p, map[string]string{
			"title": title, "artist": "某人", "album": "目标专辑",
		}, nil, nil, false); err != nil {
			t.Fatalf("写标签失败: %v", err)
		}
		tracks = append(tracks, codec.TrackFromObj(map[string]any{
			"id": fmt.Sprintf("t%d", i+1), "album_id": "real-title-album", "path": p,
			// 模拟扫描时按文件名兜底留下的错误曲名与专辑名。
			"title": "被污染曲名", "name": "被污染曲名",
			"artist": "2006 - 错目录", "tag_artist": "2006 - 错目录",
			"album": "错目录", "tag_album": "错目录",
		}))
	}
	orig := trackList
	trackList = func() []model.Track { return tracks }
	defer func() { trackList = orig }()

	items, failed, _ := ResolveAlbumsEx(testRuntime(nil), []string{"real-title-album"}, true, nil, nil, nil)
	if len(failed) != 0 {
		t.Fatalf("真实标签可匹配，不应失败：%v", failed)
	}
	if items["real-title-album"] != "目标专辑" {
		t.Fatalf("解析结果错误：%v", items)
	}
	meta, ok := LoadAlbumMeta()["real-title-album"]
	if !ok {
		t.Fatal("解析结果未落盘")
	}
	if hits := int(core.NumOr(meta.Extra["title_hits"], 0)); hits != 3 {
		t.Fatalf("批量解析应使用真实曲名命中 3 首，实际 title_hits=%d", hits)
	}
}

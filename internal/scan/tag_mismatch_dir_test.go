package scan_test

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mp3ID3v23(body []byte) []byte {
	hdr := []byte{'I', 'D', '3', 3, 0, 0,
		byte((len(body) >> 21) & 0x7f),
		byte((len(body) >> 14) & 0x7f),
		byte((len(body) >> 7) & 0x7f),
		byte(len(body) & 0x7f)}
	return append(hdr, body...)
}

func TestParseArtistDirSkipsContainerDir(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "中文歌手", "张韶涵", "荒芜之境", "歌曲", "07 - 无度 - 张韶涵.mp3")
	artist, album, _, _, _ := scan.ParseArtistDir(p)
	if artist != "张韶涵" || album != "荒芜之境" {
		t.Fatalf("期望 歌手=张韶涵 / 专辑=荒芜之境，得到 %q / %q", artist, album)
	}
}

func TestLooksLikeAlbumFolderCategoryDirs(t *testing.T) {
	for _, n := range []string{"中文歌手", "华语歌手", "歌曲", "群星", "Various Artists", "华语", "合辑"} {
		if !scan.LooksLikeAlbumFolder(n) {
			t.Errorf("%q 应识别为容器目录，不应当成歌手文件夹", n)
		}
	}
	for _, n := range []string{"张韶涵", "陈楚生", "荒芜之境"} {
		if scan.LooksLikeAlbumFolder(n) {
			t.Errorf("%q 不应被当成容器目录", n)
		}
	}
}

func TestInspectTrackNoTagMismatchOnNestedContainer(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "中文歌手", "张韶涵", "荒芜之境", "歌曲")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "07 - 无度 - 张韶涵.mp3")
	body := append(media.TextFrameVersion(3, "TIT2", "无度"), media.TextFrameVersion(3, "TPE1", "张韶涵")...)
	body = append(body, media.TextFrameVersion(3, "TALB", "荒芜之境")...)
	if err := os.WriteFile(p, mp3ID3v23(body), 0o600); err != nil {
		t.Fatal(err)
	}

	rec := scan.InspectTrackWithHint(p, "", map[string]any{}, nil)
	for _, i := range scan.IssueList(rec) {
		if core.Str(i["code"]) == "tag_mismatch" {
			t.Fatalf("标签与目录一致时不应报标签不符：%v", i)
		}
	}
}

func TestInspectTrackNoTagMismatchForVariousArtists(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "中文歌手", "陈楚生", "荒芜之境")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "03 - 直到世界尽头 (Live) - 陈楚生.mp3")
	body := append(media.TextFrameVersion(3, "TIT2", "直到世界尽头 (Live)"), media.TextFrameVersion(3, "TPE1", "群星")...)
	body = append(body, media.TextFrameVersion(3, "TALB", "荒芜之境")...)
	if err := os.WriteFile(p, mp3ID3v23(body), 0o600); err != nil {
		t.Fatal(err)
	}

	rec := scan.InspectTrackWithHint(p, "", map[string]any{}, nil)
	for _, i := range scan.IssueList(rec) {
		if core.Str(i["code"]) == "tag_mismatch" {
			t.Fatalf("合辑里歌手标签为群星时不应报标签不符：%v", i)
		}
	}
}

func TestInspectTrackNoTagMismatchWhenDirIsAlbumName(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "中文歌手", "张韶涵", "荒芜之境")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "07 - 无度 - 张韶涵.mp3")
	body := append(media.TextFrameVersion(3, "TIT2", "无度"), media.TextFrameVersion(3, "TPE1", "张韶涵")...)
	body = append(body, media.TextFrameVersion(3, "TALB", "荒芜之境")...)
	if err := os.WriteFile(p, mp3ID3v23(body), 0o600); err != nil {
		t.Fatal(err)
	}

	rec := scan.InspectTrackWithHint(p, "", map[string]any{}, nil)
	for _, i := range scan.IssueList(rec) {
		if core.Str(i["code"]) == "tag_mismatch" {
			t.Fatalf("目录层级错位（文件夹其实是专辑名）不应报标签不符：%v", i)
		}
	}
}

// 文件夹名 vs 音频标签的「标签不符」提醒已移除：目录命名习惯差异价值低且无法
// 自动修复。构造一个确实不一致的目录场景，验证不再产生该类提醒。
func TestTagMismatchHasNoFixAction(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "中文歌手", "歌手指甲", "某专辑")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "07 - 无度.mp3")
	body := append(media.TextFrameVersion(3, "TIT2", "无度"), media.TextFrameVersion(3, "TPE1", "标签歌手乙")...)
	body = append(body, media.TextFrameVersion(3, "TALB", "某专辑")...)
	if err := os.WriteFile(p, mp3ID3v23(body), 0o600); err != nil {
		t.Fatal(err)
	}

	rec := scan.InspectTrackWithHint(p, "", map[string]any{}, nil)
	for _, i := range scan.IssueList(rec) {
		d := core.Str(i["detail"])
		if core.Str(i["code"]) == "tag_mismatch" && (strings.Contains(d, "文件夹") || strings.Contains(d, "演唱者")) {
			t.Fatalf("文件夹名与标签不符不应再产生提醒：%v", i)
		}
	}
}

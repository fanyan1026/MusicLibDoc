package main

import (
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
	body := append(media.TextFrame("TIT2", "无度"), media.TextFrame("TPE1", "张韶涵")...)
	body = append(body, media.TextFrame("TALB", "荒芜之境")...)
	if err := os.WriteFile(p, id3v23(body), 0o600); err != nil {
		t.Fatal(err)
	}

	rec := scan.InspectTrack(p, "", Obj{})
	for _, i := range scan.IssueList(rec) {
		if str(i["code"]) == "tag_mismatch" {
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
	body := append(media.TextFrame("TIT2", "直到世界尽头 (Live)"), media.TextFrame("TPE1", "群星")...)
	body = append(body, media.TextFrame("TALB", "荒芜之境")...)
	if err := os.WriteFile(p, id3v23(body), 0o600); err != nil {
		t.Fatal(err)
	}

	rec := scan.InspectTrack(p, "", Obj{})
	for _, i := range scan.IssueList(rec) {
		if str(i["code"]) == "tag_mismatch" {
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
	body := append(media.TextFrame("TIT2", "无度"), media.TextFrame("TPE1", "张韶涵")...)
	body = append(body, media.TextFrame("TALB", "荒芜之境")...)
	if err := os.WriteFile(p, id3v23(body), 0o600); err != nil {
		t.Fatal(err)
	}

	rec := scan.InspectTrack(p, "", Obj{})
	for _, i := range scan.IssueList(rec) {
		if str(i["code"]) == "tag_mismatch" {
			t.Fatalf("目录层级错位（文件夹其实是专辑名）不应报标签不符：%v", i)
		}
	}
}

// 「标签不符」是纯提醒，不能挂修复动作（否则行内出现与刮削标签重复的按钮，
// 批量修复还会按 code 兜底成补歌词抬头）。构造一个确实不一致的目录场景验证。
func TestTagMismatchHasNoFixAction(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "中文歌手", "歌手指甲", "某专辑")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "07 - 无度.mp3")
	body := append(media.TextFrame("TIT2", "无度"), media.TextFrame("TPE1", "标签歌手乙")...)
	body = append(body, media.TextFrame("TALB", "某专辑")...)
	if err := os.WriteFile(p, id3v23(body), 0o600); err != nil {
		t.Fatal(err)
	}

	rec := scan.InspectTrack(p, "", Obj{})
	found := false
	for _, i := range scan.IssueList(rec) {
		if str(i["code"]) == "tag_mismatch" && strings.Contains(str(i["detail"]), "演唱者") {
			found = true
			if str(i["fix"]) != "" {
				t.Fatalf("标签不符应是纯提醒，不应带修复动作：fix=%q", str(i["fix"]))
			}
		}
	}
	if !found {
		t.Fatal("期望出现歌手标签与文件夹不符的提醒")
	}
}

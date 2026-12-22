package scan

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func artistGroupTracks(dir, albumID, artistTag string, n int) []map[string]any {
	out := make([]map[string]any, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, map[string]any{
			"id":                  albumID + "-" + string(rune('a'+i)),
			"album_id":            albumID,
			"path":                filepath.Join(dir, string(rune('a'+i))+".flac"),
			"name":                string(rune('a'+i)) + ".flac",
			"title":               string(rune('a' + i)),
			"artist":              artistTag,
			"artist_main":         artistTag,
			"album_artist":        artistTag,
			"album":               "Forever 新歌+精选",
			"album_name":          "Forever 新歌+精选",
			"album_dir":           dir,
			"track_no":            i + 1,
			"status":              "ok",
			"issues":              []interface{}{},
			"tag_writable":        true,
			"lrc_path":            "",
			"inline_key":          "",
			"instrumental":        false,
			"cover_embedded_path": "",
		})
	}
	return out
}

func artistNamesOf(lib map[string]any) map[string]bool {
	artists, _ := lib["artists"].([]map[string]any)
	out := map[string]bool{}
	for _, a := range artists {
		out[core.Str(a["name"])] = true
	}
	return out
}

// 已匹配：平台元数据里的真实艺人必须成为歌手分组，专辑目录名不能越级成歌手。
func TestBuildLibraryGroupsMatchedAlbumByMetaArtist(t *testing.T) {
	store.InitPathsForTest()
	dir := filepath.Join("C:\\music", "中文歌单", "S.H.E", "2006 - Forever 新歌+精选", "2CD", "S.H.E_Forever 新歌+精选")
	tracks := artistGroupTracks(dir, "aid-forever", "2006 - Forever 新歌+精选 2CD", 8)
	meta := map[string]any{"id": "37155", "source": "网易云", "name": "Forever 新歌+精选", "artist": "S.H.E", "state": "auto", "manual": true}
	lib := buildLibrary(tracks, nil, map[string]any{"aid-forever": meta})
	names := artistNamesOf(lib)
	if !names["S.H.E"] {
		t.Fatalf("应按平台真实艺人分组，实际歌手：%v", names)
	}
	if names["2006 - Forever 新歌"] || names["2006 - Forever 新歌+精选 2CD"] {
		t.Fatalf("专辑目录名不应越级成歌手：%v", names)
	}
}

// 未匹配：标签是专辑目录名时，从 album_dir 上层找回真正的歌手目录。
func TestBuildLibraryGroupsUnmatchedAlbumByParentDir(t *testing.T) {
	store.InitPathsForTest()
	dir := filepath.Join("C:\\music", "中文歌单", "S.H.E", "2006 - Forever 新歌+精选", "2CD", "S.H.E_Forever 新歌+精选")
	tracks := artistGroupTracks(dir, "aid-forever", "2006 - Forever 新歌+精选 2CD", 8)
	lib := buildLibrary(tracks, nil, map[string]any{})
	names := artistNamesOf(lib)
	if !names["S.H.E"] {
		t.Fatalf("未匹配时也应从目录层级推断真实歌手，实际：%v", names)
	}
}

// 曲目行的「艺人」若也是目录名兜底值，应随专辑一起改成真实歌手；
// 正常客串艺人保留。
func TestBuildLibraryFixesTrackArtistRaw(t *testing.T) {
	store.InitPathsForTest()
	dir := filepath.Join("C:\\music", "中文歌单", "S.H.E", "2006 - Forever 新歌+精选", "2CD", "S.H.E_Forever 新歌+精选")
	tracks := artistGroupTracks(dir, "aid-forever", "2006 - Forever 新歌+精选 2CD", 2)
	tracks[0]["artist_raw"] = "2006 - Forever 新歌+精选 2CD"
	tracks[1]["artist_raw"] = "S.H.E feat. 某人"
	meta := map[string]any{"id": "37155", "source": "网易云", "name": "Forever 新歌+精选", "artist": "S.H.E", "state": "auto", "manual": true}
	lib := buildLibrary(tracks, nil, map[string]any{"aid-forever": meta})
	albums, _ := lib["albums"].([]map[string]any)
	if len(albums) == 0 {
		t.Fatal("没有专辑")
	}
	ts, _ := albums[0]["tracks"].([]interface{})
	if len(ts) < 2 {
		t.Fatalf("曲目数不对：%d", len(ts))
	}
	first, _ := ts[0].(map[string]any)
	if core.Str(first["artist_raw"]) != "S.H.E" {
		t.Fatalf("目录名艺人应纠正为真实歌手，实际 %q", core.Str(first["artist_raw"]))
	}
	second, _ := ts[1].(map[string]any)
	if core.Str(second["artist_raw"]) != "S.H.E feat. 某人" {
		t.Fatalf("正常客串艺人应保留，实际 %q", core.Str(second["artist_raw"]))
	}
}

// 匹配成功后，详情页的「文件夹名」不能残留「未分类专辑（…）」兜底标记，
// 否则会让人误以为这张专辑还没匹配。
func TestBuildLibraryDirNameDropsFallbackMarker(t *testing.T) {
	store.InitPathsForTest()
	dir := filepath.Join("C:\\music", "中文歌手", "S.H.E", "2012 - 花又开好了")
	tracks := artistGroupTracks(dir, "aid-huayou", "S.H.E", 4)
	for _, x := range tracks {
		x["album"] = "未分类专辑（花又开好了）"
		x["album_name"] = "未分类专辑（花又开好了）"
	}
	meta := map[string]any{"id": "2103001", "source": "网易云", "name": "花又开好了", "artist": "S.H.E", "state": "auto", "manual": true}
	lib := buildLibrary(tracks, nil, map[string]any{"aid-huayou": meta})
	albums, _ := lib["albums"].([]map[string]any)
	if len(albums) != 1 {
		t.Fatalf("专辑数不对：%d", len(albums))
	}
	if got := core.Str(albums[0]["dir_name"]); got != "花又开好了" {
		t.Fatalf("文件夹名应剥掉兜底标记，实际 %q", got)
	}
	if got := core.Str(albums[0]["name"]); got != "花又开好了" {
		t.Fatalf("专辑名应使用平台匹配名，实际 %q", got)
	}
}

// 老库里 title 被写成歌手名时，曲库视图以文件真实标签为准纠正；
// 正常 title 不动；读不到标签则沿用库值。
func TestBuildLibraryRestoresArtistAsTitle(t *testing.T) {
	store.InitPathsForTest()
	dir := filepath.Join("C:\\music", "欧美歌手", "Taylor Swift", "2023 - 1989 (Taylor's Version)")
	tracks := artistGroupTracks(dir, "aid-1989", "Taylor Swift", 2)
	tracks[0]["name"] = "01 - Welcome To New York (Taylor's Version) - Taylor Swift.flac"
	tracks[0]["title"] = "Taylor Swift"
	tracks[0]["tag_artist"] = "Taylor Swift"
	tracks[1]["name"] = "02 - Blank Space (Taylor's Version) - Taylor Swift.flac"
	tracks[1]["title"] = "Blank Space (Taylor's Version)"
	tracks[1]["tag_artist"] = "Taylor Swift"

	old := readAudioTitleForView
	defer func() { readAudioTitleForView = old }()
	readAudioTitleForView = func(path string) string {
		if strings.Contains(path, "a.flac") {
			return "Welcome to New York"
		}
		return "" // 第二首正常 title 不会被触发读取
	}

	lib := buildLibrary(tracks, nil, map[string]any{})
	albums, _ := lib["albums"].([]map[string]any)
	if len(albums) != 1 {
		t.Fatalf("专辑数不对：%d", len(albums))
	}
	ts, _ := albums[0]["tracks"].([]interface{})
	first, _ := ts[0].(map[string]any)
	if got := core.Str(first["title"]); got != "Welcome to New York" {
		t.Fatalf("被写成歌手名的 title 应按文件真实标签纠正，实际 %q", got)
	}
	second, _ := ts[1].(map[string]any)
	if got := core.Str(second["title"]); got != "Blank Space (Taylor's Version)" {
		t.Fatalf("正常 title 不应被改动，实际 %q", got)
	}
}

// 普通结构（歌手/专辑）不能被兜底逻辑改坏。
func TestBuildLibraryKeepsNormalArtistFromTag(t *testing.T) {
	store.InitPathsForTest()
	dir := filepath.Join("C:\\music", "周杰伦", "七里香")
	tracks := artistGroupTracks(dir, "aid-qlx", "周杰伦", 8)
	lib := buildLibrary(tracks, nil, map[string]any{})
	names := artistNamesOf(lib)
	if !names["周杰伦"] || names["七里香"] {
		t.Fatalf("普通结构分组错误：%v", names)
	}
}

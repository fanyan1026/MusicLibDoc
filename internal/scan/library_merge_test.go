package scan

import (
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func testAlbumTracks(dir, albumID, albumName string, n int) []map[string]any {
	out := make([]map[string]any, 0, n)
	for i := 0; i < n; i++ {
		path := filepathJoin(dir, string(rune('a'+i))+".flac")
		out = append(out, map[string]any{
			"id":                  albumID + "-" + string(rune('a'+i)),
			"album_id":            albumID,
			"path":                path,
			"name":                string(rune('a'+i)) + ".flac",
			"title":               string(rune('a' + i)),
			"artist":              "Avril Lavigne",
			"artist_main":         "Avril Lavigne",
			"album_artist":        "Avril Lavigne",
			"album":               albumName,
			"album_name":          albumName,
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

func filepathJoin(dir, name string) string {
	return dir + string(filepath.Separator) + name
}

func TestBuildLibraryMergesSamePlatformAlbumInSameDir(t *testing.T) {
	store.InitPathsForTest()
	dir := "C:\\music\\Avril Lavigne\\2013 - Avril Lavigne"
	meta := map[string]any{
		"id": "2662056", "source": "网易云", "name": "Avril Lavigne (Expanded Edition)",
		"manual": true, "state": "auto", "tracks_total": 16,
	}
	tracks := append(
		testAlbumTracks(dir, "aid-big", "Avril Lavigne", 12),
		testAlbumTracks(dir, "aid-small", "未分类专辑 (Avril Lavigne)", 1)...,
	)
	lib := buildLibrary(tracks, nil, map[string]any{
		"aid-big":   core.CopyObj(meta),
		"aid-small": core.CopyObj(meta),
	})
	albums, _ := lib["albums"].([]map[string]any)
	if len(albums) != 1 {
		t.Fatalf("同目录同平台专辑应合并成一张卡，实际 %d 张", len(albums))
	}
	if got := len(albums[0]["tracks"].([]interface{})); got != 13 {
		t.Fatalf("合并后应有 13 首，实际 %d", got)
	}
	if got := core.Str(albums[0]["platform_id"]); got != "2662056" {
		t.Fatalf("平台 ID 丢失：%q", got)
	}
	if got := core.Str(albums[0]["name"]); got != "Avril Lavigne (Expanded Edition)" {
		t.Fatalf("应保留选定版本名，实际 %q", got)
	}
	if got := albums[0]["merged_ids"].([]interface{}); len(got) != 1 {
		t.Fatalf("应记录被合并的 album_id，实际 %v", got)
	}
}

func TestBuildLibraryKeepsSamePlatformAlbumInDifferentDirs(t *testing.T) {
	store.InitPathsForTest()
	meta := map[string]any{"id": "2662056", "source": "网易云", "name": "Avril Lavigne (Expanded Edition)", "manual": true, "state": "auto"}
	tracks := append(
		testAlbumTracks("C:\\music\\copy1", "aid-a", "Avril Lavigne", 3),
		testAlbumTracks("C:\\music\\copy2", "aid-b", "Avril Lavigne", 3)...,
	)
	lib := buildLibrary(tracks, nil, map[string]any{
		"aid-a": core.CopyObj(meta),
		"aid-b": core.CopyObj(meta),
	})
	albums, _ := lib["albums"].([]map[string]any)
	if len(albums) != 2 {
		t.Fatalf("不同目录的同平台专辑不应合并，实际 %d 张", len(albums))
	}
}

// 同一张实体专辑被拆成 CD1/CD2 两个分盘目录，各自匹配到同一个平台 ID：
// 应合并成一张卡，否则库里显示成两张。
func TestBuildLibraryMergesDiscDirsSamePlatformAlbum(t *testing.T) {
	store.InitPathsForTest()
	root := "C:\\music\\S.H.E\\2006 - Forever 新歌+精选 2CD"
	meta := map[string]any{"id": "371555", "source": "网易云", "name": "Forever 新歌+精选", "manual": true, "state": "auto", "tracks_total": 18}
	tracks := append(
		testAlbumTracks(filepath.Join(root, "S.H.E_Forever 新歌+精选 CD1"), "aid-cd1", "Forever 新歌+精选", 10),
		testAlbumTracks(filepath.Join(root, "S.H.E_Forever 新歌+精选 CD2"), "aid-cd2", "Forever 新歌+精选", 8)...,
	)
	lib := buildLibrary(tracks, nil, map[string]any{
		"aid-cd1": core.CopyObj(meta),
		"aid-cd2": core.CopyObj(meta),
	})
	albums, _ := lib["albums"].([]map[string]any)
	if len(albums) != 1 {
		t.Fatalf("同平台 ID 的 CD1/CD2 应合并成一张卡，实际 %d 张", len(albums))
	}
	if got := len(albums[0]["tracks"].([]interface{})); got != 18 {
		t.Fatalf("合并后应有 18 首，实际 %d", got)
	}
}

func TestBuildLibraryKeepsUnmatchedAlbumsSeparate(t *testing.T) {
	store.InitPathsForTest()
	dir := "C:\\music\\Avril Lavigne\\2013 - Avril Lavigne"
	tracks := append(
		testAlbumTracks(dir, "aid-a", "Avril Lavigne", 3),
		testAlbumTracks(dir, "aid-b", "未分类专辑 (Avril Lavigne)", 1)...,
	)
	lib := buildLibrary(tracks, nil, map[string]any{})
	albums, _ := lib["albums"].([]map[string]any)
	if len(albums) != 2 {
		t.Fatalf("没有平台 ID 时不应合并，实际 %d 张", len(albums))
	}
}

// 标签编辑拆分专辑后，少数派卡的 meta 只留 name/artist（平台映射被清掉）。
// 这种卡没有 platform_id 也没有封面，不能显示成「已自动匹配」。
func TestBuildLibraryMetaWithoutPlatformIsNotApplied(t *testing.T) {
	store.InitPathsForTest()
	dir := "C://music//Split//单曲"
	tracks := testAlbumTracks(dir, "split-new", "新名", 1)
	lib := buildLibrary(tracks, nil, map[string]any{
		"split-new": map[string]any{"name": "旧名", "artist": "平台艺人"},
	})
	albums, _ := lib["albums"].([]map[string]any)
	if len(albums) != 1 {
		t.Fatalf("应有 1 张卡，实际 %d", len(albums))
	}
	if got := core.Str(albums[0]["state"]); got != "review" {
		t.Fatalf("无平台映射的卡 state=%q，应为 review（不能显示已匹配）", got)
	}
	if got := core.Str(albums[0]["platform_id"]); got != "" {
		t.Fatalf("不应有 platform_id，实际 %q", got)
	}
}

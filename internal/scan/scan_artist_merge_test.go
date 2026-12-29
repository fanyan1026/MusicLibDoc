package scan

import (
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func artistMergeTrack(id, dir, albumName, artist string) map[string]any {
	return map[string]any{
		"id":                id,
		"album_dir":         dir,
		"album_name":        albumName,
		"album_display":     albumName,
		"album_artist_tag":  artist,
		"artist":            artist,
		"artist_main":       artist,
		"artist_raw":        artist,
		"album_artist":      artist,
		"album_artist_kind": "normal",
	}
}

func albumIDsOf(tracks []map[string]any) map[string]bool {
	out := map[string]bool{}
	for _, t := range tracks {
		out[core.Str(t["album_id"])] = true
	}
	return out
}

// 同目录里少数曲目缺 album 标签走「未分类专辑」兜底名，应在生成 album_id
// 之前归并到同目录的真实专辑名，避免一张专辑被拆成两张卡。
func TestAssignAlbumArtistsMergesFallbackInSameDir(t *testing.T) {
	dir := "C:\\music\\Avril Lavigne\\2013 - Avril Lavigne"
	tracks := []map[string]any{
		artistMergeTrack("1", dir, "25", "Avril Lavigne"),
		artistMergeTrack("2", dir, "25", "Avril Lavigne"),
		artistMergeTrack("3", dir, "25", "Avril Lavigne"),
		// 缺 album 标签的那 1 首，AlbumDisplayName 会给出兜底名。
		artistMergeTrack("4", dir, "未分类专辑（Avril Lavigne）", "Avril Lavigne"),
	}
	assignAlbumArtistsMark(tracks, nil)
	if got := len(albumIDsOf(tracks)); got != 1 {
		t.Fatalf("同目录兜底名应归并成 1 个 album_id，实际 %d 个", got)
	}
	for _, t2 := range tracks {
		if name := core.Str(t2["album_name"]); name != "25" {
			t.Errorf("兜底名应被改写成真实名 25，实际 %q", name)
		}
	}
}

// 一个目录里确实放了两张不同专辑时不能合并：两者都是真实名，没有兜底名。
func TestAssignAlbumArtistsKeepsTwoRealAlbumsInSameDir(t *testing.T) {
	dir := "C:\\music\\Various\\Compilation"
	tracks := []map[string]any{
		artistMergeTrack("1", dir, "Album A", "Artist A"),
		artistMergeTrack("2", dir, "Album A", "Artist A"),
		artistMergeTrack("3", dir, "Album B", "Artist B"),
		artistMergeTrack("4", dir, "Album B", "Artist B"),
	}
	assignAlbumArtistsMark(tracks, nil)
	if got := len(albumIDsOf(tracks)); got != 2 {
		t.Fatalf("同目录两张真实专辑应保持 2 个 album_id，实际 %d 个", got)
	}
}

// 兜底名归并只在同目录内进行：A 目录的兜底名不会被 B 目录的真实名改写。
func TestAssignAlbumArtistsFallbackMergeScopedToDir(t *testing.T) {
	tracks := []map[string]any{
		artistMergeTrack("1", "C:\\music\\A\\25", "25", "Avril Lavigne"),
		artistMergeTrack("2", "C:\\music\\A\\25", "未分类专辑（25）", "Avril Lavigne"),
		artistMergeTrack("3", "C:\\music\\B\\Let Go", "Let Go", "Avril Lavigne"),
		artistMergeTrack("4", "C:\\music\\B\\Let Go", "未分类专辑（Let Go）", "Avril Lavigne"),
	}
	assignAlbumArtistsMark(tracks, nil)
	if got := len(albumIDsOf(tracks)); got != 2 {
		t.Fatalf("两个不同专辑应保持 2 个 album_id，实际 %d 个", got)
	}
	byID := map[string]string{}
	for _, tr := range tracks {
		byID[core.Str(tr["album_id"])] = core.Str(tr["album_name"])
	}
	seen := map[string]bool{}
	for _, name := range byID {
		seen[name] = true
	}
	if !seen["25"] || !seen["Let Go"] {
		t.Fatalf("末尾归并应分别落到各自目录的真实名，实际：%v", byID)
	}
}

// 整目录都是兜底名时保持原样（它们本就聚成一组），不能被误改写。
func TestAssignAlbumArtistsAllFallbackUnchanged(t *testing.T) {
	dir := "C:\\music\\Avril Lavigne\\singles"
	fb := "未分类专辑（singles）"
	tracks := []map[string]any{
		artistMergeTrack("1", dir, fb, "Avril Lavigne"),
		artistMergeTrack("2", dir, fb, "Avril Lavigne"),
	}
	assignAlbumArtistsMark(tracks, nil)
	if got := len(albumIDsOf(tracks)); got != 1 {
		t.Fatalf("全兜底名目录应保持 1 个 album_id，实际 %d 个", got)
	}
	for _, t2 := range tracks {
		if name := core.Str(t2["album_name"]); name != fb {
			t.Errorf("全兜底名目录不应改写，实际 %q", name)
		}
	}
}

func TestAlbumDirOfUsesScanFallback(t *testing.T) {
	if got, want := AlbumDirOf(model.TrackFromObj(map[string]any{"album_dir": "/music/a/../b", "path": "/fallback/song.flac"})), filepath.Clean("/music/a/../b"); got != want {
		t.Fatalf("album_dir 应 Clean 后优先，得到 %q，期望 %q", got, want)
	}
	f := filepath.FromSlash("/music/专辑/song.flac")
	if got := AlbumDirOf(model.TrackFromObj(map[string]any{"path": f})); got != filepath.Dir(f) {
		t.Fatalf("album_dir 为空时应退回曲目目录，得到 %q，期望 %q", got, filepath.Dir(f))
	}
	if got := AlbumDirOf(model.TrackFromObj(map[string]any{})); got != "" {
		t.Fatalf("没有目录信息时应返回空，得到 %q", got)
	}
}

// 老库里 album_dir 为空的曲目，应回退用 path 所在目录参与兜底名归并，
// 不能因为缺 album_dir 就单独成卡。
func TestFallbackMergeUsesPathWhenAlbumDirEmpty(t *testing.T) {
	dir := filepath.FromSlash("/music/Avril Lavigne/2013 - Avril Lavigne")
	tracks := []map[string]any{
		artistMergeTrack("1", "", "25", "Avril Lavigne"),
		artistMergeTrack("2", "", "", "Avril Lavigne"),
	}
	tracks[0]["path"] = filepath.Join(dir, "01.flac")
	tracks[1]["path"] = filepath.Join(dir, "02.flac")

	assignAlbumArtistsMark(tracks, nil)

	if name := core.Str(tracks[1]["album_name"]); name != "25" {
		t.Fatalf("缺 album_dir 的兜底曲目应按 path 目录归并到 25，实际 %q", name)
	}
	if tracks[0]["album_id"] != tracks[1]["album_id"] {
		t.Fatalf("同目录曲目应得到同一 album_id：%v vs %v", tracks[0]["album_id"], tracks[1]["album_id"])
	}
}

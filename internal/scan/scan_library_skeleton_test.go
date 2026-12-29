package scan

import (
	"reflect"
	"testing"
)

// 骨架构建必须与完整 builder 的专辑/歌手展示字段和统计口径一致，同时
// skeleton/compact 真正省掉逐曲视图与列表页不用的 id 副本。
func TestBuildSkeletonLibraryMatchesFullProjection(t *testing.T) {
	tracks := []map[string]any{
		{"id": "t1", "title": "晴天", "artist": "周杰伦", "album_artist": "周杰伦", "artist_id": "ar1",
			"album_id": "al1", "album": "叶惠美", "album_name": "叶惠美", "album_dir": "/music/周杰伦/叶惠美",
			"path": "/music/周杰伦/叶惠美/01.flac", "track_no": 1, "disc": 1, "status": "ok"},
		{"id": "t2", "title": "以父之名", "artist": "周杰伦", "album_artist": "周杰伦", "artist_id": "ar1",
			"album_id": "al1", "album": "叶惠美", "album_name": "叶惠美", "album_dir": "/music/周杰伦/叶惠美",
			"path": "/music/周杰伦/叶惠美/02.flac", "track_no": 2, "disc": 1, "status": "ok",
			"issues": []interface{}{map[string]any{"code": "lrc_missing", "level": "warn"}}},
		{"id": "t3", "title": "夜曲", "artist": "周杰伦", "album_artist": "周杰伦", "artist_id": "ar1",
			"album_id": "al2", "album": "十一月的萧邦", "album_name": "十一月的萧邦", "album_dir": "/music/周杰伦/十一月的萧邦",
			"path": "/music/周杰伦/十一月的萧邦/01.flac", "track_no": 1, "disc": 1, "status": "ok"},
	}
	orphans := []string{"/music/orphan.lrc"}
	full := buildLibrary(tracks, orphans, map[string]any{})
	skel := buildSkeletonLibrary(tracks, orphans, map[string]any{}, true)

	fullAlbums, _ := full["albums"].([]map[string]any)
	skelAlbums, _ := skel["albums"].([]map[string]any)
	if len(fullAlbums) != len(skelAlbums) || len(skelAlbums) != 2 {
		t.Fatalf("专辑数不一致：full=%d skel=%d", len(fullAlbums), len(skelAlbums))
	}
	for i := range fullAlbums {
		want := map[string]any{}
		for k, v := range fullAlbums[i] {
			want[k] = v
		}
		delete(want, "tracks")
		delete(want, "track_ids")
		delete(want, "merged_ids")
		got := skelAlbums[i]
		if _, has := got["tracks"]; has {
			t.Fatalf("骨架专辑不应带 tracks：%#v", got)
		}
		if _, has := got["track_ids"]; has {
			t.Fatalf("compact 骨架专辑不应带 track_ids：%#v", got)
		}
		if _, has := got["merged_ids"]; has {
			t.Fatalf("compact 骨架专辑不应带 merged_ids：%#v", got)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("骨架专辑字段/统计与完整投影不一致：\ngot=%#v\nwant=%#v", got, want)
		}
	}

	fullArtists, _ := full["artists"].([]map[string]any)
	skelArtists, _ := skel["artists"].([]map[string]any)
	if len(fullArtists) != len(skelArtists) || len(skelArtists) != 1 {
		t.Fatalf("歌手数不一致：full=%d skel=%d", len(fullArtists), len(skelArtists))
	}
	wantArtist := map[string]any{}
	for k, v := range fullArtists[0] {
		wantArtist[k] = v
	}
	delete(wantArtist, "albums")
	delete(wantArtist, "album_ids")
	gotArtist := skelArtists[0]
	if _, has := gotArtist["albums"]; has {
		t.Fatalf("compact 骨架歌手不应带 albums：%#v", gotArtist)
	}
	if _, has := gotArtist["album_ids"]; has {
		t.Fatalf("compact 骨架歌手不应带 album_ids：%#v", gotArtist)
	}
	if !reflect.DeepEqual(gotArtist, wantArtist) {
		t.Fatalf("骨架歌手字段/统计与完整投影不一致：\ngot=%#v\nwant=%#v", gotArtist, wantArtist)
	}
}

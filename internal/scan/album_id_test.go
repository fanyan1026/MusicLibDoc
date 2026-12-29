package scan

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// AlbumGroupInfo 必须与 assignAlbumArtists 的分组口径完全一致：按
// {album_dir, album_name} 分组、组内投票专辑艺人后整组共享 album_id 与
// 同源的 artist_id。重点覆盖两类容易裂卡的形态：
//   - 合辑：无专辑艺人标签、多歌手触发群星归并（distinct>=3 && share<0.5）；
//   - feat 专辑：有统一 album_artist_tag，逐首拿 artist_main 会把 feat
//     曲目按演唱者单独拆出去。
func TestAlbumGroupInfoMatchesScan(t *testing.T) {
	mkTrack := func(dir, album, main string) map[string]any {
		return map[string]any{
			"album_dir":   dir,
			"album":       album,
			"album_name":  album,
			"artist":      main,
			"artist_main": main,
		}
	}
	// 组内所有曲目共享同一 album_id / artist_id，并与 AlbumGroupInfo 一致。
	checkGroup := func(t *testing.T, tracks []map[string]any, wantAlbumID, wantArtistID string) {
		t.Helper()
		albumIDs, artistIDs := map[string]bool{}, map[string]bool{}
		for _, tr := range tracks {
			albumIDs[core.Str(tr["album_id"])] = true
			artistIDs[core.Str(tr["artist_id"])] = true
		}
		if len(albumIDs) != 1 {
			t.Fatalf("应整组共享一个 album_id，实际裂成 %d 个: %v", len(albumIDs), albumIDs)
		}
		if len(artistIDs) != 1 {
			t.Fatalf("应整组共享一个 artist_id，实际裂成 %d 个: %v", len(artistIDs), artistIDs)
		}
		info := AlbumGroupInfoOf(model.TracksFromObj(tracks))
		for id := range albumIDs {
			if id != wantAlbumID {
				t.Fatalf("album_id=%s，应为 %s", id, wantAlbumID)
			}
			if info.AlbumID != id {
				t.Fatalf("AlbumGroupInfo.AlbumID=%s，与扫描结果 %s 不一致", info.AlbumID, id)
			}
		}
		for id := range artistIDs {
			if id != wantArtistID {
				t.Fatalf("artist_id=%s，应为 %s（按歌手范围操作会漏歌）", id, wantArtistID)
			}
			if info.ArtistID != id {
				t.Fatalf("AlbumGroupInfo.ArtistID=%s，与扫描结果 %s 不一致", info.ArtistID, id)
			}
		}
	}

	t.Run("合辑按群星整组一个id", func(t *testing.T) {
		tracks := []map[string]any{
			mkTrack("/m/A", "群星合辑", "歌手甲"),
			mkTrack("/m/A", "群星合辑", "歌手乙"),
			mkTrack("/m/A", "群星合辑", "歌手丙"),
			mkTrack("/m/A", "群星合辑", "歌手丁"),
			mkTrack("/m/A", "群星合辑", "歌手戊"),
		}
		assignAlbumArtistsMark(tracks, nil)
		for _, tr := range tracks {
			if core.Str(tr["album_artist"]) != "群星" {
				t.Fatalf("5 首不同歌手应归为群星，实际 album_artist=%q", core.Str(tr["album_artist"]))
			}
		}
		checkGroup(t, tracks,
			shortHash(groupKey(ArtistNormKey("群星"))+"|"+groupKey("群星合辑")),
			shortHash(groupKey(ArtistNormKey("群星"))))
	})

	t.Run("feat曲目按album_artist_tag投票不裂卡", func(t *testing.T) {
		tracks := []map[string]any{
			mkTrack("/m/B", "1989", "Taylor Swift"),
			mkTrack("/m/B", "1989", "Taylor Swift feat. Kendrick Lamar"),
			mkTrack("/m/B", "1989", "Taylor Swift & Max Martin"),
		}
		for _, tr := range tracks {
			tr["album_artist_tag"] = "Taylor Swift"
		}
		assignAlbumArtistsMark(tracks, nil)
		checkGroup(t, tracks,
			shortHash(groupKey(ArtistNormKey("Taylor Swift"))+"|"+groupKey("1989")),
			shortHash(groupKey(ArtistNormKey("Taylor Swift"))))
	})

	t.Run("同名组各自独立成id", func(t *testing.T) {
		// 同目录两首不同歌手的单曲：各成一组，id 不同，互不影响投票。
		tracks := []map[string]any{
			mkTrack("/m/C", "单曲一", "歌手甲"),
			mkTrack("/m/C", "单曲二", "歌手乙"),
		}
		assignAlbumArtistsMark(tracks, nil)
		id1, id2 := core.Str(tracks[0]["album_id"]), core.Str(tracks[1]["album_id"])
		aid1, aid2 := core.Str(tracks[0]["artist_id"]), core.Str(tracks[1]["artist_id"])
		if id1 == "" || id2 == "" || id1 == id2 {
			t.Fatalf("不同分组的曲目应有不同 album_id，得到 %s / %s", id1, id2)
		}
		if aid1 == "" || aid2 == "" || aid1 == aid2 {
			t.Fatalf("不同歌手的单曲应有不同 artist_id，得到 %s / %s", aid1, aid2)
		}
		checkGroup(t, tracks[:1], id1, aid1)
		checkGroup(t, tracks[1:], id2, aid2)
	})
}

// TestGroupKeyNonLatin 分组键必须保留所有字母：写死 a-z/汉字时，纯西里尔/谚文
// 的歌手名 key 为空，歌手全塌进「其他」，专辑也合并成同一张卡。
func TestGroupKeyNonLatin(t *testing.T) {
	cases := map[string]string{
		"Группа крови": "группакрови",
		"사랑을 했다":       "사랑을했다",
		"夜に駆ける":        "夜に駆ける",
		"AC/DC":        "acdc",
	}
	for in, want := range cases {
		if got := groupKey(in); got != want {
			t.Errorf("groupKey(%q)=%q，应为 %q", in, got, want)
		}
	}
	// 纯符号仍然是空键（不能变成一张真专辑的分组）
	if got := groupKey("-*-"); got != "" {
		t.Errorf("纯符号应为空，实际 %q", got)
	}
	// 两个不同的俄文专辑必须分到不同组
	if groupKey("Группа крови") == groupKey("Звезда") {
		t.Error("不同非拉丁专辑名不应得到同一个分组键")
	}
}

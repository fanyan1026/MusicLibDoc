package scan

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// AlbumIDForGroup 必须与 assignAlbumArtists 的分组口径完全一致：按
// {album_dir, album_name} 分组、组内投票专辑艺人后整组共享一个 id。
// 重点覆盖两类容易裂卡的形态：
//   - 合辑：无专辑艺人标签、多歌手触发群星归并（distinct>=3 && share<0.5）；
//   - feat 专辑：有统一 album_artist_tag，逐首拿 artist_main 会把 feat
//     曲目按演唱者单独拆出去。
func TestAlbumIDForGroupMatchesScan(t *testing.T) {
	mkTrack := func(dir, album, main string) Obj {
		return Obj{
			"album_dir":   dir,
			"album":       album,
			"album_name":  album,
			"artist":      main,
			"artist_main": main,
		}
	}

	t.Run("合辑按群星整组一个id", func(t *testing.T) {
		tracks := []Obj{
			mkTrack("/m/A", "群星合辑", "歌手甲"),
			mkTrack("/m/A", "群星合辑", "歌手乙"),
			mkTrack("/m/A", "群星合辑", "歌手丙"),
			mkTrack("/m/A", "群星合辑", "歌手丁"),
			mkTrack("/m/A", "群星合辑", "歌手戊"),
		}
		assignAlbumArtists(tracks)
		want := shortHash(groupKey(ArtistNormKey("群星")) + "|" + groupKey("群星合辑"))
		ids := map[string]bool{}
		for _, tr := range tracks {
			if core.Str(tr["album_artist"]) != "群星" {
				t.Fatalf("5 首不同歌手应归为群星，实际 album_artist=%q", core.Str(tr["album_artist"]))
			}
			ids[core.Str(tr["album_id"])] = true
		}
		if len(ids) != 1 {
			t.Fatalf("合辑应整组共享一个 album_id，实际裂成 %d 个: %v", len(ids), ids)
		}
		for id := range ids {
			if id != want {
				t.Fatalf("album_id=%s，与扫描群星口径 %s 不一致", id, want)
			}
			if got := AlbumIDForGroup(tracks); got != id {
				t.Fatalf("AlbumIDForGroup=%s，与扫描结果 %s 不一致", got, id)
			}
		}
	})

	t.Run("feat曲目按album_artist_tag投票不裂卡", func(t *testing.T) {
		tracks := []Obj{
			mkTrack("/m/B", "1989", "Taylor Swift"),
			mkTrack("/m/B", "1989", "Taylor Swift feat. Kendrick Lamar"),
			mkTrack("/m/B", "1989", "Taylor Swift & Max Martin"),
		}
		for _, tr := range tracks {
			tr["album_artist_tag"] = "Taylor Swift"
		}
		assignAlbumArtists(tracks)
		want := shortHash(groupKey(ArtistNormKey("Taylor Swift")) + "|" + groupKey("1989"))
		ids := map[string]bool{}
		for _, tr := range tracks {
			ids[core.Str(tr["album_id"])] = true
		}
		if len(ids) != 1 {
			t.Fatalf("feat 专辑应整组共享一个 album_id，实际裂成 %d 个: %v", len(ids), ids)
		}
		for id := range ids {
			if id != want {
				t.Fatalf("album_id=%s，应按 album_artist_tag 投票口径 %s 计算", id, want)
			}
			if got := AlbumIDForGroup(tracks); got != id {
				t.Fatalf("AlbumIDForGroup=%s，与扫描结果 %s 不一致", got, id)
			}
		}
	})

	t.Run("同名组各自独立成一个id", func(t *testing.T) {
		// 同目录两首不同歌手的单曲：各成一组，id 不同，互不影响投票。
		tracks := []Obj{
			mkTrack("/m/C", "单曲一", "歌手甲"),
			mkTrack("/m/C", "单曲二", "歌手乙"),
		}
		assignAlbumArtists(tracks)
		id1, id2 := core.Str(tracks[0]["album_id"]), core.Str(tracks[1]["album_id"])
		if id1 == "" || id2 == "" || id1 == id2 {
			t.Fatalf("不同分组的曲目应有不同 album_id，得到 %s / %s", id1, id2)
		}
		if got := AlbumIDForGroup(tracks[:1]); got != id1 {
			t.Fatalf("AlbumIDForGroup(组1)=%s，与扫描结果 %s 不一致", got, id1)
		}
		if got := AlbumIDForGroup(tracks[1:]); got != id2 {
			t.Fatalf("AlbumIDForGroup(组2)=%s，与扫描结果 %s 不一致", got, id2)
		}
	})
}

package httpapi

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

// recomputeAlbumIDsForRecs 必须按扫描口径整组重算：同一 {album_dir, album_name}
// 组内投票专辑艺人后整组共享一个 album_id 及同源的 artist_id。回归重点：
// 逐首拿 artist_main 会把多歌手合辑按演唱者裂成 N 张单曲卡；只改 album_id
// 不更新 artist_id 会让「按歌手下载歌词 / 修复」漏掉这些歌。
func TestRecomputeAlbumIDsForRecs(t *testing.T) {
	mk := func(id, main, album string) core.Obj {
		return core.Obj{
			"id":          id,
			"path":        "/music/合辑/" + id + ".flac",
			"album_dir":   "/music/合辑",
			"album":       album,
			"album_name":  album,
			"album_id":    "old-album",
			"artist_id":   "old-artist",
			"artist":      main,
			"artist_main": main,
		}
	}
	withAlbum := func(src core.Obj, album string) core.Obj {
		rec := core.CopyObj(src)
		rec["album"] = album
		rec["album_name"] = album
		return rec
	}

	t.Run("合辑改名整组一个id", func(t *testing.T) {
		all := []core.Obj{
			mk("a", "歌手甲", "旧合辑名"),
			mk("b", "歌手乙", "旧合辑名"),
			mk("c", "歌手丙", "旧合辑名"),
			mk("d", "歌手丁", "旧合辑名"),
			mk("e", "歌手戊", "旧合辑名"),
		}
		recs := make([]core.Obj, 0, len(all))
		for _, tr := range all {
			recs = append(recs, withAlbum(tr, "新合辑名"))
		}
		reid := recomputeAlbumIDsForRecs(all, recs)
		info := scan.AlbumGroupInfoOf(recs)
		ids := map[string]bool{}
		for _, rec := range recs {
			ids[core.Str(rec["album_id"])] = true
			if got := core.Str(rec["artist_id"]); got != info.ArtistID {
				t.Fatalf("artist_id=%s，应为整组投票结果 %s（按歌手范围操作会漏歌）", got, info.ArtistID)
			}
		}
		if len(ids) != 1 {
			t.Fatalf("5 首不同歌手的合辑改名后应共享一个 album_id，实际裂成 %d 个: %v", len(ids), ids)
		}
		for id := range ids {
			if id != info.AlbumID {
				t.Fatalf("album_id=%s，与扫描口径 %s 不一致", id, info.AlbumID)
			}
			if id == "old-album" {
				t.Fatal("改名后 album_id 应变化")
			}
			if !reid["old-album"][id] {
				t.Fatalf("reid 应记录 old-album → %s，实际 %v", id, reid)
			}
			if len(reid["old-album"]) != 1 {
				t.Fatalf("同一旧组只应裂出一个新 id，实际 %v", reid["old-album"])
			}
		}
	})

	t.Run("只改专辑艺人也重算", func(t *testing.T) {
		all := []core.Obj{
			mk("a", "演唱者一", "专辑"),
			mk("b", "演唱者二", "专辑"),
		}
		recs := make([]core.Obj, 0, len(all))
		for _, tr := range all {
			rec := core.CopyObj(tr)
			rec["album_artist_tag"] = "合辑艺人"
			rec["album_artist"] = "合辑艺人"
			recs = append(recs, rec)
		}
		reid := recomputeAlbumIDsForRecs(all, recs)
		info := scan.AlbumGroupInfoOf(recs)
		for _, rec := range recs {
			if got := core.Str(rec["album_id"]); got != info.AlbumID {
				t.Fatalf("只改专辑艺人后 album_id=%s，应为 %s（否则下次扫描裂卡）", got, info.AlbumID)
			}
			if got := core.Str(rec["artist_id"]); got != info.ArtistID {
				t.Fatalf("只改专辑艺人后 artist_id=%s，应为 %s（否则按歌手操作漏歌）", got, info.ArtistID)
			}
			if got := core.Str(rec["artist_id"]); got == "old-artist" {
				t.Fatal("只改专辑艺人后 artist_id 也应更新")
			}
		}
		if len(reid) != 1 || !reid["old-album"][info.AlbumID] {
			t.Fatalf("只改专辑艺人应记录 old-album → %s，实际 %v", info.AlbumID, reid)
		}
	})

	t.Run("兜底专辑名先归并再整组投票", func(t *testing.T) {
		all := []core.Obj{
			mk("a", "歌手甲", "真实专辑"),
			mk("b", "歌手乙", "真实专辑"),
			{
				"id": "c", "path": "/music/合辑/c.flac", "album_dir": "/music/合辑",
				"album": "", "album_name": "未分类专辑（合辑）", "album_id": "fallback-old",
				"artist_id": "old-artist", "artist": "歌手丙", "artist_main": "歌手丙",
			},
		}
		recs := make([]core.Obj, 0, len(all))
		for _, tr := range all {
			rec := core.CopyObj(tr)
			rec["album_artist_tag"] = "合辑艺人"
			rec["album_artist"] = "合辑艺人"
			recs = append(recs, rec)
		}
		recomputeAlbumIDsForRecs(all, recs)
		ids := map[string]bool{}
		for _, rec := range recs {
			ids[core.Str(rec["album_id"])] = true
		}
		if len(ids) != 1 {
			t.Fatalf("兜底名应先归并到目录真实专辑名、整组一个 id，实际 %d 个: %v", len(ids), ids)
		}
		for id := range ids {
			if id == "fallback-old" {
				t.Fatal("兜底名归并后 album_id 应更新为真实专辑的 id")
			}
		}
	})

	t.Run("不同目录同名互不影响", func(t *testing.T) {
		all := []core.Obj{
			mk("a", "歌手甲", "同名专辑"),
			{
				"id": "b", "path": "/music/别处/b.flac", "album_dir": "/music/别处",
				"album": "同名专辑", "album_name": "同名专辑", "album_id": "other-old",
				"artist_id": "other-artist", "artist": "歌手乙", "artist_main": "歌手乙",
			},
		}
		recs := []core.Obj{withAlbum(all[0], "改名后")}
		reid := recomputeAlbumIDsForRecs(all, recs)
		info := scan.AlbumGroupInfoOf(recs)
		if got := core.Str(recs[0]["album_id"]); got != info.AlbumID {
			t.Fatalf("album_id=%s，应为 %s", got, info.AlbumID)
		}
		if reid["other-old"] != nil {
			t.Fatalf("另一目录的曲目不应被牵连迁移: %v", reid)
		}
	})
}

package httpapi

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

// recomputeAlbumIDsForRecs 必须按扫描口径整组重算：同一 {album_dir, album_name}
// 组内投票专辑艺人后整组共享一个 album_id。回归重点：逐首拿 artist_main 会把
// 多歌手合辑按演唱者裂成 N 张单曲卡。
func TestRecomputeAlbumIDsForRecs(t *testing.T) {
	mk := func(id, main, album string) core.Obj {
		return core.Obj{
			"id":          id,
			"path":        "/music/合辑/" + id + ".flac",
			"album_dir":   "/music/合辑",
			"album":       album,
			"album_name":  album,
			"album_id":    "old-id",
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
		ids := map[string]bool{}
		for _, rec := range recs {
			ids[core.Str(rec["album_id"])] = true
		}
		if len(ids) != 1 {
			t.Fatalf("5 首不同歌手的合辑改名后应共享一个 album_id，实际裂成 %d 个: %v", len(ids), ids)
		}
		want := scan.AlbumIDForGroup(recs)
		for id := range ids {
			if id != want {
				t.Fatalf("album_id=%s，与扫描口径 %s 不一致", id, want)
			}
			if id == "old-id" {
				t.Fatal("改名后 album_id 应变化")
			}
			if !reid["old-id"][id] {
				t.Fatalf("reid 应记录 old-id → %s，实际 %v", id, reid)
			}
			if len(reid["old-id"]) != 1 {
				t.Fatalf("同一旧组只应裂出一个新 id，实际 %v", reid["old-id"])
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
		want := scan.AlbumIDForGroup(recs)
		for _, rec := range recs {
			if got := core.Str(rec["album_id"]); got != want {
				t.Fatalf("只改专辑艺人后 album_id=%s，应为 %s（否则下次扫描裂卡）", got, want)
			}
		}
		if len(reid) != 1 || !reid["old-id"][want] {
			t.Fatalf("只改专辑艺人应记录 old-id → %s，实际 %v", want, reid)
		}
	})

	t.Run("不同目录同名互不影响", func(t *testing.T) {
		all := []core.Obj{
			mk("a", "歌手甲", "同名专辑"),
			{
				"id": "b", "path": "/music/别处/b.flac", "album_dir": "/music/别处",
				"album": "同名专辑", "album_name": "同名专辑", "album_id": "other-old",
				"artist": "歌手乙", "artist_main": "歌手乙",
			},
		}
		recs := []core.Obj{withAlbum(all[0], "改名后")}
		reid := recomputeAlbumIDsForRecs(all, recs)
		want := scan.AlbumIDForGroup(recs)
		if got := core.Str(recs[0]["album_id"]); got != want {
			t.Fatalf("album_id=%s，应为 %s", got, want)
		}
		if reid["other-old"] != nil {
			t.Fatalf("另一目录的曲目不应被牵连迁移: %v", reid)
		}
	})
}

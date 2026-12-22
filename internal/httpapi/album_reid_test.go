package httpapi

import (
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// recomputeAlbumIDsForRecs 必须按扫描口径整组重算：同一 {album_dir, album_name}
// 组内投票专辑艺人后整组共享一个 album_id 及同源的 artist_id。回归重点：
// 逐首拿 artist_main 会把多歌手合辑按演唱者裂成 N 张单曲卡；只改 album_id
// 不更新 artist_id 会让「按歌手下载歌词 / 修复」漏掉这些歌。
func TestRecomputeAlbumIDsForRecs(t *testing.T) {
	mk := func(id, main, album string) map[string]any {
		return map[string]any{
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
	withAlbum := func(src map[string]any, album string) map[string]any {
		rec := core.CopyObj(src)
		rec["album"] = album
		rec["album_name"] = album
		return rec
	}

	t.Run("合辑改名整组一个id", func(t *testing.T) {
		all := []map[string]any{
			mk("a", "歌手甲", "旧合辑名"),
			mk("b", "歌手乙", "旧合辑名"),
			mk("c", "歌手丙", "旧合辑名"),
			mk("d", "歌手丁", "旧合辑名"),
			mk("e", "歌手戊", "旧合辑名"),
		}
		recs := make([]map[string]any, 0, len(all))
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
		all := []map[string]any{
			mk("a", "演唱者一", "专辑"),
			mk("b", "演唱者二", "专辑"),
		}
		recs := make([]map[string]any, 0, len(all))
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
		all := []map[string]any{
			mk("a", "歌手甲", "真实专辑"),
			mk("b", "歌手乙", "真实专辑"),
			{
				"id": "c", "path": "/music/合辑/c.flac", "album_dir": "/music/合辑",
				"album": "", "album_name": "未分类专辑（合辑）", "album_id": "fallback-old",
				"artist_id": "old-artist", "artist": "歌手丙", "artist_main": "歌手丙",
			},
		}
		recs := make([]map[string]any, 0, len(all))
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
		all := []map[string]any{
			mk("a", "歌手甲", "同名专辑"),
			{
				"id": "b", "path": "/music/别处/b.flac", "album_dir": "/music/别处",
				"album": "同名专辑", "album_name": "同名专辑", "album_id": "other-old",
				"artist_id": "other-artist", "artist": "歌手乙", "artist_main": "歌手乙",
			},
		}
		recs := []map[string]any{withAlbum(all[0], "改名后")}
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

// 独立临时库，避免污染其他测试。
func useTempLibrary(t *testing.T) {
	t.Helper()
	old, had := os.LookupEnv("TRIM_PKGVAR")
	if err := os.Setenv("TRIM_PKGVAR", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	store.InitPathsForTest()
	t.Cleanup(func() {
		if had {
			_ = os.Setenv("TRIM_PKGVAR", old)
		} else {
			_ = os.Unsetenv("TRIM_PKGVAR")
		}
		store.InitPathsForTest()
	})
}

func seedReidDB(t *testing.T) {
	t.Helper()
	if err := store.DbChange(func(_ *model.Library, ch *store.Change) {
		ch.DropTable("tracks")
		ch.SetTrack("t1", model.TrackFromObj(map[string]any{"id": "t1", "album_id": "new-album"}))
		ch.SetTrack("t2", model.TrackFromObj(map[string]any{"id": "t2", "album_id": "new-album"}))
		ch.DropTable("albums")
		ch.SetAlbum("old-album", model.AlbumFromObj(map[string]any{
			"name": "旧名", "artist": "平台官方艺人", "manual": true,
			"state": "auto", "id": "平台id",
		}))
	}); err != nil {
		t.Fatal(err)
	}
}

func reidMetaOf(t *testing.T, artistChanged bool) map[string]any {
	t.Helper()
	useTempLibrary(t)
	seedReidDB(t)
	reid := map[string]map[string]bool{"old-album": {"new-album": true}}
	recs := []model.Track{model.TrackFromObj(map[string]any{
		"id": "t1", "album_id": "new-album", "album_name": "新名", "album_artist": "新艺人",
	})}
	migrateAlbumMetaAfterReidWithRepo(library.Tracks, reid, "新名", artistChanged, recs)
	metas := albummeta.LoadAlbumMeta()
	m, ok := metas["new-album"].(map[string]any)
	if !ok {
		t.Fatalf("新 id 应有迁移后的元数据: %v", metas)
	}
	return m
}

// 卡片文字优先取 meta.artist：本次确实改了专辑艺人时必须同步，否则卡挂在
// 新歌手节点下却写着旧歌手名；未改时保留平台官方艺人名，不能被冲掉。
func TestMigrateAlbumMetaAfterReidArtist(t *testing.T) {
	t.Run("真改艺人则同步", func(t *testing.T) {
		m := reidMetaOf(t, true)
		if got := core.Str(m["artist"]); got != "新艺人" {
			t.Fatalf("改了专辑艺人后 meta.artist=%q，应为「新艺人」", got)
		}
		if core.Str(m["id"]) != "平台id" || core.Str(m["name"]) != "新名" {
			t.Fatalf("迁移应保留平台映射并更新名字: %v", m)
		}
	})
	t.Run("未改艺人保留平台官方名", func(t *testing.T) {
		m := reidMetaOf(t, false)
		if got := core.Str(m["artist"]); got != "平台官方艺人" {
			t.Fatalf("未改专辑艺人时不应覆盖 meta.artist，实际 %q", got)
		}
	})
}

// 拆分场景：旧卡仍有曲目，平台映射只能落在一边。否则同一 platform id /
// 封面 / manual 状态同时挂两张卡，版本对比按旧专辑拉列表、拆分卡显示原封面。
func seedSplitReidDB(t *testing.T, oldN, newN int) {
	t.Helper()
	tracks := map[string]any{}
	for i := 0; i < oldN; i++ {
		id := "old" + strconv.Itoa(i)
		tracks[id] = map[string]any{"id": id, "album_id": "old-album", "album_name": "旧名", "album_artist": "旧艺人"}
	}
	for i := 0; i < newN; i++ {
		id := "new" + strconv.Itoa(i)
		tracks[id] = map[string]any{"id": id, "album_id": "new-album", "album_name": "新名", "album_artist": "新艺人"}
	}
	if err := store.DbChange(func(_ *model.Library, ch *store.Change) {
		ch.DropTable("tracks")
		for id, rec := range tracks {
			if r, ok := rec.(map[string]any); ok {
				ch.SetTrack(id, model.TrackFromObj(r))
			}
		}
		ch.DropTable("albums")
		ch.SetAlbum("old-album", model.AlbumFromObj(map[string]any{
			"name": "旧名", "artist": "平台艺人", "id": "平台id", "source": "qq",
			"cover": "/covers/old.jpg", "manual": true, "state": "auto",
		}))
	}); err != nil {
		t.Fatal(err)
	}
}

func splitReidMetas(t *testing.T, oldN, newN int) (map[string]any, map[string]any) {
	t.Helper()
	useTempLibrary(t)
	seedSplitReidDB(t, oldN, newN)
	migrateAlbumMetaAfterReidWithRepo(library.Tracks, map[string]map[string]bool{"old-album": {"new-album": true}}, "新名", false, nil)
	metas := albummeta.LoadAlbumMeta()
	newMeta, ok := metas["new-album"].(map[string]any)
	if !ok {
		t.Fatalf("新 id 应有迁移后的元数据: %v", metas)
	}
	oldMeta, ok := metas["old-album"].(map[string]any)
	if !ok {
		t.Fatalf("旧 id 仍有曲目，元数据不应被删: %v", metas)
	}
	return newMeta, oldMeta
}

func TestMigrateAlbumMetaAfterReidSplitPlatform(t *testing.T) {
	platformFields := []string{"id", "source", "cover", "manual", "state"}

	t.Run("少数派新卡不继承平台映射", func(t *testing.T) {
		newMeta, oldMeta := splitReidMetas(t, 9, 1)
		if core.Str(newMeta["name"]) != "新名" {
			t.Fatalf("拆分卡应显示新名: %v", newMeta)
		}
		for _, k := range platformFields {
			if _, ok := newMeta[k]; ok {
				t.Fatalf("拆出去的卡不应继承 %s=%v（会造成同平台 id 两张卡）", k, newMeta[k])
			}
		}
		if core.Str(oldMeta["id"]) != "平台id" || core.Str(oldMeta["cover"]) == "" {
			t.Fatalf("多数派旧卡应保留平台映射: %v", oldMeta)
		}
	})

	t.Run("多数派新卡继承旧卡清平台字段", func(t *testing.T) {
		newMeta, oldMeta := splitReidMetas(t, 1, 9)
		if core.Str(newMeta["id"]) != "平台id" || core.Str(newMeta["cover"]) == "" {
			t.Fatalf("多数派新卡应继承平台映射: %v", newMeta)
		}
		for _, k := range platformFields {
			if _, ok := oldMeta[k]; ok {
				t.Fatalf("旧卡只剩少数曲目，不应再带 %s=%v", k, oldMeta[k])
			}
		}
		if core.Str(oldMeta["name"]) != "旧名" || core.Str(oldMeta["artist"]) != "平台艺人" {
			t.Fatalf("旧卡应保留展示字段供自动匹配: %v", oldMeta)
		}
	})

	t.Run("平分时映射归改名后的新卡", func(t *testing.T) {
		newMeta, oldMeta := splitReidMetas(t, 5, 5)
		if core.Str(newMeta["id"]) != "平台id" || core.Str(newMeta["cover"]) == "" {
			t.Fatalf("5/5 平分时平台映射应归新名卡: %v", newMeta)
		}
		for _, k := range platformFields {
			if _, ok := oldMeta[k]; ok {
				t.Fatalf("旧名卡不应再带 %s=%v", k, oldMeta[k])
			}
		}
	})

	// 改回原名时映射要能整份搬回，不能因为平分时归了新卡就丢掉平台映射。
	t.Run("改回原名映射搬回不丢", func(t *testing.T) {
		useTempLibrary(t)
		seedSplitReidDB(t, 5, 5)
		migrateAlbumMetaAfterReidWithRepo(library.Tracks, map[string]map[string]bool{"old-album": {"new-album": true}}, "新名", false, nil)
		if err := store.DbChange(func(_ *model.Library, ch *store.Change) {
			ch.DropTable("tracks")
			for i := 0; i < 10; i++ {
				id := "back" + strconv.Itoa(i)
				ch.SetTrack(id, model.TrackFromObj(map[string]any{"id": id, "album_id": "old-album"}))
			}
		}); err != nil {
			t.Fatal(err)
		}
		migrateAlbumMetaAfterReidWithRepo(library.Tracks, map[string]map[string]bool{"new-album": {"old-album": true}}, "旧名", false, nil)
		metas := albummeta.LoadAlbumMeta()
		oldMeta, ok := metas["old-album"].(map[string]any)
		if !ok || core.Str(oldMeta["id"]) != "平台id" || core.Str(oldMeta["cover"]) == "" {
			t.Fatalf("改回原名后平台映射应搬回旧卡: %v", metas)
		}
		if _, ok := metas["new-album"]; ok {
			t.Fatal("新卡已无曲目，元数据应被清理")
		}
	})
}

// 快速修改标签新增的演唱者是曲目级标签：写索引时必须同步 artist_main /
// artist_feat，但专辑分组键是 album_artist，不能顺手改 album_id / artist_id
// （只写勾选曲目时重算整组会把同组其余曲目留在旧 id 而当场裂卡）。
func TestApplyTrackArtistFields(t *testing.T) {
	rec := map[string]any{
		"artist": "旧演唱者", "artist_main": "旧演唱者", "artist_feat": []interface{}{},
		"album_id": "keep-album", "artist_id": "keep-group",
	}
	applyTrackArtistFields(rec, "周杰伦 feat. 林俊杰")

	if got := core.Str(rec["artist"]); got != "周杰伦 feat. 林俊杰" {
		t.Fatalf("artist=%q，应为写入值", got)
	}
	if got := core.Str(rec["artist_main"]); got != "周杰伦" {
		t.Fatalf("artist_main=%q，应为「周杰伦」", got)
	}
	feat, ok := rec["artist_feat"].([]interface{})
	if !ok || len(feat) != 1 || !strings.Contains(core.Str(feat[0]), "林俊杰") {
		t.Fatalf("artist_feat=%v，应解析出「林俊杰」", rec["artist_feat"])
	}
	if core.Str(rec["album_id"]) != "keep-album" || core.Str(rec["artist_id"]) != "keep-group" {
		t.Fatalf("改曲目演唱者不应动分组 id: %v", rec)
	}
}

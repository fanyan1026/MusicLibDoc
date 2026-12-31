package app

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/artistmeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// recomputeAlbumIDsForRecs 必须按扫描口径整组重算：同一 {album_dir, album_name}
// 组内投票专辑艺人后整组共享一个 album_id 及同源的 artist_id。回归重点：
// 逐首拿 artist_main 会把多歌手合辑按演唱者裂成 N 张单曲卡；只改 album_id
// 不更新 artist_id 会让「按歌手下载歌词 / 修复」漏掉这些歌。
func TestRecomputeAlbumIDsForRecs(t *testing.T) {
	mk := func(id, main, album string) model.Track {
		return codec.TrackFromObj(map[string]any{
			"id":          id,
			"path":        "/music/合辑/" + id + ".flac",
			"album_dir":   "/music/合辑",
			"album":       album,
			"album_name":  album,
			"album_id":    "old-album",
			"artist_id":   "old-artist",
			"artist":      main,
			"artist_main": main,
		})
	}
	withAlbum := func(src model.Track, album string) model.Track {
		rec := src.Clone()
		rec.Album = album
		rec.AlbumName = album
		return rec
	}

	t.Run("合辑改名整组一个id", func(t *testing.T) {
		all := []model.Track{
			mk("a", "歌手甲", "旧合辑名"),
			mk("b", "歌手乙", "旧合辑名"),
			mk("c", "歌手丙", "旧合辑名"),
			mk("d", "歌手丁", "旧合辑名"),
			mk("e", "歌手戊", "旧合辑名"),
		}
		recs := make([]model.Track, 0, len(all))
		for _, tr := range all {
			recs = append(recs, withAlbum(tr, "新合辑名"))
		}
		reid := recomputeAlbumIDsForRecs(all, recs)
		info := artistmeta.AlbumGroupInfoOf(recs)
		ids := map[string]bool{}
		for _, rec := range recs {
			ids[rec.AlbumID] = true
			if got := rec.ArtistID; got != info.ArtistID {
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
		all := []model.Track{
			mk("a", "演唱者一", "专辑"),
			mk("b", "演唱者二", "专辑"),
		}
		recs := make([]model.Track, 0, len(all))
		for _, tr := range all {
			rec := tr.Clone()
			rec.AlbumArtistTag = "合辑艺人"
			rec.AlbumArtist = "合辑艺人"
			recs = append(recs, rec)
		}
		reid := recomputeAlbumIDsForRecs(all, recs)
		info := artistmeta.AlbumGroupInfoOf(recs)
		for _, rec := range recs {
			if got := rec.AlbumID; got != info.AlbumID {
				t.Fatalf("只改专辑艺人后 album_id=%s，应为 %s（否则下次扫描裂卡）", got, info.AlbumID)
			}
			if got := rec.ArtistID; got != info.ArtistID {
				t.Fatalf("只改专辑艺人后 artist_id=%s，应为 %s（否则按歌手操作漏歌）", got, info.ArtistID)
			}
			if got := rec.ArtistID; got == "old-artist" {
				t.Fatal("只改专辑艺人后 artist_id 也应更新")
			}
		}
		if len(reid) != 1 || !reid["old-album"][info.AlbumID] {
			t.Fatalf("只改专辑艺人应记录 old-album → %s，实际 %v", info.AlbumID, reid)
		}
	})

	t.Run("兜底专辑名先归并再整组投票", func(t *testing.T) {
		all := []model.Track{
			mk("a", "歌手甲", "真实专辑"),
			mk("b", "歌手乙", "真实专辑"),
			codec.TrackFromObj(map[string]any{
				"id": "c", "path": "/music/合辑/c.flac", "album_dir": "/music/合辑",
				"album": "", "album_name": "未分类专辑（合辑）", "album_id": "fallback-old",
				"artist_id": "old-artist", "artist": "歌手丙", "artist_main": "歌手丙",
			}),
		}
		recs := make([]model.Track, 0, len(all))
		for _, tr := range all {
			rec := tr.Clone()
			rec.AlbumArtistTag = "合辑艺人"
			rec.AlbumArtist = "合辑艺人"
			recs = append(recs, rec)
		}
		recomputeAlbumIDsForRecs(all, recs)
		ids := map[string]bool{}
		for _, rec := range recs {
			ids[rec.AlbumID] = true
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
		all := []model.Track{
			mk("a", "歌手甲", "同名专辑"),
			codec.TrackFromObj(map[string]any{
				"id": "b", "path": "/music/别处/b.flac", "album_dir": "/music/别处",
				"album": "同名专辑", "album_name": "同名专辑", "album_id": "other-old",
				"artist_id": "other-artist", "artist": "歌手乙", "artist_main": "歌手乙",
			}),
		}
		recs := []model.Track{withAlbum(all[0], "改名后")}
		reid := recomputeAlbumIDsForRecs(all, recs)
		info := artistmeta.AlbumGroupInfoOf(recs)
		if got := recs[0].AlbumID; got != info.AlbumID {
			t.Fatalf("album_id=%s，应为 %s", got, info.AlbumID)
		}
		if reid["other-old"] != nil {
			t.Fatalf("另一目录的曲目不应被牵连迁移: %v", reid)
		}
	})
}

// 部分编辑导致整组投票变化时，同组未编辑曲目也必须返回给调用方一起保存，
// 不能只更新 recs 里的曲目而把同组 album_id 拆成新旧两个值。
func TestRecomputeAlbumIDsForRecsSyncsUneditedGroupPeers(t *testing.T) {
	mk := func(id, main, albumArtistTag string) model.Track {
		return codec.TrackFromObj(map[string]any{
			"id": id, "path": "/music/合辑/" + id + ".flac", "album_dir": "/music/合辑",
			"album": "合辑专辑", "album_name": "合辑专辑", "album_display": "合辑专辑",
			"album_artist_tag": albumArtistTag, "artist": main, "artist_main": main,
		})
	}
	all := []model.Track{
		mk("a", "歌手甲", "旧艺人"),
		mk("b", "歌手乙", "旧艺人"),
		mk("c", "歌手丙", "旧艺人"),
		mk("d", "歌手丁", "旧艺人"),
	}
	oldInfo := artistmeta.AlbumGroupInfoOf(all)
	for i := range all {
		applyAlbumGroupInfo(&all[i], oldInfo)
	}
	recs := make([]model.Track, 0, 3)
	for _, tr := range all[:3] {
		rec := tr.Clone()
		rec.AlbumArtistTag = "新艺人"
		rec.AlbumArtist = "新艺人"
		recs = append(recs, rec)
	}
	result := recomputeAlbumIDsForRecsWithPeers(all, recs)
	newAlbumID := recs[0].AlbumID
	if newAlbumID == "" || newAlbumID == oldInfo.AlbumID {
		t.Fatalf("部分编辑后组投票应变化，新 album_id=%q 旧=%q", newAlbumID, oldInfo.AlbumID)
	}
	for _, rec := range recs {
		if rec.AlbumID != newAlbumID || rec.ArtistID != recs[0].ArtistID || rec.AlbumArtist != "新艺人" {
			t.Fatalf("被编辑曲目未同步到新组：%+v", rec)
		}
	}
	if len(result.ExtraRecs) != 1 || result.ExtraRecs[0].ID != "d" {
		t.Fatalf("应返回同组未编辑曲目 d，实际 %v", result.ExtraRecs)
	}
	peer := result.ExtraRecs[0]
	if peer.AlbumID != newAlbumID || peer.ArtistID != recs[0].ArtistID || peer.AlbumArtist != "新艺人" {
		t.Fatalf("未编辑同组曲目应跟随新投票结果：%+v", peer)
	}
	if peer.IsSingle != recs[0].IsSingle || peer.AlbumArtistShare != recs[0].AlbumArtistShare {
		t.Fatalf("未编辑同组曲目共享字段应一致：peer=%+v rec=%+v", peer, recs[0])
	}
	if len(result.ExtraBases) != 1 || result.ExtraBases[0].ID != "d" || result.ExtraBases[0].AlbumID != oldInfo.AlbumID {
		t.Fatalf("未编辑同组曲目基线应保留旧值：%v", result.ExtraBases)
	}
	if len(result.Reid[oldInfo.AlbumID]) != 1 || !result.Reid[oldInfo.AlbumID][newAlbumID] {
		t.Fatalf("reid 应覆盖旧组到新 id 的迁移，实际 %v", result.Reid)
	}
	if all[3].AlbumID != oldInfo.AlbumID {
		t.Fatal("重算不应就地修改 all 里的曲库原始记录")
	}
}

// 改名离开旧组时，旧组剩余曲目的投票结果也会变化，同样需要一起同步。
func TestRecomputeAlbumIDsForRecsSyncsOldGroupAfterLeave(t *testing.T) {
	mk := func(id, main string) model.Track {
		return codec.TrackFromObj(map[string]any{
			"id": id, "path": "/music/双拼/" + id + ".flac", "album_dir": "/music/双拼",
			"album": "旧专辑", "album_name": "旧专辑", "album_display": "旧专辑",
			"artist": main, "artist_main": main,
		})
	}
	all := []model.Track{mk("a", "aaa"), mk("b", "bbb")}
	oldInfo := artistmeta.AlbumGroupInfoOf(all)
	for i := range all {
		applyAlbumGroupInfo(&all[i], oldInfo)
	}
	rec := all[0].Clone()
	rec.Album = "新专辑"
	rec.AlbumName = "新专辑"
	rec.AlbumDisplay = "新专辑"
	recs := []model.Track{rec}
	result := recomputeAlbumIDsForRecsWithPeers(all, recs)
	if recs[0].AlbumID == oldInfo.AlbumID {
		t.Fatal("改名后新组 album_id 应变化")
	}
	if len(result.ExtraRecs) != 1 || result.ExtraRecs[0].ID != "b" {
		t.Fatalf("旧组剩余曲目 b 应一起同步，实际 %v", result.ExtraRecs)
	}
	peer := result.ExtraRecs[0]
	if peer.AlbumID == oldInfo.AlbumID || peer.AlbumID == recs[0].AlbumID {
		t.Fatalf("旧组剩余曲目应重新按自身投票，album_id=%q 旧=%q 新=%q", peer.AlbumID, oldInfo.AlbumID, recs[0].AlbumID)
	}
	if peer.AlbumArtist != "bbb" || !peer.IsSingle {
		t.Fatalf("旧组只剩 b 时应按 b 归类为单曲：%+v", peer)
	}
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
		ch.SetTrack("t1", codec.TrackFromObj(map[string]any{"id": "t1", "album_id": "new-album"}))
		ch.SetTrack("t2", codec.TrackFromObj(map[string]any{"id": "t2", "album_id": "new-album"}))
		ch.DropTable("albums")
		ch.SetAlbum("old-album", codec.AlbumFromObj(map[string]any{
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
	recs := []model.Track{codec.TrackFromObj(map[string]any{
		"id": "t1", "album_id": "new-album", "album_name": "新名", "album_artist": "新艺人",
	})}
	migrateAlbumMetaAfterReidWithRepo(library.Tracks, reid, "新名", artistChanged, recs)
	metas := albummeta.LoadAlbumMeta()
	m, ok := metas["new-album"]
	if !ok {
		t.Fatalf("新 id 应有迁移后的元数据: %v", metas)
	}
	return codec.Obj(m)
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
				ch.SetTrack(id, codec.TrackFromObj(r))
			}
		}
		ch.DropTable("albums")
		ch.SetAlbum("old-album", codec.AlbumFromObj(map[string]any{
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
	newAlbum, ok := metas["new-album"]
	if !ok {
		t.Fatalf("新 id 应有迁移后的元数据: %v", metas)
	}
	oldAlbum, ok := metas["old-album"]
	if !ok {
		t.Fatalf("旧 id 仍有曲目，元数据不应被删: %v", metas)
	}
	return codec.Obj(newAlbum), codec.Obj(oldAlbum)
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
				ch.SetTrack(id, codec.TrackFromObj(map[string]any{"id": id, "album_id": "old-album"}))
			}
		}); err != nil {
			t.Fatal(err)
		}
		migrateAlbumMetaAfterReidWithRepo(library.Tracks, map[string]map[string]bool{"new-album": {"old-album": true}}, "旧名", false, nil)
		metas := albummeta.LoadAlbumMeta()
		oldAlbum, ok := metas["old-album"]
		oldMeta := codec.Obj(oldAlbum)
		if !ok || core.Str(oldMeta["id"]) != "平台id" || core.Str(oldMeta["cover"]) == "" {
			t.Fatalf("改回原名后平台映射应搬回旧卡: %v", metas)
		}
		if _, ok := metas["new-album"]; ok {
			t.Fatal("新卡已无曲目，元数据应被清理")
		}
	})
}

// 整理改标签同步只重读一首时，若它离开旧组导致旧组剩余曲目投票结果变化，
// 同步保存必须把旧组曲目一起写回，不能只刷新当前这一首。
func TestSyncLibraryIndexAfterOrganizeTagSavesOldGroupPeers(t *testing.T) {
	useTempLibrary(t)
	dir := t.TempDir()
	pa := filepath.Join(dir, "a.mp3")
	pb := filepath.Join(dir, "b.mp3")
	mk := func(id, path, main, title string) model.Track {
		return codec.TrackFromObj(map[string]any{
			"id": id, "path": path, "title": title, "name": filepath.Base(path),
			"album_dir": dir, "album": "旧专辑", "album_name": "旧专辑", "album_display": "旧专辑",
			"artist": main, "artist_main": main,
		})
	}
	tracks := []model.Track{mk("a", pa, "aaa", "A曲"), mk("b", pb, "bbb", "B曲")}
	oldInfo := artistmeta.AlbumGroupInfoOf(tracks)
	for i := range tracks {
		applyAlbumGroupInfo(&tracks[i], oldInfo)
	}
	if err := store.DbChange(func(_ *model.Library, ch *store.Change) {
		ch.DropTable("tracks")
		ch.SetTrack("a", tracks[0])
		ch.SetTrack("b", tracks[1])
		ch.DropTable("albums")
	}); err != nil {
		t.Fatal(err)
	}
	wantB := artistmeta.AlbumGroupInfoOf([]model.Track{tracks[1]})
	fresh := tracks[0].Clone()
	fresh.Album, fresh.AlbumName, fresh.AlbumDisplay = "新专辑", "新专辑", "新专辑"
	wantA := artistmeta.AlbumGroupInfoOf([]model.Track{fresh})
	svc := NewWithTracks(library.Tracks)
	if err := svc.Organize.SyncLibraryIndexAfterOrganizeTag(pa, func(cur model.Track) model.Track {
		next := cur.Clone()
		next.Album, next.AlbumName, next.AlbumDisplay = "新专辑", "新专辑", "新专辑"
		return next
	}); err != nil {
		t.Fatalf("同步索引失败：%v", err)
	}
	gotA, ok := library.Tracks.GetTrack("a")
	if !ok {
		t.Fatal("同步后缺少 a")
	}
	if gotA.AlbumID != wantA.AlbumID || gotA.AlbumName != "新专辑" {
		t.Fatalf("a 未同步到新专辑：%+v，want album_id=%s", gotA, wantA.AlbumID)
	}
	gotB, ok := library.Tracks.GetTrack("b")
	if !ok {
		t.Fatal("同步后缺少 b")
	}
	if gotB.AlbumID != wantB.AlbumID || gotB.ArtistID != wantB.ArtistID || gotB.AlbumArtist != "bbb" || !gotB.IsSingle {
		t.Fatalf("旧组剩余曲目 b 未按新投票结果保存：%+v，want album_id=%s artist_id=%s", gotB, wantB.AlbumID, wantB.ArtistID)
	}
	if gotB.Title != "B曲" {
		t.Fatalf("未编辑曲目原有其它字段应保留，title=%q", gotB.Title)
	}
}

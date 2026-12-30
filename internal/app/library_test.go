package app

// 服务层单测：投影规则（脱敏/骨架）、投影缓存命中与失效、单专辑读取。
// 曲库缓存通过实例构建器接口注入固定数据，不联网、不碰真实曲库。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/readmodel"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func fixtureLibrary() map[string]any {
	album := map[string]any{
		"id": "a1", "name": "童话", "dir": "/vol1/music/光良/a1", "path": "/vol1/music/光良/a1",
		"tracks": []interface{}{map[string]any{"id": "t1", "path": "/vol1/music/光良/a1/01.flac"}},
	}
	return map[string]any{
		"albums":  []map[string]any{album},
		"artists": []map[string]any{{"name": "光良", "albums": []map[string]any{album}}},
		"orphans": []map[string]any{{"path": "/vol1/music/orphan.flac"}},
	}
}

func withLibrary(t *testing.T, lib map[string]any) {
	t.Helper()
	old := store.LibraryCache().SetLibraryBuilder(func() store.LibraryPayload { return store.LibraryPayload(lib) })
	// 夹具只替换完整构建器；骨架构建器若继续读真实曲库，会受同包前序用例残留数据影响。
	oldSkel := store.LibraryCache().SetSkeletonBuilder(nil)
	store.LibraryCache().Reset()
	t.Cleanup(func() {
		store.LibraryCache().SetLibraryBuilder(old)
		store.LibraryCache().SetSkeletonBuilder(oldSkel)
		store.LibraryCache().Reset()
	})
}

// 投影是纯函数：返回新对象，不改入参。
func TestViewerSkeletonProjectsWithoutMutatingSource(t *testing.T) {
	src := fixtureLibrary()
	withLibrary(t, src)
	out := New().Catalog.LibrarySnapshot(true, true)
	if out == nil {
		t.Fatal("投影结果不该是 nil")
	}
	if len(out.Albums) != 1 {
		t.Fatalf("专辑数变了：%v", out.Albums)
	}
	if len(out.Albums[0].Tracks) != 0 {
		t.Fatal("骨架应剥掉 tracks")
	}
	if out.Albums[0].Dir != "" {
		t.Fatal("访客视图应剥掉 dir")
	}
	if out.Albums[0].Path != "" {
		t.Fatal("访客视图应剥掉 path")
	}
	// 入参不能被改：原对象仍带 tracks/dir。
	srcAlb := src["albums"].([]map[string]any)[0]
	if _, ok := srcAlb["tracks"]; !ok {
		t.Fatal("投影改写了入参专辑")
	}
	if readmodel.ViewerSkeletonObj(nil) != nil {
		t.Fatal("nil 曲库应原样返回 nil")
	}
}

// 同一 revision + 同一视图参数复用同一份投影；曲库失效后必须重算。
func TestLibrarySnapshotCachesProjection(t *testing.T) {
	withLibrary(t, fixtureLibrary())
	s := New()

	first := s.Catalog.LibrarySnapshot(false, true)
	again := s.Catalog.LibrarySnapshot(false, true)
	if first != again {
		t.Fatal("同参数应命中缓存，返回同一份对象")
	}

	// 换视图参数不能复用：viewer 版本和普通人版本不是同一份数据。
	other := s.Catalog.LibrarySnapshot(true, true)
	if first == other {
		t.Fatal("不同视图参数不该共用缓存")
	}

	// 曲库失效（Reset 递增代数，Revision 变化）后必须重算。
	store.LibraryCache().Reset()
	store.LibraryCache().SetLibraryBuilder(func() store.LibraryPayload { return store.LibraryPayload(fixtureLibrary()) })
	after := s.Catalog.LibrarySnapshot(false, true)
	if first == after {
		t.Fatal("曲库失效后应重新投影")
	}
}

// 写库推进 DataVersion 后首次读取也必须命中缓存：冷启动 Get 会刷新内部
// version，revision 必须在 Get 之后采样。
func TestLibrarySnapshotCacheAfterDataVersionAdvance(t *testing.T) {
	dir := t.TempDir()
	useTempConfig(t, map[string]any{"music_dirs": []interface{}{dir}})
	if err := appSaveTracks([]map[string]any{{"id": "bump", "path": filepath.Join(dir, "bump.mp3")}}, nil); err != nil {
		t.Fatalf("造曲库失败：%v", err)
	}
	t.Cleanup(func() {
		_ = store.UpdateTracksChange(func(_ map[string]model.Track, ch *store.Change) { ch.DelTrack("bump") })
	})
	withLibrary(t, fixtureLibrary())
	s := New()

	first := s.Catalog.LibrarySnapshot(false, true)
	again := s.Catalog.LibrarySnapshot(false, true)
	if first != again {
		t.Fatal("DataVersion 变化后首读应命中投影缓存")
	}
}

// HTTP 原始投影必须与类型化快照的 JSON 完全一致；先走 raw 再要类型化视图
// 时方向相反也必须复用同一份投影，并且访客视图不泄露路径。
func TestLibraryRawMatchesSnapshotJSON(t *testing.T) {
	cases := []struct {
		name                string
		viewer, skel, small bool
	}{
		{"admin-full", false, false, false},
		{"admin-skel", false, true, false},
		{"admin-skel-compact", false, true, true},
		{"viewer-full", true, false, false},
		{"viewer-skel-compact", true, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withLibrary(t, fixtureLibrary())
			s := New()
			raw := s.Catalog.LibraryRaw(tc.viewer, tc.skel, tc.small)
			_ = s.Catalog.LibraryRaw(tc.viewer, tc.skel, tc.small)
			// 同一缓存键下再请求类型化视图：必须直接复用 raw，不重新投影。
			view := s.Catalog.LibrarySnapshot(tc.viewer, tc.skel, tc.small)
			gotRaw, err := json.Marshal(raw)
			if err != nil {
				t.Fatalf("raw 序列化失败：%v", err)
			}
			gotView, err := json.Marshal(view)
			if err != nil {
				t.Fatalf("view 序列化失败：%v", err)
			}
			if string(gotRaw) != string(gotView) {
				t.Fatalf("raw 与类型化视图 JSON 不一致：\nraw=%s\nview=%s", gotRaw, gotView)
			}
			if tc.viewer && strings.Contains(string(gotRaw), "/vol1/music") {
				t.Fatalf("访客 raw 投影泄露了本地路径：%s", gotRaw)
			}
		})
	}
}

// compact 骨架与普通骨架必须各有独立缓存，且投影结果确实去掉重复字段。
func TestLibrarySnapshotCompactCacheKey(t *testing.T) {
	album := map[string]any{
		"id": "a1", "name": "专辑", "dir": "/vol1/music/a1", "path": "/vol1/music/a1",
		"track_ids": []string{"t1", "t2"}, "merged_ids": []string{"m1"},
		"tracks": []interface{}{map[string]any{"id": "t1", "path": "/vol1/music/a1/01.flac"}},
	}
	withLibrary(t, map[string]any{
		"albums":  []map[string]any{album},
		"artists": []map[string]any{{"id": "ar1", "name": "歌手", "album_ids": []string{"a1"}, "albums": []map[string]any{album}}},
	})
	s := New()
	full := s.Catalog.LibrarySnapshot(false, true)
	small := s.Catalog.LibrarySnapshot(false, true, true)
	if full == small {
		t.Fatal("compact 与非 compact 骨架不能共用缓存")
	}
	if len(full.Albums[0].TrackIDs) != 2 || len(full.Albums[0].MergedIDs) != 1 {
		t.Fatalf("普通骨架应保留 track_ids/merged_ids：%v / %v", full.Albums[0].TrackIDs, full.Albums[0].MergedIDs)
	}
	if len(full.Artists[0].AlbumIDs) != 1 || len(full.Artists[0].Albums) != 1 {
		t.Fatal("普通骨架应保留艺人 album_ids/albums")
	}
	if len(small.Albums[0].TrackIDs) != 0 || len(small.Albums[0].MergedIDs) != 0 {
		t.Fatalf("compact 骨架应去掉 track_ids/merged_ids：%v / %v", small.Albums[0].TrackIDs, small.Albums[0].MergedIDs)
	}
	if len(small.Artists[0].AlbumIDs) != 0 || len(small.Artists[0].Albums) != 0 {
		t.Fatal("compact 骨架应去掉艺人 album_ids/albums")
	}
	if small.Albums[0].ID != "a1" || small.Artists[0].Name != "歌手" {
		t.Fatal("compact 骨架应保留列表页展示字段")
	}
	if again := s.Catalog.LibrarySnapshot(false, true, true); again != small {
		t.Fatal("同参数 compact 骨架应命中缓存")
	}
}

// 骨架请求必须走专用骨架构建器，不能先触发完整曲库视图构建。
func TestLibrarySnapshotUsesSkeletonBuilder(t *testing.T) {
	oldLib := store.LibraryCache().SetLibraryBuilder(nil)
	oldSkel := store.LibraryCache().SetSkeletonBuilder(nil)
	t.Cleanup(func() {
		store.LibraryCache().SetLibraryBuilder(oldLib)
		store.LibraryCache().SetSkeletonBuilder(oldSkel)
		store.LibraryCache().Reset()
	})
	store.LibraryCache().Reset()
	fullCalls, skelCalls, lastCompact := 0, 0, false
	store.LibraryCache().SetLibraryBuilder(func() store.LibraryPayload {
		fullCalls++
		return store.LibraryPayload(fixtureLibrary())
	})
	store.LibraryCache().SetSkeletonBuilder(func(compact bool) store.LibraryPayload {
		skelCalls++
		lastCompact = compact
		album := map[string]any{
			"id": "a1", "name": "童话", "dir": "/vol1/music/光良/a1", "path": "/vol1/music/光良/a1",
			"stats": map[string]any{"tracks": 1},
		}
		return store.LibraryPayload{
			"albums":  []map[string]any{album},
			"artists": []map[string]any{{"id": "ar1", "name": "光良", "album_count": 1}},
			"orphans": []map[string]any{},
		}
	})
	s := New()
	out := s.Catalog.LibrarySnapshot(false, true, true)
	if fullCalls != 0 || skelCalls != 1 || !lastCompact {
		t.Fatalf("骨架请求不应构建完整视图：full=%d skel=%d compact=%v", fullCalls, skelCalls, lastCompact)
	}
	if out == nil || len(out.Albums) != 1 || len(out.Albums[0].Tracks) != 0 || len(out.Albums[0].TrackIDs) != 0 {
		t.Fatalf("骨架构建结果不对：%+v", out)
	}
	if again := s.Catalog.LibrarySnapshot(false, true, true); again != out || skelCalls != 1 {
		t.Fatalf("同 revision 骨架应命中缓存：calls=%d", skelCalls)
	}
	// 访客视图仍必须在骨架基础上完成脱敏，并复用同一份原始骨架。
	viewer := s.Catalog.LibrarySnapshot(true, true, true)
	if fullCalls != 0 || skelCalls != 1 {
		t.Fatalf("访客骨架不应重建原始骨架或完整视图：full=%d skel=%d", fullCalls, skelCalls)
	}
	if viewer == nil || len(viewer.Albums) != 1 || viewer.Albums[0].Dir != "" || viewer.Albums[0].Path != "" {
		t.Fatalf("访客骨架脱敏失败：%+v", viewer)
	}
}

// 单专辑：命中、缺失、访客脱敏三条路径。
func TestAlbumRead(t *testing.T) {
	withLibrary(t, fixtureLibrary())
	s := New()

	al, ok := s.Catalog.Album("a1", false)
	if !ok || al.Name != "童话" {
		t.Fatalf("应读出专辑：%v %v", al, ok)
	}
	if al.Dir == "" {
		t.Fatal("管理员视图应保留 dir")
	}

	v, ok := s.Catalog.Album("a1", true)
	if !ok {
		t.Fatal("访客也应能读到专辑")
	}
	if v.Dir != "" {
		t.Fatal("访客视图不该带 dir")
	}

	if _, ok := s.Catalog.Album("nope", false); ok {
		t.Fatal("不存在的专辑应返回 false")
	}
}

// 曲目列表入口要在访客视图里剥掉绝对路径，且脱敏只能作用于副本——
// 写回库里的记录不能被删字段。
func TestTracksViewerProjection(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "view.mp3")
	if err := os.WriteFile(audio, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	lrc := filepath.Join(dir, "view.lrc")
	if err := os.WriteFile(lrc, []byte("[00:01.00]一句\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cover := filepath.Join(dir, "cover.jpg")
	rec := map[string]any{
		"id": "t-view", "name": "歌", "path": audio, "lrc_path": lrc,
		"album_dir": dir, "cover_embedded_path": cover,
	}
	useTempConfig(t, map[string]any{"music_dirs": []interface{}{dir}})
	if err := appSaveTracks([]map[string]any{rec}, nil); err != nil {
		t.Fatalf("造曲库失败：%v", err)
	}
	t.Cleanup(func() {
		_ = store.UpdateTracksChange(func(_ map[string]model.Track, ch *store.Change) { ch.DelTrack("t-view") })
	})

	s := New()
	find := func(list []readmodel.TrackView) readmodel.TrackView {
		for _, o := range list {
			if o.ID == "t-view" {
				return o
			}
		}
		return readmodel.TrackView{}
	}

	admin := find(s.Catalog.Tracks(false))
	if admin.ID == "" || admin.Path != audio {
		t.Fatalf("管理员视图应保留 path：%+v", admin)
	}
	viewer := find(s.Catalog.Tracks(true))
	if viewer.ID == "" {
		t.Fatal("访客视图里也应列出该曲目")
	}
	if viewer.Path != "" || viewer.LrcPath != "" || viewer.AlbumDir != "" || viewer.CoverEmbeddedPath != "" {
		t.Fatalf("访客列表不该带敏感路径：%+v", viewer)
	}
	for _, k := range []string{"path", "lrc_path", "album_dir", "cover_embedded_path"} {
		if _, ok := viewJSONMap(t, viewer)[k]; ok {
			t.Fatalf("访客列表 JSON 不该带 %s：%+v", k, viewer)
		}
	}
	if viewer.Name != "歌" {
		t.Fatalf("展示字段应保留：%+v", viewer)
	}

	// 脱敏只作用于副本：库里那条记录必须还有完整路径，否则播放/后续任务全失效。
	cur := appTrackObj("t-view")
	if cur == nil || core.Str(cur["path"]) != audio || core.Str(cur["lrc_path"]) != lrc {
		t.Fatalf("脱敏改写了库里的记录：%v", cur)
	}
}

// 单专辑读取也走单条访客投影：展示字段与管理员一致，但目录/文件路径必须剥离，
// 并且不能改写缓存里的原专辑对象。
func TestAlbumViewerMatchesAdminWithoutPaths(t *testing.T) {
	withLibrary(t, fixtureLibrary())
	s := New()
	admin, ok := s.Catalog.Album("a1", false)
	if !ok {
		t.Fatal("管理员应能读到专辑")
	}
	viewer, ok := s.Catalog.Album("a1", true)
	if !ok {
		t.Fatal("访客应能读到同一张专辑")
	}
	if viewer.ID != admin.ID || viewer.Name != admin.Name || viewer.DirName != admin.DirName {
		t.Fatalf("访客与管理员展示字段应一致：viewer=%+v admin=%+v", viewer, admin)
	}
	if viewer.Dir != "" || viewer.Path != "" {
		t.Fatalf("访客单专辑不应带目录/路径：%+v", viewer)
	}
	if len(viewer.Tracks) != len(admin.Tracks) {
		t.Fatalf("曲目数不一致：viewer=%d admin=%d", len(viewer.Tracks), len(admin.Tracks))
	}
	for _, tr := range viewer.Tracks {
		if tr.Path != "" || tr.LrcPath != "" || tr.AlbumDir != "" || tr.CoverEmbeddedPath != "" {
			t.Fatalf("访客单专辑曲目不应带敏感路径：%+v", tr)
		}
		raw, err := json.Marshal(tr)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "/vol1/music") {
			t.Fatalf("访客曲目 JSON 泄露了曲库路径：%s", raw)
		}
	}
	// 管理员仍应读到原始路径，说明访客投影没有污染全局缓存。
	again, _ := s.Catalog.Album("a1", false)
	if again == nil || again.Dir == "" || len(again.Tracks) == 0 || again.Tracks[0].Path == "" {
		t.Fatalf("访客投影改写了缓存里的专辑：%+v", again)
	}
}

func viewJSONMap(t *testing.T, v any) map[string]any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("序列化视图失败：%v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("反序列化视图失败：%v", err)
	}
	return out
}

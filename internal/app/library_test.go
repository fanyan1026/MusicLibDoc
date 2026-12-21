package app

// 服务层单测：投影规则（脱敏/骨架）、投影缓存命中与失效、单专辑读取。
// 曲库缓存用 store.LibraryBuilder 注入固定数据，不联网、不碰真实曲库。

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func fixtureLibrary() core.Obj {
	album := core.Obj{
		"id": "a1", "name": "童话", "dir": "/vol1/music/光良/a1", "path": "/vol1/music/光良/a1",
		"tracks": []interface{}{core.Obj{"id": "t1", "path": "/vol1/music/光良/a1/01.flac"}},
	}
	return core.Obj{
		"albums":  []core.Obj{album},
		"artists": []core.Obj{{"name": "光良", "albums": []core.Obj{album}}},
		"orphans": []core.Obj{{"path": "/vol1/music/orphan.flac"}},
	}
}

func withLibrary(t *testing.T, lib core.Obj) {
	t.Helper()
	old := store.LibraryBuilder
	store.LibraryBuilder = func() core.Obj { return lib }
	store.LibraryCache().Reset()
	t.Cleanup(func() {
		store.LibraryBuilder = old
		store.LibraryCache().Reset()
	})
}

func mapPtr(o core.Obj) uintptr { return reflect.ValueOf(o).Pointer() }

// 投影是纯函数：返回新对象，不改入参。
func TestViewerSkeletonProjectsWithoutMutatingSource(t *testing.T) {
	src := fixtureLibrary()
	out := ViewerSkeleton(src)
	if out == nil {
		t.Fatal("投影结果不该是 nil")
	}
	albs := out["albums"].([]core.Obj)
	if len(albs) != 1 {
		t.Fatalf("专辑数变了：%v", out["albums"])
	}
	if _, ok := albs[0]["tracks"]; ok {
		t.Fatal("骨架应剥掉 tracks")
	}
	if _, ok := albs[0]["dir"]; ok {
		t.Fatal("访客视图应剥掉 dir")
	}
	if _, ok := albs[0]["path"]; ok {
		t.Fatal("访客视图应剥掉 path")
	}
	// 入参不能被改：原对象仍带 tracks/dir。
	srcAlb := src["albums"].([]core.Obj)[0]
	if _, ok := srcAlb["tracks"]; !ok {
		t.Fatal("投影改写了入参专辑")
	}
	if ViewerSkeleton(nil) != nil {
		t.Fatal("nil 曲库应原样返回 nil")
	}
}

// 同一 revision + 同一视图参数复用同一份投影；曲库失效后必须重算。
func TestLibrarySnapshotCachesProjection(t *testing.T) {
	withLibrary(t, fixtureLibrary())
	s := New()

	first := s.LibrarySnapshot(false, true)
	again := s.LibrarySnapshot(false, true)
	if mapPtr(first) != mapPtr(again) {
		t.Fatal("同参数应命中缓存，返回同一份对象")
	}

	// 换视图参数不能复用：viewer 版本和普通人版本不是同一份数据。
	other := s.LibrarySnapshot(true, true)
	if mapPtr(first) == mapPtr(other) {
		t.Fatal("不同视图参数不该共用缓存")
	}

	// 曲库失效（Reset 递增代数，Revision 变化）后必须重算。
	store.LibraryCache().Reset()
	store.LibraryBuilder = func() core.Obj { return fixtureLibrary() }
	after := s.LibrarySnapshot(false, true)
	if mapPtr(first) == mapPtr(after) {
		t.Fatal("曲库失效后应重新投影")
	}
}

// 写库推进 DataVersion 后首次读取也必须命中缓存：冷启动 Get 会刷新内部
// version，revision 必须在 Get 之后采样。
func TestLibrarySnapshotCacheAfterDataVersionAdvance(t *testing.T) {
	dir := t.TempDir()
	useTempConfig(t, core.Obj{"music_dirs": []interface{}{dir}})
	if err := library.Tracks.SaveBatch([]core.Obj{{"id": "bump", "path": filepath.Join(dir, "bump.mp3")}}, nil); err != nil {
		t.Fatalf("造曲库失败：%v", err)
	}
	t.Cleanup(func() {
		_ = store.UpdateTracksChange(func(_ map[string]model.Track, ch *store.Change) { ch.DelTrack("bump") })
	})
	withLibrary(t, fixtureLibrary())
	s := New()

	first := s.LibrarySnapshot(false, true)
	again := s.LibrarySnapshot(false, true)
	if mapPtr(first) != mapPtr(again) {
		t.Fatal("DataVersion 变化后首读应命中投影缓存")
	}
}

// 单专辑：命中、缺失、访客脱敏三条路径。
func TestAlbumRead(t *testing.T) {
	withLibrary(t, fixtureLibrary())
	s := New()

	al, ok := s.Album("a1", false)
	if !ok || core.Str(al["name"]) != "童话" {
		t.Fatalf("应读出专辑：%v %v", al, ok)
	}
	if _, ok := al["dir"]; !ok {
		t.Fatal("管理员视图应保留 dir")
	}

	v, ok := s.Album("a1", true)
	if !ok {
		t.Fatal("访客也应能读到专辑")
	}
	if _, ok := v["dir"]; ok {
		t.Fatal("访客视图不该带 dir")
	}

	if _, ok := s.Album("nope", false); ok {
		t.Fatal("不存在的专辑应返回 false")
	}
}

// 曲目读取的两条入口（列表 / 单曲）都要在访客视图里剥掉绝对路径，
// 且脱敏只能作用于副本——写回库里的记录不能被删字段。
func TestTracksAndTrackViewerProjection(t *testing.T) {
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
	rec := core.Obj{
		"id": "t-view", "name": "歌", "path": audio, "lrc_path": lrc,
		"album_dir": dir, "cover_embedded_path": cover,
	}
	useTempConfig(t, core.Obj{"music_dirs": []interface{}{dir}})
	if err := library.Tracks.SaveBatch([]core.Obj{rec}, nil); err != nil {
		t.Fatalf("造曲库失败：%v", err)
	}
	t.Cleanup(func() {
		_ = store.UpdateTracksChange(func(_ map[string]model.Track, ch *store.Change) { ch.DelTrack("t-view") })
	})

	s := New()
	find := func(list []interface{}) core.Obj {
		for _, it := range list {
			if o, ok := it.(core.Obj); ok && core.Str(o["id"]) == "t-view" {
				return o
			}
		}
		return nil
	}

	admin := find(s.Tracks(false))
	if admin == nil || core.Str(admin["path"]) != audio {
		t.Fatalf("管理员视图应保留 path：%v", admin)
	}
	viewer := find(s.Tracks(true))
	if viewer == nil {
		t.Fatal("访客视图里也应列出该曲目")
	}
	for _, k := range []string{"path", "lrc_path", "album_dir", "cover_embedded_path"} {
		if _, ok := viewer[k]; ok {
			t.Fatalf("访客列表不该带 %s：%v", k, viewer)
		}
	}
	if core.Str(viewer["name"]) != "歌" {
		t.Fatalf("展示字段应保留：%v", viewer)
	}

	one, ok := s.Track("t-view", false)
	if !ok || core.Str(one["path"]) != audio {
		t.Fatalf("管理员单曲读取应带 path：%v %v", one, ok)
	}
	oneViewer, ok := s.Track("t-view", true)
	if !ok {
		t.Fatal("访客也应能读单曲")
	}
	if _, has := oneViewer["path"]; has {
		t.Fatalf("访客单曲视图不该带 path：%v", oneViewer)
	}

	// 脱敏只作用于副本：库里那条记录必须还有完整路径，否则播放/后续任务全失效。
	cur := library.Tracks.Get("t-view")
	if cur == nil || core.Str(cur["path"]) != audio || core.Str(cur["lrc_path"]) != lrc {
		t.Fatalf("脱敏改写了库里的记录：%v", cur)
	}
	if _, ok := s.Track("nope", false); ok {
		t.Fatal("不存在的曲目应返回 false")
	}
}

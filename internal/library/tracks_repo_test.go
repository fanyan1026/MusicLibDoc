package library

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func tempLibrary(t *testing.T) {
	t.Helper()
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	store.ResetRepo()
	store.ResetDBForTest()
	t.Cleanup(func() {
		store.ResetRepo()
		store.ResetDBForTest()
	})
}

func saveLibraryRecs(t *testing.T, recs ...map[string]any) {
	t.Helper()
	if err := Tracks.SaveTracks(codec.TracksFromObj(recs), nil); err != nil {
		t.Fatalf("写库失败：%v", err)
	}
}

func getLibraryRec(t *testing.T, id string) map[string]any {
	t.Helper()
	tr, ok := Tracks.GetTrack(id)
	if !ok {
		return nil
	}
	return codec.Obj(tr)
}

func TestListGetEachReturnCopiesAndSortedOrder(t *testing.T) {
	tempLibrary(t)
	saveLibraryRecs(t,
		map[string]any{"id": "t-b", "title": "B"},
		map[string]any{"id": "t-a", "title": "A"},
	)

	list := Tracks.ListTracks()
	if len(list) != 2 || list[0].ID != "t-a" || list[1].ID != "t-b" {
		t.Fatalf("ListTracks 顺序应按键字典序：%v", list)
	}
	list[0].Title = "被调用方改坏"
	if got := core.Str(getLibraryRec(t, "t-a")["title"]); got != "A" {
		t.Fatalf("ListTracks 返回的不是副本：%q", got)
	}

	got := getLibraryRec(t, "t-b")
	got["title"] = "又被改坏"
	if core.Str(getLibraryRec(t, "t-b")["title"]) != "B" {
		t.Fatal("Get 返回的不是副本")
	}
	if getLibraryRec(t, "不存在") != nil {
		t.Fatal("不存在的 id 应返回 nil")
	}

	var ids []string
	Tracks.Each(func(rec model.Track) { ids = append(ids, rec.ID) })
	if len(ids) != 2 || ids[0] != "t-a" || ids[1] != "t-b" {
		t.Fatalf("Each 顺序错误：%v", ids)
	}
	Tracks.Each(nil) // 空回调不应 panic
}

func TestGetFallsBackToRecordIDForLegacyKey(t *testing.T) {
	tempLibrary(t)
	err := store.UpdateTracksChange(func(tracks map[string]model.Track, ch *store.Change) {
		ch.SetTrack("legacy-key", codec.TrackFromObj(map[string]any{"id": "real-id", "title": "旧键脏数据"}))
	})
	if err != nil {
		t.Fatalf("准备脏数据失败：%v", err)
	}
	got := getLibraryRec(t, "real-id")
	if core.Str(got["title"]) != "旧键脏数据" {
		t.Fatalf("键与 id 不一致时应按 id 兜底查找：%v", got)
	}
}

func TestEachDedupesSameRecordID(t *testing.T) {
	tempLibrary(t)
	err := store.UpdateTracksChange(func(tracks map[string]model.Track, ch *store.Change) {
		ch.SetTrack("k1", codec.TrackFromObj(map[string]any{"id": "same", "title": "一"}))
		ch.SetTrack("k2", codec.TrackFromObj(map[string]any{"id": "same", "title": "二"}))
	})
	if err != nil {
		t.Fatalf("准备重复记录失败：%v", err)
	}
	n := 0
	Tracks.Each(func(model.Track) { n++ })
	if n != 1 {
		t.Fatalf("同一 id 只应遍历一次，实际 %d 次", n)
	}
}

func TestLrcPathOKChecksBothPathsInsideMusicDirs(t *testing.T) {
	tempLibrary(t)
	dir := t.TempDir()
	cfg := store.LoadConfig()
	cfg["music_dirs"] = []string{dir}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("保存配置失败：%v", err)
	}
	t.Cleanup(func() {
		if !store.WaitDirCheckIdle(5 * time.Second) {
			t.Errorf("后台目录探测未在 5s 内收敛")
		}
	})
	outside := filepath.Join(t.TempDir(), "x.flac")

	cases := []struct {
		name string
		rec  map[string]any
		want bool
	}{
		{"音频在库内", map[string]any{"path": filepath.Join(dir, "a.flac")}, true},
		{"音频在库外", map[string]any{"path": outside}, false},
		{"歌词在库内", map[string]any{"path": filepath.Join(dir, "a.flac"), "lrc_path": filepath.Join(dir, "a.lrc")}, true},
		{"歌词在库外", map[string]any{"path": filepath.Join(dir, "a.flac"), "lrc_path": outside}, false},
		{"空路径", map[string]any{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Tracks.LrcPathOK(codec.TrackFromObj(tc.rec)); got != tc.want {
				t.Fatalf("LrcPathOK(%v)=%v，期望 %v", tc.rec, got, tc.want)
			}
		})
	}
	// 目录本身不是文件，但路径存在性由调用方再校验；这里只做目录归属判断。
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("临时音乐目录不可用：%v", err)
	}
}

func TestCurrentLrcPathsOnlyReturnsKnownIDs(t *testing.T) {
	tempLibrary(t)
	saveLibraryRecs(t,
		map[string]any{"id": "a", "lrc_path": "/music/a.lrc"},
		map[string]any{"id": "b"},
	)
	extra := &model.Library{Tracks: map[string]model.Track{
		"a":    codec.TrackFromObj(map[string]any{"id": "a", "lrc_path": "/new/a.lrc"}),
		"b":    codec.TrackFromObj(map[string]any{"id": "b", "lrc_path": "/new/b.lrc"}),
		"gone": codec.TrackFromObj(map[string]any{"id": "gone"}),
	}}
	got := Tracks.CurrentLrcPaths(extra)
	if len(got) != 2 || got["a"] != "/music/a.lrc" || got["b"] != "" {
		t.Fatalf("只应返回当前库仍存在的 id：%v", got)
	}
	if _, ok := got["gone"]; ok {
		t.Fatalf("当前库已删除的 id 不应出现：%v", got)
	}
}

func TestSaveBatchEmptyAndNilBase(t *testing.T) {
	tempLibrary(t)
	if err := Tracks.SaveTracks(nil, nil); err != nil {
		t.Fatalf("空批量应无操作：%v", err)
	}
	if got := MergeTrackSave(nil, codec.TrackFromObj(map[string]any{"id": "x"}), mergeTrackPtr(map[string]any{"id": "x"})); got.ID != "x" {
		t.Fatalf("无基线应直接采用任务结果：%v", got.ID)
	}
	if got := MergeTrackSave(mergeTrackPtr(map[string]any{"id": "x"}), codec.TrackFromObj(map[string]any{"id": "x"}), nil); got.ID != "x" {
		t.Fatalf("当前记录不存在时应采用任务结果：%v", got.ID)
	}
}

func TestRelocatorResetClearsCache(t *testing.T) {
	r := NewRelocator()
	r.indexes = map[string]relocIndex{"old": {byName: map[string][]string{"x": {"/x"}}}}
	r.Reset()
	if r.indexes != nil {
		t.Fatalf("Reset 未清空索引：%#v", r)
	}
}

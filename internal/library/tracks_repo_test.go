package library

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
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

func saveLibraryRecs(t *testing.T, recs ...core.Obj) {
	t.Helper()
	if err := Tracks.SaveBatch(recs, nil); err != nil {
		t.Fatalf("写库失败：%v", err)
	}
}

func TestListGetEachReturnCopiesAndSortedOrder(t *testing.T) {
	tempLibrary(t)
	saveLibraryRecs(t,
		core.Obj{"id": "t-b", "title": "B"},
		core.Obj{"id": "t-a", "title": "A"},
	)

	list := Tracks.List()
	if len(list) != 2 || core.Str(list[0]["id"]) != "t-a" || core.Str(list[1]["id"]) != "t-b" {
		t.Fatalf("List 顺序应按键字典序：%v", list)
	}
	list[0]["title"] = "被调用方改坏"
	if got := core.Str(Tracks.Get("t-a")["title"]); got != "A" {
		t.Fatalf("List 返回的不是副本：%q", got)
	}

	got := Tracks.Get("t-b")
	got["title"] = "又被改坏"
	if core.Str(Tracks.Get("t-b")["title"]) != "B" {
		t.Fatal("Get 返回的不是副本")
	}
	if Tracks.Get("不存在") != nil {
		t.Fatal("不存在的 id 应返回 nil")
	}

	var ids []string
	Tracks.Each(func(rec core.Obj) { ids = append(ids, core.Str(rec["id"])) })
	if len(ids) != 2 || ids[0] != "t-a" || ids[1] != "t-b" {
		t.Fatalf("Each 顺序错误：%v", ids)
	}
	Tracks.Each(nil) // 空回调不应 panic
}

func TestGetFallsBackToRecordIDForLegacyKey(t *testing.T) {
	tempLibrary(t)
	err := store.UpdateTracksChange(func(tracks map[string]model.Track, ch *store.Change) {
		ch.SetTrack("legacy-key", core.Obj{"id": "real-id", "title": "旧键脏数据"})
	})
	if err != nil {
		t.Fatalf("准备脏数据失败：%v", err)
	}
	got := Tracks.Get("real-id")
	if core.Str(got["title"]) != "旧键脏数据" {
		t.Fatalf("键与 id 不一致时应按 id 兜底查找：%v", got)
	}
}

func TestEachDedupesSameRecordID(t *testing.T) {
	tempLibrary(t)
	err := store.UpdateTracksChange(func(tracks map[string]model.Track, ch *store.Change) {
		ch.SetTrack("k1", core.Obj{"id": "same", "title": "一"})
		ch.SetTrack("k2", core.Obj{"id": "same", "title": "二"})
	})
	if err != nil {
		t.Fatalf("准备重复记录失败：%v", err)
	}
	n := 0
	Tracks.Each(func(core.Obj) { n++ })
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
	outside := filepath.Join(t.TempDir(), "x.flac")

	cases := []struct {
		name string
		rec  core.Obj
		want bool
	}{
		{"音频在库内", core.Obj{"path": filepath.Join(dir, "a.flac")}, true},
		{"音频在库外", core.Obj{"path": outside}, false},
		{"歌词在库内", core.Obj{"path": filepath.Join(dir, "a.flac"), "lrc_path": filepath.Join(dir, "a.lrc")}, true},
		{"歌词在库外", core.Obj{"path": filepath.Join(dir, "a.flac"), "lrc_path": outside}, false},
		{"空路径", core.Obj{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Tracks.LrcPathOK(tc.rec); got != tc.want {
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
		core.Obj{"id": "a", "lrc_path": "/music/a.lrc"},
		core.Obj{"id": "b"},
	)
	extra := &model.Library{Tracks: map[string]model.Track{
		"a":    model.TrackFromObj(core.Obj{"id": "a", "lrc_path": "/new/a.lrc"}),
		"b":    model.TrackFromObj(core.Obj{"id": "b", "lrc_path": "/new/b.lrc"}),
		"gone": model.TrackFromObj(core.Obj{"id": "gone"}),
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
	if err := Tracks.SaveBatch(nil, nil); err != nil {
		t.Fatalf("空批量应无操作：%v", err)
	}
	if got := MergeTrackSave(nil, core.Obj{"id": "x"}, core.Obj{"id": "x"}); core.Str(got["id"]) != "x" {
		t.Fatalf("无基线应直接采用任务结果：%v", got)
	}
	if got := MergeTrackSave(core.Obj{"id": "x"}, core.Obj{"id": "x"}, nil); core.Str(got["id"]) != "x" {
		t.Fatalf("当前记录不存在时应采用任务结果：%v", got)
	}
}

func TestRelocatorResetClearsCache(t *testing.T) {
	r := NewRelocator()
	r.byName = map[string][]string{"x": {"/x"}}
	r.dirKey = "old"
	r.Reset()
	if r.byName != nil || r.dirKey != "" || !r.at.IsZero() {
		t.Fatalf("Reset 未清空索引：%#v", r)
	}
}

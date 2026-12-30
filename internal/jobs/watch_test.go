package jobs

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fsnotify/fsnotify"
)

func TestMergeWatchOrphansReplacesOnlyScannedRoots(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "keep.lrc")
	oldInside := filepath.Join(root, "old.lrc")
	newInside := filepath.Join(root, "new.lrc")
	got := mergeWatchOrphansSkip([]string{oldInside, outside}, []string{newInside, outside}, []string{root}, nil)
	want := []string{newInside, outside}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("孤立歌词增量合并 = %v，应为 %v", got, want)
	}
}

func TestWatchTreeRecursiveSubscribeAndRemove(t *testing.T) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		t.Fatal(err)
	}
	defer watcher.Close()
	root := t.TempDir()
	album := filepath.Join(root, "album")
	nested := filepath.Join(album, "disc")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(root, "other")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	// 普通文件不应被当作目录订阅；watchChildren 依据 DirEntry.Type 直接跳过。
	if err := os.WriteFile(filepath.Join(root, "track.flac"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	watched := map[string]bool{}
	addWatchTree(watcher, root, watched, map[string]bool{})
	for _, p := range []string{root, album, nested, other} {
		if !watched[p] {
			t.Errorf("递归订阅遗漏目录 %s", p)
		}
	}
	removeWatchTree(watcher, album, watched)
	for _, p := range []string{album, nested} {
		if watched[p] {
			t.Errorf("删除/改名后遗留 watched 标记：%s", p)
		}
	}
	if !watched[root] || !watched[other] {
		t.Fatal("清理子目录时误删了其他监听")
	}
}

func TestApplyWatchScanTracksMergesCurrentChanges(t *testing.T) {
	base := map[string]any{"id": "a", "mtime": int64(1), "manual": map[string]any{"done": false}, "lrc_path": "/old.lrc"}
	next := core.CopyObj(base)
	next["mtime"] = int64(2)
	cur := core.CopyObj(base)
	cur["manual"] = map[string]any{"done": true, "by": "user"}
	cur["lrc_path"] = "/downloaded.lrc"
	tracks := map[string]any{"a": cur}
	applyMergedWatchTracks(tracks, map[string]any{"a": base}, map[string]map[string]any{"a": next}, nil)
	got := tracks["a"].(map[string]any)
	if got["mtime"] != int64(2) {
		t.Fatalf("扫描自身的新字段未生效：%v", got["mtime"])
	}
	if got["lrc_path"] != "/downloaded.lrc" || got["manual"].(map[string]any)["done"] != true {
		t.Fatalf("扫描提交覆盖了期间下载/人工结果：%v", got)
	}
}

// 新建的深层专辑目录必须能被识别为有效扫描根：用户"层层建目录再放文件"
// 时，补订阅前发出的文件事件会丢，只能靠重扫新目录兜底（watch.go 里
// 新建目录时 schedule(ev.Name)）。这里验证这类目录不会被 normalizeWatchRoots
// 当成库外路径过滤掉。
func TestNormalizeWatchRootsNewDeepDir(t *testing.T) {
	root := t.TempDir()
	deep := filepath.Join(root, "中文歌手", "陈楚生", "荒芜之境")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := map[string]any{"music_dirs": []interface{}{root}, "exclude_dirs": []interface{}{}}

	got := normalizeWatchRoots(cfg, []string{deep})
	if len(got) != 1 {
		t.Fatalf("新深层目录应作为唯一扫描根，得到 %v", got)
	}
	if !samePath(got[0], deep) {
		t.Fatalf("扫描根应为新建目录 %q，得到 %q", deep, got[0])
	}

	// 父目录已覆盖子目录时，子目录应被去掉，避免重复扫描。
	got2 := normalizeWatchRoots(cfg, []string{root, deep})
	if len(got2) != 1 || !samePath(got2[0], root) {
		t.Fatalf("父目录应覆盖子目录，得到 %v", got2)
	}
}

func samePath(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b)
}

// applyMergedWatchTracks 把 mergeWatchScanTracks 的结果写进内存快照，
// 与生产提交路径的应用方式一致。
func applyMergedWatchTracks(tracks, prevTracks map[string]any, next map[string]map[string]any, removeIDs []string) {
	nextIndex := map[string]any{}
	for id, rec := range next {
		nextIndex[id] = rec
	}
	merged := mergeWatchScanTracks(tracksFromObjIndex(tracks), tracksFromObjIndex(prevTracks), tracksFromObjIndex(nextIndex))
	for _, rec := range merged {
		tracks[rec.ID] = codec.Obj(rec)
	}
	for _, id := range removeIDs {
		delete(tracks, id)
	}
}

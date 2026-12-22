package jobs

// 增量扫描的「扫哪些目录 / 删哪些记录 / 怎么合并」的路径测试。
//
// 这几处判错的后果不是少扫几首：范围算宽了会误删挂载抖动目录下的曲目，
// 算窄了会把别名路径下的旧记录变成幽灵。全部用内存 map 与临时路径驱动。

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// 变化目录归一：库外路径、排除目录、重复项都要剔除，被父目录覆盖的子目录
// 也要压掉，否则一次变化会触发多轮重复扫描。
func TestNormalizeWatchRoots(t *testing.T) {
	initJobsTestData(t)
	lib := filepath.Join("vol", "lib")
	cfg := map[string]any{
		"music_dirs":   []interface{}{lib, filepath.Join(lib, "sub")},
		"exclude_dirs": []interface{}{"skip"},
	}
	dirs := []string{
		filepath.Join(lib, "album"),
		filepath.Join(lib, "album"), // 重复
		filepath.Join("vol", "outside", "album"),
		filepath.Join(lib, "skip", "album"),
		lib,
		filepath.Join(lib, "album", "cd1"),
	}
	got := normalizeWatchRoots(cfg, dirs)
	want := []string{lib}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("归一结果=%v，应为 %v（父根覆盖子目录）", got, want)
	}

	// 空 dirs = 全库兜底：返回配置里的音乐目录。
	all := normalizeWatchRoots(cfg, nil)
	if len(all) == 0 {
		t.Fatalf("空 dirs 应返回配置的音乐目录，实际 %v", all)
	}
	// 没有配置音乐目录时为空，由调用方打「没有需要扫描的变化目录」。
	if got := normalizeWatchRoots(map[string]any{}, []string{filepath.Join("vol", "x")}); len(got) != 0 {
		t.Fatalf("库外路径应全部过滤，实际 %v", got)
	}
}

func TestInAnyRoot(t *testing.T) {
	root := filepath.Join("vol", "lib")
	if inAnyRoot("", []string{root}) {
		t.Fatal("空路径应返回 false")
	}
	if !inAnyRoot(root, []string{root}) {
		t.Fatal("根目录本身应命中")
	}
	if !inAnyRoot(filepath.Join(root, "a", "b.flac"), []string{root}) {
		t.Fatal("子路径应命中")
	}
	// 单纯前缀不算包含：/vol/lib2 不在 /vol/lib 下。
	if inAnyRoot(filepath.Join("vol", "lib2", "a.flac"), []string{root}) {
		t.Fatal("前缀相同但不是子目录时不应命中")
	}
}

// 删除判定范围要剔除本次不可访问的根：挂载抖动的目录一旦参与删除判定，
// 它下面所有曲目都会被当成「文件已删除」。
func TestWatchRemovalRoots(t *testing.T) {
	roots := []string{"/vol/a", "/vol/b"}
	if got := watchRemovalRoots(roots, nil); !reflect.DeepEqual(got, roots) {
		t.Fatalf("没有坏根时应原样返回，实际 %v", got)
	}
	got := watchRemovalRoots(roots, []string{"/vol/a/"})
	if !reflect.DeepEqual(got, []string{"/vol/b"}) {
		t.Fatalf("坏根应被剔除（按 Clean 比较），实际 %v", got)
	}
}

func TestShortPathsFormatting(t *testing.T) {
	paths := []string{"/vol/a", "/vol/b", "/vol/c", "/vol/d"}
	got := shortPaths(paths, 3)
	want := []string{"a", "b", "c", "等 4 个"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("shortPaths=%v，应为 %v", got, want)
	}
	if got := shortPaths(paths[:2], 3); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("未超限时不应追加省略提示，实际 %v", got)
	}
}

// 孤立记录合并：落在扫描根内且这次真的枚举过的旧孤立项才删，
// 被跳过目录里的必须保留（下次扫到再判断）。
func TestMergeWatchOrphansSkipsProtected(t *testing.T) {
	root := filepath.Join("vol", "lib")
	current := []string{
		filepath.Join(root, "a", "gone.flac"),
		filepath.Join(root, "skip", "keep.flac"),
		filepath.Join("vol", "other", "keep2.flac"),
	}
	scanned := []string{
		filepath.Join(root, "a", "new.flac"),
		filepath.Join("vol", "other", "outside.flac"), // 不在扫描根内，忽略
	}
	got := mergeWatchOrphansSkip(current, scanned, []string{root}, []string{filepath.Join(root, "skip")})
	want := []string{
		filepath.Join(root, "a", "new.flac"),
		filepath.Join(root, "skip", "keep.flac"),
		filepath.Join("vol", "other", "keep2.flac"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("孤立记录=%v，应为 %v", got, want)
	}

	// 不传跳过目录时，扫描根内的旧记录一律视为失效。
	got = mergeWatchOrphansSkip(current, scanned, []string{root}, nil)
	if len(got) != 2 {
		t.Fatalf("扫描根内旧记录应被清掉，实际 %v", got)
	}
}

// ApplyWatchScanTracks 用「扫描开始时的快照」做三方合并：
// 扫描期间完成的人工标记不能被覆盖，removeIDs 要真的删掉。
func TestApplyWatchScanTracks(t *testing.T) {
	prev := map[string]any{
		"t1": map[string]any{"id": "t1", "path": "/lib/a.flac", "manual": false, "status": "bad"},
	}
	next := map[string]map[string]any{
		"t1": {"id": "t1", "path": "/lib/a.flac", "manual": false, "status": "ok"},
		"t2": {"id": "t2", "path": "/lib/b.flac", "status": "ok"},
	}
	// 当前库（锁内最新值）里 t1 的 manual 在扫描期间被用户改成了 true。
	tracks := map[string]any{
		"t1": map[string]any{"id": "t1", "path": "/lib/a.flac", "manual": true, "status": "bad"},
		"t2": map[string]any{"id": "t2", "path": "/lib/b.flac"},
	}
	applyMergedWatchTracks(tracks, prev, next, []string{"t2"})

	t1, _ := tracks["t1"].(map[string]any)
	if t1 == nil {
		t.Fatalf("新增/变更曲目应写回：%#v", tracks)
	}
	if core.Str(t1["status"]) != "ok" {
		t.Fatalf("任务修改的字段应采信扫描结果，实际 %#v", t1)
	}
	if b, _ := t1["manual"].(bool); !b {
		t.Fatalf("扫描期间的人工标记不能被覆盖：%#v", t1)
	}
	if _, has := tracks["t2"]; has {
		t.Fatal("removeIDs 里的曲目必须删掉（否则删文件后留下幽灵曲目）")
	}
}

// mergeWatchScanTracks 落库前必须摘掉扫描内部标记 reused，且完全没变的
// 复用曲目不写：否则监听扫描一次目录就把整根曲目连同无意义字段 upsert 一遍。
func TestMergeWatchScanTracksStripsReusedAndSkipsUnchanged(t *testing.T) {
	same := map[string]any{"id": "t1", "path": "/lib/a.flac", "title": "晴天"}
	tracks := tracksFromObjIndex(map[string]any{"t1": map[string]any{"id": "t1", "path": "/lib/a.flac", "title": "晴天"}})
	prev := tracksFromObjIndex(map[string]any{"t1": same})
	next := tracksFromObjIndex(map[string]any{
		"t1": map[string]any{"id": "t1", "path": "/lib/a.flac", "title": "晴天", "reused": true},
		"t2": map[string]any{"id": "t2", "path": "/lib/b.flac", "title": "新歌", "reused": false},
	})
	got := objIndexFromTracks(mergeWatchScanTracks(tracks, prev, next))
	if _, has := got["t1"]; has {
		t.Fatalf("未变化的复用曲目不该写库：%#v", got["t1"])
	}
	t2, ok := got["t2"].(map[string]any)
	if !ok {
		t.Fatal("新增曲目必须写库")
	}
	if _, has := t2["reused"]; has {
		t.Fatalf("内部标记 reused 不能落库：%#v", t2)
	}
}

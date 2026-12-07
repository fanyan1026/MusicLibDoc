package main

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/httpapi"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fsnotify/fsnotify"
)

func TestMergeWatchOrphansReplacesOnlyScannedRoots(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "keep.lrc")
	oldInside := filepath.Join(root, "old.lrc")
	newInside := filepath.Join(root, "new.lrc")
	got := jobs.MergeWatchOrphans([]string{oldInside, outside}, []string{newInside, outside}, []string{root})
	want := []string{newInside, outside}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("孤立歌词增量合并 = %v，应为 %v", got, want)
	}
}

// 中间文件必须被过滤，正式音频/lrc 必须放行，库外路径拒绝。
func TestIsWatchablePath(t *testing.T) {
	root := t.TempDir()
	cfg := Obj{"music_dirs": []interface{}{root}}
	mustWrite := func(rel string) string {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	audio := mustWrite("album/01.flac")
	lrc := mustWrite("album/01.lrc")
	part := mustWrite("album/01.flac.part")
	aria := mustWrite("album/x.aria2")
	hidden := mustWrite("album/.hidden.flac")
	tmp := mustWrite("album/01.tmp")

	cases := []struct {
		path string
		want bool
	}{
		{audio, true},
		{lrc, true},
		{part, false},
		{aria, false},
		{hidden, false},
		{tmp, false},
		{filepath.Join(root, "album", "cover.jpg"), false},
		{filepath.Join(t.TempDir(), "outside.flac"), false}, // 库外
	}
	for _, c := range cases {
		_, got := jobs.IsWatchablePath(c.path, cfg)
		if got != c.want {
			t.Errorf("jobs.IsWatchablePath(%q) = %v, want %v", c.path, got, c.want)
		}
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
	watched := map[string]bool{}
	jobs.AddWatchTree(watcher, root, watched, map[string]bool{})
	for _, p := range []string{root, album, nested, other} {
		if !watched[p] {
			t.Errorf("递归订阅遗漏目录 %s", p)
		}
	}
	jobs.RemoveWatchTree(watcher, album, watched)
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
	base := Obj{"id": "a", "mtime": int64(1), "manual": Obj{"done": false}, "lrc_path": "/old.lrc"}
	next := core.CopyObj(base)
	next["mtime"] = int64(2)
	cur := core.CopyObj(base)
	cur["manual"] = Obj{"done": true, "by": "user"}
	cur["lrc_path"] = "/downloaded.lrc"
	tracks := Obj{"a": cur}
	jobs.ApplyWatchScanTracks(tracks, Obj{"a": base}, map[string]Obj{"a": next}, nil)
	got := tracks["a"].(Obj)
	if got["mtime"] != int64(2) {
		t.Fatalf("扫描自身的新字段未生效：%v", got["mtime"])
	}
	if got["lrc_path"] != "/downloaded.lrc" || got["manual"].(Obj)["done"] != true {
		t.Fatalf("扫描提交覆盖了期间下载/人工结果：%v", got)
	}
}

// 目录聚合：父子目录去重，只保留最上层，且排除目录被剔除。
func TestNormalizeWatchRoots(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "album")
	deep := filepath.Join(sub, "cd1")
	for _, d := range []string{sub, deep} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cfg := Obj{
		"music_dirs":   []interface{}{root},
		"exclude_dirs": []interface{}{"@eaDir"},
	}
	got := jobs.NormalizeWatchRoots(cfg, []string{deep, sub, filepath.Join(root, "@eaDir")})
	if len(got) != 1 || got[0] != sub {
		t.Fatalf("jobs.NormalizeWatchRoots = %v, want [%s]", got, sub)
	}
	// dirs 为空 = 全库
	all := jobs.NormalizeWatchRoots(cfg, nil)
	if !reflect.DeepEqual(all, []string{root}) {
		t.Fatalf("jobs.NormalizeWatchRoots(nil) = %v, want [%s]", all, root)
	}
}

func TestInAnyRoot(t *testing.T) {
	sep := string(filepath.Separator)
	a := sep + "music" + sep + "a"
	b := sep + "music" + sep + "b"
	roots := []string{a, b}
	cases := []struct {
		path string
		want bool
	}{
		{a + sep + "01.flac", true},
		{b + sep + "sub" + sep + "02.flac", true},
		{a, true},
		{sep + "music" + sep + "abc" + sep + "01.flac", false}, // 前缀但不能误判
		{"", false},
	}
	for _, c := range cases {
		if got := jobs.InAnyRoot(c.path, roots); got != c.want {
			t.Errorf("jobs.InAnyRoot(%q) = %v, want %v", c.path, got, c.want)
		}
	}
}

// 不可访问的目录不能参与删除判定，否则挂载抖动会误删整目录曲目。
func TestWatchRemovalRoots(t *testing.T) {
	sep := string(filepath.Separator)
	a := sep + "music" + sep + "a"
	b := sep + "music" + sep + "b"
	got := jobs.WatchRemovalRoots([]string{a, b}, []string{b})
	if len(got) != 1 || got[0] != a {
		t.Fatalf("jobs.WatchRemovalRoots = %v, want [%s]", got, a)
	}
	if jobs.InAnyRoot(b+sep+"01.flac", got) {
		t.Fatalf("不可访问目录下的曲目不应进入删除范围")
	}
	if !jobs.InAnyRoot(a+sep+"01.flac", got) {
		t.Fatalf("可访问目录下的曲目应进入删除范围")
	}
	if got := jobs.WatchRemovalRoots([]string{a}, nil); len(got) != 1 || got[0] != a {
		t.Fatalf("无 BadRoots 时应原样返回：%v", got)
	}
}

// httpapi.FirstParagraph 按 rune 截断：中文不应产生乱码 replacement char。
func TestFirstParagraphUnicode(t *testing.T) {
	s := strings.Repeat("中文", 150)
	got := httpapi.FirstParagraph(s)
	if strings.ContainsRune(got, '\ufffd') {
		t.Fatalf("httpapi.FirstParagraph 产生乱码：%q", got)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("超长文本应以省略号结尾：%q", got[len(got)-10:])
	}
}

// 新建的深层专辑目录必须能被识别为有效扫描根：用户"层层建目录再放文件"
// 时，补订阅前发出的文件事件会丢，只能靠重扫新目录兜底（watch.go 里
// 新建目录时 schedule(ev.Name)）。这里验证这类目录不会被 jobs.NormalizeWatchRoots
// 当成库外路径过滤掉。
func TestNormalizeWatchRootsNewDeepDir(t *testing.T) {
	root := t.TempDir()
	deep := filepath.Join(root, "中文歌手", "陈楚生", "荒芜之境")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := Obj{"music_dirs": []interface{}{root}, "exclude_dirs": []interface{}{}}

	got := jobs.NormalizeWatchRoots(cfg, []string{deep})
	if len(got) != 1 {
		t.Fatalf("新深层目录应作为唯一扫描根，得到 %v", got)
	}
	if !samePath(got[0], deep) {
		t.Fatalf("扫描根应为新建目录 %q，得到 %q", deep, got[0])
	}

	// 父目录已覆盖子目录时，子目录应被去掉，避免重复扫描。
	got2 := jobs.NormalizeWatchRoots(cfg, []string{root, deep})
	if len(got2) != 1 || !samePath(got2[0], root) {
		t.Fatalf("父目录应覆盖子目录，得到 %v", got2)
	}
}

func samePath(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b)
}

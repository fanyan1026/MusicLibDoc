package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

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
		_, got := isWatchablePath(c.path, cfg)
		if got != c.want {
			t.Errorf("isWatchablePath(%q) = %v, want %v", c.path, got, c.want)
		}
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
	got := normalizeWatchRoots(cfg, []string{deep, sub, filepath.Join(root, "@eaDir")})
	if len(got) != 1 || got[0] != sub {
		t.Fatalf("normalizeWatchRoots = %v, want [%s]", got, sub)
	}
	// dirs 为空 = 全库
	all := normalizeWatchRoots(cfg, nil)
	if !reflect.DeepEqual(all, []string{root}) {
		t.Fatalf("normalizeWatchRoots(nil) = %v, want [%s]", all, root)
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
		if got := inAnyRoot(c.path, roots); got != c.want {
			t.Errorf("inAnyRoot(%q) = %v, want %v", c.path, got, c.want)
		}
	}
}

// 不可访问的目录不能参与删除判定，否则挂载抖动会误删整目录曲目。
func TestWatchRemovalRoots(t *testing.T) {
	sep := string(filepath.Separator)
	a := sep + "music" + sep + "a"
	b := sep + "music" + sep + "b"
	got := watchRemovalRoots([]string{a, b}, []string{b})
	if len(got) != 1 || got[0] != a {
		t.Fatalf("watchRemovalRoots = %v, want [%s]", got, a)
	}
	if inAnyRoot(b+sep+"01.flac", got) {
		t.Fatalf("不可访问目录下的曲目不应进入删除范围")
	}
	if !inAnyRoot(a+sep+"01.flac", got) {
		t.Fatalf("可访问目录下的曲目应进入删除范围")
	}
	if got := watchRemovalRoots([]string{a}, nil); len(got) != 1 || got[0] != a {
		t.Fatalf("无 BadRoots 时应原样返回：%v", got)
	}
}

// firstParagraph 按 rune 截断：中文不应产生乱码 replacement char。
func TestFirstParagraphUnicode(t *testing.T) {
	s := strings.Repeat("中文", 150)
	got := firstParagraph(s)
	if strings.ContainsRune(got, '\ufffd') {
		t.Fatalf("firstParagraph 产生乱码：%q", got)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("超长文本应以省略号结尾：%q", got[len(got)-10:])
	}
}

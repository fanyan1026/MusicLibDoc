package main

import (
	"strings"
	"testing"
)

func TestFinalizeLyricTextZhAndMeta(t *testing.T) {
	track := Obj{"title": "測試", "artist": "歌手", "album": "專輯"}
	in := "[ti:旧标题]\n[00:01.00]這是繁體歌詞\n"
	out := finalizeLyricText(track, in, LyricWriteOptions{Zh: "t2s", Bi: "std", FillMeta: true})
	if strings.Contains(out, "這是") {
		t.Fatalf("繁体未转换为简体: %s", out)
	}
	if !strings.Contains(out, "[ti:測試]") || !strings.Contains(out, "[ar:歌手]") || !strings.Contains(out, "[al:專輯]") {
		t.Fatalf("抬头未补齐: %s", out)
	}
}

func TestFinalizeBilingualMerge(t *testing.T) {
	track := Obj{"title": "Song", "artist": "Artist", "album": "Album"}
	in := "[00:01.00]Hello\n[00:01.00]你好世界\n[00:02.00]World\n[00:02.00]美丽世界\n"
	out := finalizeLyricText(track, in, LyricWriteOptions{Zh: "off", Bi: "merge", FillMeta: false})
	if !strings.Contains(out, "Hello / 你好世界") || !strings.Contains(out, "World / 美丽世界") {
		t.Fatalf("合并没有写成同一行: %s", out)
	}
	if strings.Contains(out, "[00:01.00]Hello\n[00:01.00]你好世界") {
		t.Fatalf("合并仍是两行: %s", out)
	}
}

func TestFinalizeBilingualInter(t *testing.T) {
	track := Obj{"title": "Song", "artist": "Artist", "album": "Album"}
	in := "[00:01.00]Hello\n[00:01.00]你好世界\n"
	out := finalizeLyricText(track, in, LyricWriteOptions{Zh: "off", Bi: "inter", FillMeta: false})
	if !strings.Contains(out, "[00:01.00]Hello\n[00:01.00]你好世界") {
		t.Fatalf("交错模式不是英文上/中文下: %s", out)
	}
}

func TestFinalizeBilingualStdKeepsText(t *testing.T) {
	track := Obj{"title": "Song", "artist": "Artist", "album": "Album"}
	in := "[00:01.00]你好 / Hello\n"
	out := finalizeLyricText(track, in, LyricWriteOptions{Zh: "off", Bi: "std", FillMeta: false})
	if !strings.Contains(out, "你好 / Hello") {
		t.Fatalf("标准模式不应改动原文: %s", out)
	}
}

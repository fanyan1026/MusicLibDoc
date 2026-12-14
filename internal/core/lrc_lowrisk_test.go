package core

// 歌词低危三项：句尾标签的正文、同时间戳行序、补抬头时的 CRLF 保真。

import (
	"strings"
	"testing"
)

func TestParseTextKeepsBodyWhenTagAtLineEnd(t *testing.T) {
	p := ParseText("[00:01.00]第一句\r\n第二句 [00:02.50]\r\n")
	if len(p.Entries) != 2 {
		t.Fatalf("应解析出 2 行，实际 %d", len(p.Entries))
	}
	if p.Entries[1].Text != "第二句" {
		t.Fatalf("标签在句尾时正文应为「第二句」，实际 %q", p.Entries[1].Text)
	}
	if p.Entries[0].Text != "第一句" {
		t.Fatalf("常规行正文被改坏：%q", p.Entries[0].Text)
	}
}

func TestParseTextKeepsOrderForEqualTimestamps(t *testing.T) {
	// 同一时间戳的英中双语两行必须保持源文件顺序，否则会被判「顺序错」。
	p := ParseText("[00:10.00]Hello\n[00:10.00]你好\n[00:10.00]Hola\n")
	want := []string{"Hello", "你好", "Hola"}
	for i, w := range want {
		if p.Entries[i].Text != w {
			t.Fatalf("第 %d 行应为 %q，实际 %q", i, w, p.Entries[i].Text)
		}
	}
}

func TestEnsureMetaPreservesCRLF(t *testing.T) {
	out := ensureMeta("[00:01.00]第一句\r\n[00:02.00]第二句\r\n", "歌名", "歌手")
	if strings.Count(out, "\r\n") < 3 {
		t.Fatalf("CRLF 源文件应保持 CRLF，实际 %q", out)
	}
	if strings.Contains(out, "\n\n") || strings.Contains(strings.ReplaceAll(out, "\r\n", ""), "\n") {
		t.Fatalf("不应混入裸 LF：%q", out)
	}
	if !strings.HasPrefix(out, "[ti:歌名]\r\n[ar:歌手]\r\n") {
		t.Fatalf("抬头应插在最前：%q", out)
	}
}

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

func TestEnsureMetaFullPreservesEOL(t *testing.T) {
	crlf := "[ti:歌]\r\n[00:01.00]第一句\r\n[00:02.00]第二句\r\n"
	out := ensureMetaFull(crlf, "歌", "人", "专辑")
	if !strings.HasPrefix(out, "[ti:歌]\r\n[ar:人]\r\n[al:专辑]\r\n") {
		t.Fatalf("CRLF 抬头插入位置/顺序不对：%q", out)
	}
	if strings.Contains(strings.ReplaceAll(out, "\r\n", ""), "\n") || !strings.HasSuffix(out, "\r\n") {
		t.Fatalf("CRLF 文件不应混入裸 LF 或丢末尾 CRLF：%q", out)
	}
	// 已有 [al:] 的 CRLF 文件同样保持原换行风格。
	existing := "[ti:歌]\r\n[ar:人]\r\n[al:手改]\r\n[00:01.00]词\r\n"
	if got := ensureMetaFull(existing, "歌", "人", "专辑"); got != existing {
		t.Fatalf("已有 al 的 CRLF 文件不应被改写：%q", got)
	}
	// CR-only 文件：不能拼成混合换行。
	cr := "[ti:歌]\r[00:01.00]第一句\r[00:02.00]第二句\r"
	gotCR := ensureMetaFull(cr, "歌", "人", "专辑")
	if strings.ContainsAny(gotCR, "\n") || !strings.Contains(gotCR, "[al:专辑]\r") || !strings.HasSuffix(gotCR, "\r") {
		t.Fatalf("CR-only 文件应保持 CR 换行：%q", gotCR)
	}
}

func TestEnsureMetaKeepsBodyLinesStartingWithMetaPrefix(t *testing.T) {
	in := "[ti:旧歌]\n[ar:旧人]\n[ti:正文开头][00:01.00]歌词\n"
	out := ensureMeta(in, "新歌", "新人")
	if !strings.Contains(out, "[ti:正文开头][00:01.00]歌词") {
		t.Fatalf("带时间标签的正文行不应被当成抬头删除：%q", out)
	}
	if strings.Contains(out, "[ti:旧歌]") || strings.Contains(out, "[ar:旧人]") {
		t.Fatalf("真正的旧抬头应被替换：%q", out)
	}
}

func TestParseTextNormalizesCROnly(t *testing.T) {
	p := ParseText("[00:01.00]第一句\r[00:02.00]第二句\r")
	if len(p.Entries) != 2 {
		t.Fatalf("CR-only 文件应解析出 2 行，实际 %d：%+v", len(p.Entries), p.Entries)
	}
	if p.Entries[0].Text != "第一句" || p.Entries[1].Text != "第二句" {
		t.Fatalf("CR-only 正文串行：%q / %q", p.Entries[0].Text, p.Entries[1].Text)
	}
	if p.EOL != "\r" {
		t.Fatalf("应保留源换行风格 \\r，得到 %q", p.EOL)
	}
}

func TestMathRoundHandlesNegativeAndLarge(t *testing.T) {
	if got := MathRound(-1.25, 1); got != -1.3 {
		t.Fatalf("负数应按四舍五入得到 -1.3，得到 %v", got)
	}
	if got := MathRound(1.25, 1); got != 1.3 {
		t.Fatalf("正数四舍五入异常：%v", got)
	}
	if got := MathRound(1e20, 0); got != 1e20 {
		t.Fatalf("超大值不应溢出成负数：%v", got)
	}
}

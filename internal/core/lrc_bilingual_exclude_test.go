package core

// 双语判定的排除项：假名（日文）、拼音/罗马音转写、收尾套话都不该被当成译文对。
// 另外三语组（英/中/日）要整组跳过，不能整理出「一半合并、一半分行」的混合文件。

import (
	"strings"
	"testing"
)

func TestKanaLinesAreNotChinese(t *testing.T) {
	// 「今日はいい天気」的汉字全在 cjkRe 范围内，不排假名就会被当中文行。
	if zhLine("今日はいい天気") {
		t.Fatal("含假名的行不该判定为中文行")
	}
	if zhLine("こんにちは世界") {
		t.Fatal("假名行不该判定为中文行")
	}
	if !zhLine("今天天气真好") {
		t.Fatal("纯中文行仍要判定为中文行")
	}
	text := "[00:01.00]今日はいい天気\n[00:01.00]The weather is nice today\n"
	if probs := BilingualProblems(ParseText(text).Entries, BilingualGap); len(probs) != 0 {
		t.Fatalf("日文+英文不该被当成双语对：%+v", probs)
	}
}

func TestRomanizationPairsAreExcluded(t *testing.T) {
	cases := []string{
		"[00:01.00]你好世界\n[00:01.00]Ni hao shi jie\n",
		"[00:01.00]你好世界\n[00:01.00]Ni hao / shi jie\n",
	}
	for _, text := range cases {
		if probs := BilingualProblems(ParseText(text).Entries, BilingualGap); len(probs) != 0 {
			t.Fatalf("拼音转写不该被当成译文对：%q → %+v", text, probs)
		}
	}
	// 真英文译文不能被误排除。
	if probs := BilingualProblems(ParseText("[00:01.00]你好世界\n[00:01.00]Hello world\n").Entries, BilingualGap); len(probs) != 1 {
		t.Fatalf("正常中英双行应报 1 处（中文在上），实际 %+v", probs)
	}
}

func TestClosingLinesAreNoise(t *testing.T) {
	for _, line := range []string{"谢谢收听", "感谢观看", "Thank you for listening", "谢谢收听，我们下期再见"} {
		if !IsNoiseLine(line) {
			t.Fatalf("%q 应判为噪声行", line)
		}
	}
	if IsNoiseLine("谢谢你的温柔") {
		t.Fatal("正常歌词不能被当成收尾套话")
	}
	text := "[00:01.00]谢谢收听\n[00:01.00]Thank you for listening\n"
	if probs := BilingualProblems(ParseText(text).Entries, BilingualGap); len(probs) != 0 {
		t.Fatalf("收尾套话不该报双语：%+v", probs)
	}
}

func TestTrilingualGroupSkipsMerge(t *testing.T) {
	text := "[00:01.00]Hello world\n[00:01.00]你好世界\n[00:01.00]こんにちは世界\n"
	out, changed := StandardizeBilingualMode(ParseText(text), BilingualGap, "merge")
	if changed != 0 {
		t.Fatalf("三语组应整组跳过，实际改动 %d：%q", changed, out)
	}
	if !strings.Contains(out, "你好世界") || !strings.Contains(out, "こんにちは世界") {
		t.Fatalf("跳过时原内容不能丢：%q", out)
	}
}

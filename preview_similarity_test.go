package main

import "testing"

func TestLyricSimilarityPlainVsBilingual(t *testing.T) {
	local := "It's been so long\nThat I haven't seen your face\n"
	cand := "[00:14.670]It's been so long\n[00:14.670]已经如此之久\n" +
		"[00:17.900]That I haven't seen your face\n[00:17.900]我没有见过你的面容\n"
	if got := lyricSimilarity(local, cand); got < 0.99 {
		t.Fatalf("相似度 = %.3f，期望 >= 0.99", got)
	}
	lines := len(matchScript(lyricCompareLines(local), lyricCompareLines(cand)))
	if lines != 2 {
		t.Fatalf("同语言行数 = %d，期望 2", lines)
	}
	if got := lyricLineCount(local); got != 2 {
		t.Fatalf("纯文本本地歌词行数 = %d，期望 2", got)
	}
}

func TestNormCompareLineIgnoresParenthetical(t *testing.T) {
	a := normCompareLine("It's been so long (long)")
	b := normCompareLine("It's been so long")
	if a != b {
		t.Fatalf("%q != %q", a, b)
	}
}

package jobs_test

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
)

func TestLyricSimilarityPlainVsBilingual(t *testing.T) {
	local := "It's been so long\nThat I haven't seen your face\n"
	cand := "[00:14.670]It's been so long\n[00:14.670]已经如此之久\n" +
		"[00:17.900]That I haven't seen your face\n[00:17.900]我没有见过你的面容\n"
	if got := jobs.LyricSimilarity(local, cand); got < 0.99 {
		t.Fatalf("相似度 = %.3f，期望 >= 0.99", got)
	}
	lines := len(jobs.MatchScript(jobs.LyricCompareLines(local), jobs.LyricCompareLines(cand)))
	if lines != 2 {
		t.Fatalf("同语言行数 = %d，期望 2", lines)
	}
	if got := jobs.LyricLineCount(local); got != 2 {
		t.Fatalf("纯文本本地歌词行数 = %d，期望 2", got)
	}
}

func TestLyricSimilarityIdenticalBilingual(t *testing.T) {
	text := "[00:01.00]Hello world\n[00:01.00]你好世界\n[00:02.00]Second line\n[00:02.00]第二行\n"
	if got := jobs.LyricSimilarity(text, text); got != 1 {
		t.Fatalf("相同双语歌词相似度 = %.3f，应为 1", got)
	}
	lines := jobs.LyricCompareLines(text)
	if got := len(jobs.MatchScript(lines, lines)); got != len(lines) {
		t.Fatalf("双语正文过滤后行数 = %d，应为 %d", got, len(lines))
	}
}

func TestNormCompareLineIgnoresParenthetical(t *testing.T) {
	a := jobs.NormCompareLine("It's been so long (long)")
	b := jobs.NormCompareLine("It's been so long")
	if a != b {
		t.Fatalf("%q != %q", a, b)
	}
}

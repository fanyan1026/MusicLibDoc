package core

// 真实歌词里常见的几种形态，判定结果都直接对应界面上的提示，钉住它们：
// 一、中英同行偶尔出现（不足阈值）不报——中文歌里夹一两句英文术语很常见；
// 二、成片的中英同行（足阈值）要报，否则真正的合并式译文整理不了；
// 三、英文在上、中文在下的分行是目标形态，不该报。

import "testing"

// lrcFromPairs 按 [时间]正文 拼一份 .lrc 文本。
func lrcFromPairs(pairs [][2]string) string {
	out := ""
	for _, p := range pairs {
		out += "[" + p[0] + "]" + p[1] + "\n"
	}
	return out
}

func TestInlineBilingualNeedsEnoughLines(t *testing.T) {
	// 10 行里只有 1 行是「中文 + 英文」这种混排：低于 inlineMin，不报。
	text := lrcFromPairs([][2]string{
		{"00:01.00", "第一句中文歌词"},
		{"00:02.00", "第二句中文歌词"},
		{"00:03.00", "Open the window and see 打开了那扇窗"},
		{"00:04.00", "第四句中文歌词"},
		{"00:05.00", "第五句中文歌词"},
		{"00:06.00", "第六句中文歌词"},
		{"00:07.00", "第七句中文歌词"},
		{"00:08.00", "第八句中文歌词"},
		{"00:09.00", "第九句中文歌词"},
		{"00:10.00", "第十句中文歌词"},
	})
	if probs := BilingualProblems(ParseText(text).Entries, BilingualGap); len(probs) != 0 {
		t.Fatalf("零星一处中英混排不该报双语：%+v", probs)
	}
}

func TestInlineBilingualReportsWhenPervasive(t *testing.T) {
	// 每句都是「中文 + English」混排：足阈值，必须报 inline。
	text := lrcFromPairs([][2]string{
		{"00:01.00", "Open the window and see 打开了那扇窗"},
		{"00:02.00", "Count all of the stars tonight 数遍了满天的星"},
		{"00:03.00", "Listen to the wind and breathe 听着那风声呼吸"},
		{"00:04.00", "Think of the days we had 想起了那些从前"},
		{"00:05.00", "Stay awake all of the night 整夜都没有睡着"},
		{"00:06.00", "Never let the light go out 别让那光熄灭了"},
	})
	probs := BilingualProblems(ParseText(text).Entries, BilingualGap)
	if len(probs) < 5 {
		t.Fatalf("成片的中英混排应逐条报出，实际 %+v", probs)
	}
	for _, p := range probs {
		if p.Kind != "inline" {
			t.Fatalf("同行混排应归 inline，实际 %q", p.Kind)
		}
	}
}

func TestBilingualCorrectOrderIsNotAProblem(t *testing.T) {
	// 英文在上、中文在下、同一条时间轴：这就是整理后的目标形态。
	text := lrcFromPairs([][2]string{
		{"00:01.00", "Hello world"},
		{"00:01.00", "你好世界"},
	})
	if probs := BilingualProblems(ParseText(text).Entries, BilingualGap); len(probs) != 0 {
		t.Fatalf("目标形态不该报问题：%+v", probs)
	}

	// 反过来中文在上，就是「顺序不对」，需要报出来（整理时会互换）。
	text = lrcFromPairs([][2]string{
		{"00:01.00", "你好世界"},
		{"00:01.00", "Hello world"},
	})
	probs := BilingualProblems(ParseText(text).Entries, BilingualGap)
	if len(probs) != 1 {
		t.Fatalf("中文在上应报 1 处，实际 %+v", probs)
	}
}

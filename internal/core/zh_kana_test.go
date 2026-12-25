package core

import "testing"

// 日文歌词里的汉字与中文繁体字形重叠，但日文新字体不能套中文繁简表。
func TestJapaneseTextSkipsChineseConversion(t *testing.T) {
	jp := "聞こえる 節の続き\n君の声が届く"
	if got := ToSimplified(jp); got != jp {
		t.Fatalf("含假名的日文歌词不应做繁转简：%q", got)
	}
	if got := ToTraditional(jp); got != jp {
		t.Fatalf("含假名的日文歌词不应做简转繁：%q", got)
	}
	if n, samples := CountTraditional(jp); n != 0 || len(samples) != 0 {
		t.Fatalf("日文歌词不应计为繁体字：n=%d samples=%v", n, samples)
	}
}

func TestChineseTextStillConvertsAndCountsTraditional(t *testing.T) {
	zh := "聽見生命的節奏"
	if got := ToSimplified(zh); got != "听见生命的节奏" {
		t.Fatalf("中文繁体应正常转简体：%q", got)
	}
	if n, _ := CountTraditional(zh); n < 3 {
		t.Fatalf("中文繁体应正常计数，实际 %d", n)
	}
	// 半角片假名同样识别为日文。
	if got := ToSimplified("ｷﾐの声"); got != "ｷﾐの声" {
		t.Fatalf("半角片假名文本不应做繁简转换：%q", got)
	}
}

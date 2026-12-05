package core

import "testing"

// 特殊专辑名不能产生标签不符误报。
func TestSameNameSpecialNamesNoFalsePositive(t *testing.T) {
	cases := []struct{ name, lrc, tag string }{
		{"纯数字两位", "25", "25"},
		{"纯数字一位", "1", "1"},
		{"纯数字三位", "101", "101"},
		{"纯数字四位", "1984", "1984"},
		{"数字带空格", "25 ", "25"},
		{"全角数字", "２５", "25"},
		{"音轨号加标题", "01 Hello", "Hello"},
		{"音轨号加纯数字", "01 25", "25"},
		{"数字开头英文", "7 Colors", "Colors"},
		{"纯符号感叹号", "!!!", "!!!"},
		{"纯符号星号", "***", "***"},
		{"繁简混合", "專輯25", "专辑25"},
		{"括号版与裸名", "25 (Deluxe)", "25"},
		{"方括号版与裸名", "25 [Live]", "25"},
	}
	for _, c := range cases {
		if !sameName(c.lrc, c.tag) {
			t.Errorf("%s: sameName(%q, %q) = false，应为 true", c.name, c.lrc, c.tag)
		}
	}
}

// 真正不同的专辑名不能被误判成同名，否则会清掉真实的标签不符警告。
func TestSameNameSpecialNamesNoFalseNegative(t *testing.T) {
	cases := []struct{ name, a, b string }{
		{"不同数字", "25", "26"},
		{"数字与数字后缀", "25", "25th"},
		{"数字与前导零", "25", "025"},
		{"不同纯符号", "!!!", "???"},
		{"Track前缀不等于裸数字", "Track 25", "25"},
		{"第前缀不等于裸数字", "第25", "25"},
		{"完全不同的名字", "Hello", "World"},
	}
	for _, c := range cases {
		if sameName(c.a, c.b) {
			t.Errorf("%s: sameName(%q, %q) = true，应为 false", c.name, c.a, c.b)
		}
	}
}

// 艺人名含 & / 、 且每段很短时不能误报（先整体比再拆分比）。
func TestMetaMismatchArtistWithSeparators(t *testing.T) {
	cases := []struct{ name, lrcArtist, tagArtist string }{
		{"含&单字符", "A&B", "A&B"},
		{"含/单字符", "A/B", "A/B"},
		{"含顿号单字", "周、李", "周、李"},
		{"含&长名", "Simon & Garfunkel", "Simon & Garfunkel"},
	}
	for _, c := range cases {
		p := Parsed{Meta: map[string]string{"ar": c.lrcArtist}}
		if got := metaMismatch(p, "", c.tagArtist, ""); len(got) != 0 {
			t.Errorf("%s: metaMismatch(%q, %q) = %v，不应有警告", c.name, c.lrcArtist, c.tagArtist, got)
		}
	}
	// 真不同仍要报警。
	p := Parsed{Meta: map[string]string{"ar": "A&B"}}
	if got := metaMismatch(p, "", "A&C", ""); len(got) != 1 {
		t.Errorf("演唱者 A&B 与标签 A&C 应报一条不符，实际 %v", got)
	}
}

// 端到端：特殊专辑名不应产生「LRC 抬头专辑与标签不符」警告。
func TestMetaMismatchSpecialAlbumNames(t *testing.T) {
	cases := []struct{ name, lrcAlbum, tagAlbum string }{
		{"纯数字", "25", "25"},
		{"音轨号加数字", "01 25", "25"},
		{"纯符号", "!!!", "!!!"},
		{"全角数字", "２５", "25"},
	}
	for _, c := range cases {
		p := Parsed{Meta: map[string]string{"al": c.lrcAlbum}}
		if got := metaMismatch(p, "", "", c.tagAlbum); len(got) != 0 {
			t.Errorf("%s: metaMismatch(%q, %q) = %v，不应有警告", c.name, c.lrcAlbum, c.tagAlbum, got)
		}
	}
	// 真不同仍要报警。
	p := Parsed{Meta: map[string]string{"al": "25"}}
	if got := metaMismatch(p, "", "", "26"); len(got) != 1 {
		t.Errorf("专辑 25 与标签 26 应报一条不符，实际 %v", got)
	}
}

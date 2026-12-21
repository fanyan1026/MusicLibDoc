package naming

import "testing"

func TestCleanAlbumNameKeepsVersionParentheses(t *testing.T) {
	cases := []struct{ in, want string }{
		{"2005 - 十一月的萧邦", "十一月的萧邦"},
		{"专辑 [FLAC]", "专辑"},
		{"1989 (Taylor's Version)", "1989 (Taylor's Version)"},
		{"未分类专辑（夜曲）", "未分类专辑（夜曲）"},
	}
	for _, c := range cases {
		if got := CleanAlbumName(c.in); got != c.want {
			t.Errorf("CleanAlbumName(%q)=%q，应为 %q", c.in, got, c.want)
		}
	}
}

func TestNumeralToDigits(t *testing.T) {
	cases := []struct{ in, want string }{
		{"第十一章", "第11章"},
		{"二十", "20"},
		{"十", "10"},
		{"一", "一"},
	}
	for _, c := range cases {
		if got := NumeralToDigits(c.in); got != c.want {
			t.Errorf("NumeralToDigits(%q)=%q，应为 %q", c.in, got, c.want)
		}
	}
}

func TestNormArtistKey(t *testing.T) {
	if got := NormArtistKey(" S.H.E. "); got != "she" {
		t.Fatalf("NormArtistKey=%q，应为 she", got)
	}
	if NormArtistKey("周杰伦") != NormArtistKey(" 周杰伦 ") {
		t.Fatal("大小写/空格归一不一致")
	}
}

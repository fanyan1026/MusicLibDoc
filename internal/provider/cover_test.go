package provider

// 平台名归一：元数据里存的是「网易云」「QQ音乐」，不能只认内部代号。

import "testing"

func TestCoverKindAcceptsChineseNames(t *testing.T) {
	cases := map[string]string{
		"netease":  "netease",
		"网易云":      "netease",
		"网易云音乐":    "netease",
		"qq":       "qq",
		"QQ音乐":     "qq",
		"qqmusic":  "qq",
		"QQ Music": "qq",
		"lrclib":   "",
		"":         "",
		"酷狗":       "",
	}
	for in, want := range cases {
		if got := coverKind(in); got != want {
			t.Fatalf("coverKind(%q) = %q，想要 %q", in, got, want)
		}
	}
}

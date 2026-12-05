package core

import (
	"strings"
	"testing"
)

// 纯数字专辑名（如 Adele《25》）不能被 nameKey 的音轨号剥离逻辑掏空，
// 否则 LRC [al:25] 与音频标签 25 会被误判为不一致，扫描反复报 tag_mismatch。
func TestSameNameNumericOnlyAlbum(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"25", "25", true},
		{"01 Hello", "Hello", true}, // 音轨号前缀原有语义不能丢
		{"25", "26", false},
		{"25", "", false},
	}
	for _, c := range cases {
		if got := sameName(c.a, c.b); got != c.want {
			t.Errorf("sameName(%q,%q)=%v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestMetaMismatchNumericOnlyAlbum(t *testing.T) {
	p := Parsed{Meta: map[string]string{
		"ti": "Hello", "ar": "Adele", "al": "25",
	}}
	if got := MetaMismatch(p, "Hello", "Adele", "25"); len(got) != 0 {
		t.Fatalf("同名纯数字专辑不应报不符，实际：%v", got)
	}
	got := MetaMismatch(p, "Hello", "Adele", "26")
	if len(got) == 0 || !containsStr(got, "LRC 抬头专辑") {
		t.Fatalf("不同专辑名仍应报不符，实际：%v", got)
	}
}

func containsStr(list []string, sub string) bool {
	for _, s := range list {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

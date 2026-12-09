package core

import (
	"strings"
	"testing"
)

// BCP-47 变体要归一到支持的 locale，不能静默拿到空表。
func TestNormalizeZHLocale(t *testing.T) {
	cases := map[string]string{
		"zh-Hant":    "zh-hant",
		"zh-Hant-TW": "zh-tw",
		"zh_TW":      "zh-tw",
		"zh-HK":      "zh-hk",
		"zh-Hans-CN": "zh-cn",
		"zh-CN":      "zh-cn",
	}
	for in, want := range cases {
		if got := normalizeZHLocale(in); got != want {
			t.Fatalf("%s 应归一为 %q，实际 %q", in, want, got)
		}
	}
	if normalizeZHLocale("en-US") != "" {
		t.Fatal("非中文 locale 应返回空")
	}
}

// 繁体样本在 zh-Hant / zh-Hant-TW 下都要真正转换，而不是原样返回。
func TestZHConvertLocaleVariants(t *testing.T) {
	simp := "台湾"
	if got := zhConvert(simp, "zh-hant"); got == simp {
		t.Fatalf("zh-hant 应能转换，实际原样返回：%s", got)
	}
	a := zhConvert(simp, "zh-Hant")
	b := zhConvert(simp, "zh-Hant-TW")
	if a == simp || b == simp {
		t.Fatalf("BCP-47 变体不应静默不转换：%s / %s", a, b)
	}
}

// CountTraditional 逐 rune 判断，不能再被长度变化带偏。
func TestCountTraditionalPerRune(t *testing.T) {
	n, samples := CountTraditional("臺灣")
	if n != 2 {
		t.Fatalf("臺灣 应计 2 个繁体字，实际 %d（样例 %v）", n, samples)
	}
	if len(samples) != 2 || !strings.Contains(strings.Join(samples, ""), "臺") {
		t.Fatalf("样例应含 臺/灣，实际 %v", samples)
	}
	// 简繁混写：只数繁体那几个。
	n2, _ := CountTraditional("我爱臺灣")
	if n2 != 2 {
		t.Fatalf("简繁混写应只计 2 个，实际 %d", n2)
	}
}

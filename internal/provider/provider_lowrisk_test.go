package provider

// 酷狗/酷我低危项：候选挑原版、搜索 limit 不吃名额、MUSIC_ 前缀、秒数进位。

import (
	"strings"
	"testing"
)

func TestPickKugouCandidateSkipsLiveAndInstrumental(t *testing.T) {
	cands := []kugouCandidate{
		{ID: "live-1", AccessKey: "k1", Song: "晴天 (Live)"},
		{ID: "inst-1", AccessKey: "k2", Song: "晴天 伴奏"},
		{ID: "studio-1", AccessKey: "k3", Song: "晴天"},
	}
	got := pickKugouCandidate(cands)
	if got.ID != "studio-1" {
		t.Fatalf("应挑原版 studio-1，实际 %q", got.ID)
	}
	// 全是变体时不要空转：仍要返回一条可用的。
	allVariant := []kugouCandidate{{ID: "a", AccessKey: "k", Song: "晴天 live"}, {ID: "b", AccessKey: "k2", Song: "晴天 remix"}}
	if pickKugouCandidate(allVariant).ID != "a" {
		t.Fatalf("全是变体时应回落第一条")
	}
}

func TestKuwoRidStripsPrefixAfterTrim(t *testing.T) {
	cases := map[string]string{
		"MUSIC_123":   "123",
		"  MUSIC_456": "456",
		"MUSIC_789  ": "789",
		"  " + "000":  "000",
		"":            "",
	}
	for in, want := range cases {
		if got := kuwoRid(in); got != want {
			t.Fatalf("kuwoRid(%q) = %q，期望 %q", in, got, want)
		}
	}
}

func TestKuwoLRCRoundsSixtySeconds(t *testing.T) {
	list := []struct {
		Line string `json:"lineLyric"`
		Time string `json:"time"`
	}{{Line: "末行", Time: "59.996"}}
	out := kuwoLRC(list)
	if strings.Contains(out, "[00:60") {
		t.Fatalf("秒位不应 >= 60：%q", out)
	}
	if !strings.HasPrefix(out, "[01:00.00]") {
		t.Fatalf("59.996 应进位成 1 分整，实际 %q", out)
	}
}

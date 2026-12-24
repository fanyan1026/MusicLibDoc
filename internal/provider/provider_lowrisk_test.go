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

// ASCII 变体标记按词边界判断：Alive / Deliver / Oliver 不能被当成 live，
// 否则候选里真伴奏与原版同被判变体时会错误回落第一条伴奏。
func TestKugouVariantASCIIWordBoundary(t *testing.T) {
	for _, s := range []string{"Alive", "Deliver", "Oliver", "Adjust"} {
		if kugouIsVariant(s) {
			t.Errorf("%q 不应被判为变体", s)
		}
	}
	for _, s := range []string{"晴天 (Live)", "晴天 Live版", "Live2024", "晴天 Remix", "DJ版", "Instrumental", "晴天 伴奏"} {
		if !kugouIsVariant(s) {
			t.Errorf("%q 应被判为变体", s)
		}
	}
	got := pickKugouCandidate([]kugouCandidate{
		{ID: "accompaniment", AccessKey: "k1", Song: "晴天 (伴奏)"},
		{ID: "alive", AccessKey: "k2", Song: "Alive"},
	})
	if got.ID != "alive" {
		t.Fatalf("伴奏后面的 Alive 应被认成原版，实际 %q", got.ID)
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

func TestKuwoLRCSkipsInvalidTimeRows(t *testing.T) {
	list := []struct {
		Line string `json:"lineLyric"`
		Time string `json:"time"`
	}{
		{Line: "好行", Time: "1.5"},
		{Line: "坏行1", Time: ""},
		{Line: "坏行2", Time: "NaN"},
		{Line: "坏行3", Time: "99999999"},
		{Line: "好行2", Time: "2.0"},
	}
	out, skipped := kuwoLRCBuild(list)
	if skipped != 3 {
		t.Fatalf("应跳过 3 行坏时间，实际 %d", skipped)
	}
	if strings.Contains(out, "坏行") || strings.Contains(out, "[00:00.00]") {
		t.Fatalf("坏行不应折成 0 秒写入：%q", out)
	}
	if out != "[00:01.50]好行\n[00:02.00]好行2" {
		t.Fatalf("有效行输出不对：%q", out)
	}
	if onlyBad, _ := kuwoLRCBuild([]struct {
		Line string `json:"lineLyric"`
		Time string `json:"time"`
	}{{Line: "坏", Time: "oops"}}); onlyBad != "" {
		t.Fatalf("全是坏行时应返回空：%q", onlyBad)
	}
}

package jobs

// 「平台成绩单」的文案与阈值测试：提示错了会让人去改一条其实没问题的 Cookie。

import (
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/provider"
)

func snap(t *testing.T, redirect, rate, anonym int, sources map[string]provider.RunStatsSourceSnapshot) *provider.RunStatsSnapshot {
	t.Helper()
	return &provider.RunStatsSnapshot{Sources: sources, Redirect: redirect, RateLimit: rate, NoCookieUsed: anonym}
}

func TestSourceStatLinesFormatting(t *testing.T) {
	out := sourceStatLines(snap(t, 2, 7, 1, map[string]provider.RunStatsSourceSnapshot{
		"网易云": {Search: 24, SearchEmpty: 6, LyricFail: 2, LyricEmpty: 5},
	}))
	for _, want := range []string{"网易云 检索 24 次（空 6）", "取词失败 2", "空正文 5", "跳转/风控 2 次", "限流 429 7 次", "改用匿名请求成功 1 次"} {
		if !strings.Contains(out, want) {
			t.Fatalf("汇总缺少 %q：%s", want, out)
		}
	}
}

// 一个源都没问到（例如全部平台关闭）也要给出可读结论，不能是空串。
func TestSourceStatLinesWithoutSources(t *testing.T) {
	if got := sourceStatLines(snap(t, 0, 0, 0, map[string]provider.RunStatsSourceSnapshot{})); got != "未发起检索" {
		t.Fatalf("无源时文案 = %q", got)
	}
}

func TestCookieHintThresholds(t *testing.T) {
	if got := cookieHint(snap(t, 1, 2, 0, map[string]provider.RunStatsSourceSnapshot{})); got != "" {
		t.Fatalf("低于阈值不该提示，实际 %q", got)
	}
	if got := cookieHint(snap(t, 1, 0, 2, map[string]provider.RunStatsSourceSnapshot{})); !strings.Contains(got, "Cookie 已失效") {
		t.Fatalf("匿名降级提示不对：%q", got)
	}
	if got := cookieHint(snap(t, 5, 0, 0, map[string]provider.RunStatsSourceSnapshot{})); !strings.Contains(got, "跳转/风控 5 次") {
		t.Fatalf("风控提示不对：%q", got)
	}
	if got := cookieHint(snap(t, 0, 6, 0, map[string]provider.RunStatsSourceSnapshot{})); !strings.Contains(got, "限流 6 次") {
		t.Fatalf("限流提示不对：%q", got)
	}
}

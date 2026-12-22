package jobs

// 任务收尾的「平台成绩单」。
//
// 账号体检（CookieHealth）只能回答「这条 Cookie 现在还有效吗」，看不到「返回 200 但没有歌词」
// 这类版权限制，也看不到跑到一半才被风控。这里把一次任务里各源的真实请求结果汇总成一行，
// 让「跑了但没取到」从日志里的零散 warn 变成看得懂的结论。

import (
	"fmt"
	"sort"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
)

// recordSourceStats 把统计写进任务摘要并落一条日志；这一趟没发平台请求就什么都不做。
func (j *Job) recordSourceStats() {
	snap := provider.RunStatsFrom(j.Context()).Snapshot()
	if snap == nil {
		return
	}
	// 结构化的那份留给以后做筛选/导出；界面现在读的是下面那行日志（任务详情会渲染 logs）。
	j.AddSummary("source_stats", snap)
	j.Logf("INFO", "平台请求汇总："+sourceStatLines(snap))
	if hint := cookieHint(snap); hint != "" {
		j.Logf("WARN", hint)
	}
}

// sourceStatLines 把快照拼成「网易云 检索 24 次（空 6）· 取词失败 2 · 空正文 5；…」。
func sourceStatLines(snap map[string]any) string {
	src, _ := snap["sources"].(map[string]any)
	names := make([]string, 0, len(src))
	for n := range src {
		names = append(names, n)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names)+1)
	for _, n := range names {
		s, _ := src[n].(map[string]any)
		parts = append(parts, fmt.Sprintf("%s 检索 %d 次（空 %d）· 取词失败 %d · 空正文 %d",
			n, countOf(s["search"]), countOf(s["search_empty"]),
			countOf(s["lyric_fail"]), countOf(s["lyric_empty"])))
	}
	if len(parts) == 0 {
		parts = append(parts, "未发起检索")
	}
	tail := make([]string, 0, 3)
	if n := countOf(snap["redirect"]); n > 0 {
		tail = append(tail, fmt.Sprintf("跳转/风控 %d 次", n))
	}
	if n := countOf(snap["rate_limit"]); n > 0 {
		tail = append(tail, fmt.Sprintf("限流 429 %d 次", n))
	}
	if n := countOf(snap["no_cookie_used"]); n > 0 {
		tail = append(tail, fmt.Sprintf("改用匿名请求成功 %d 次", n))
	}
	out := strings.Join(parts, "；")
	if len(tail) > 0 {
		out += "。" + strings.Join(tail, "、")
	}
	return out
}

// cookieHint 只在「本次失败明显集中在账号/限流上」时给一句可执行的提示，避免每趟都刷警告。
func cookieHint(snap map[string]any) string {
	anonym := countOf(snap["no_cookie_used"])
	limit := countOf(snap["rate_limit"])
	redirect := countOf(snap["redirect"])
	if anonym == 0 && limit < 5 && redirect < 3 {
		return ""
	}
	switch {
	case anonym > 0 && redirect > 0:
		return fmt.Sprintf("本次有 %d 次带 Cookie 被拒、改用匿名请求成功：Cookie 已失效，建议去设置页体检后重填", anonym)
	case anonym > 0:
		return fmt.Sprintf("本次有 %d 次带 Cookie 失败后改用匿名请求成功，结论可能少了官方译文：Cookie 可能失效", anonym)
	case redirect >= 3:
		return fmt.Sprintf("本次跳转/风控 %d 次，连续命中通常意味着 Cookie 失效或被平台加强风控，建议去设置页体检", redirect)
	default:
		return fmt.Sprintf("本次被限流 %d 次，任务可能个别曲目没取到；若持续出现请检查 Cookie 与请求间隔", limit)
	}
}

// countOf 读快照里的计数（JSON round-trip 后可能是 float64）。
func countOf(v interface{}) int { return int(core.NumOr(v, 0)) }

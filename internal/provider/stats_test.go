package provider

// 统计快照的单元测试：这些数字最终会变成任务日志里的一行结论，错一位就是误导。

import (
	"context"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestRunStatsSnapshotEmpty(t *testing.T) {
	if got := NewRunStats().Snapshot(); got != nil {
		t.Fatalf("空统计应返回 nil，实际 %v", got)
	}
	var nilStats *RunStats
	if got := nilStats.Snapshot(); got != nil {
		t.Fatalf("nil 统计应返回 nil，实际 %v", got)
	}
}

func TestRunStatsCountsBySource(t *testing.T) {
	ctx := WithRunStats(context.Background())
	countSearch(ctx, "网易云", 3)
	countSearch(ctx, "网易云", 0)
	countLyric(ctx, "网易云", false) // 请求失败
	countLyric(ctx, "网易云", true)  // 200 但空正文
	countHTTP(ctx, "rate")
	countHTTP(ctx, "nocookie")
	snap := statsOf(ctx).Snapshot()
	if snap == nil {
		t.Fatalf("有计数时不该返回 nil")
	}
	src, _ := snap["sources"].(Obj)
	s, _ := src["网易云"].(Obj)
	if core.NumOr(s["search"], 0) != 2 || core.NumOr(s["search_empty"], 0) != 1 {
		t.Fatalf("检索计数不对：%v", s)
	}
	if core.NumOr(s["lyric_fail"], 0) != 1 || core.NumOr(s["lyric_empty"], 0) != 1 {
		t.Fatalf("取词计数不对：%v", s)
	}
	if core.NumOr(snap["rate_limit"], 0) != 1 || core.NumOr(snap["no_cookie_used"], 0) != 1 {
		t.Fatalf("全局计数不对：%v", snap)
	}
}

// 没有挂统计的 ctx 上调用不能 panic：预览、探测这些一次性路径用的就是裸 ctx。
func TestRunStatsNoopWithoutContext(t *testing.T) {
	ctx := context.Background()
	countSearch(ctx, "QQ音乐", 0)
	countLyric(ctx, "QQ音乐", true)
	countHTTP(ctx, "redirect")
	if got := statsOf(ctx); got != nil {
		t.Fatalf("裸 ctx 不应被写入统计：%v", got.Snapshot())
	}
	if got := NewRunStats().Total(); got != 0 {
		t.Fatalf("空统计总数应为 0，实际 %d", got)
	}
}

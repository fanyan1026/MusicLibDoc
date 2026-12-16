package provider

// 统计快照的单元测试：这些数字最终会变成任务日志里的一行结论，错一位就是误导。

import (
	"context"
	"errors"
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
	countSearch(ctx, "网易云")
	countSearch(ctx, "网易云")
	countSearchEmpty(ctx, "网易云") // 其中一个变体没候选
	countLyricFail(ctx, "网易云")
	countLyricEmpty(ctx, "网易云")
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
	if got := statsOf(ctx).Total(); got != 7 {
		t.Fatalf("总数应含检索与空结果共 7，实际 %d", got)
	}
}

// 回归：取正文成功且有正文时不能记进任何失败桶。
// 早先的实现用 (empty bool) 参数，把「err==nil 且正文非空」判成了失败，
// 成绩单里的「取词失败」等于「成功数 + 真失败数」。
func TestEnsureLyricExCountsSuccessQuiet(t *testing.T) {
	saved := sources
	defer func() { sources = saved }()
	sources = []*Source{{
		Name:  "fake",
		Label: "网易云",
		Lyric: func(cfg Obj, id string) (string, error) {
			switch id {
			case "ok":
				return "歌词正文", nil
			case "empty":
				return "", nil
			default:
				return "", errors.New("404")
			}
		},
	}}

	ctx := WithRunStats(context.Background())
	cfg, done := WithCtx(Obj{}, ctx)
	defer done()
	for _, id := range []string{"ok", "ok", "empty", "boom"} {
		c := &Candidate{Source: "网易云", ID: id}
		EnsureLyricEx(cfg, c)
	}
	src, _ := statsOf(ctx).Snapshot()["sources"].(Obj)
	s, _ := src["网易云"].(Obj)
	// 两首正常取到不该出现在计数里，应只剩 1 次空正文 + 1 次报错。
	if core.NumOr(s["lyric_fail"], 0) != 1 || core.NumOr(s["lyric_empty"], 0) != 1 {
		t.Fatalf("成功取词被误记：%v", s)
	}
}

// 没有挂统计的 ctx 上调用不能 panic：预览、探测这些一次性路径用的就是裸 ctx。
func TestRunStatsNoopWithoutContext(t *testing.T) {
	ctx := context.Background()
	countSearch(ctx, "QQ音乐")
	countSearchEmpty(ctx, "QQ音乐")
	countLyricEmpty(ctx, "QQ音乐")
	countHTTP(ctx, "redirect")
	if got := statsOf(ctx); got != nil {
		t.Fatalf("裸 ctx 不应被写入统计：%v", got.Snapshot())
	}
	if got := NewRunStats().Total(); got != 0 {
		t.Fatalf("空统计总数应为 0，实际 %d", got)
	}
}

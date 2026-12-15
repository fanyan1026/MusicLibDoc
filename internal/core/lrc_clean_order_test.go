package core

// 清理时间轴要按时间排，但不能把同一时间戳的双语行对调：
// 不稳定排序下实测 20 对同时间戳的英/中行会被打散 8 对，写回后歌词就串行。
// 这里直接构造乱序的 Parsed（不走 ParseText，那条路径自己已稳定排过序），
// 用来锁住 CleanTimeline 自身对入参乱序的处理。

import (
	"fmt"
	"strings"
	"testing"
)

func TestCleanTimelineKeepsBilingualPairsInOrder(t *testing.T) {
	order := []int{7, 3, 12, 1, 19, 5, 16, 2, 9, 14, 4, 11, 18, 6, 13, 8, 17, 10, 15, 20}
	var entries []Entry
	for _, ts := range order {
		entries = append(entries,
			Entry{Start: float64(ts), Text: fmt.Sprintf("%d-EN", ts), Precision: 2},
			Entry{Start: float64(ts), Text: fmt.Sprintf("%d-ZH", ts), Precision: 2})
	}
	out := CleanTimeline(Parsed{Entries: entries, EOL: "\n"}, 0)
	for _, ts := range order {
		en, zh := fmt.Sprintf("%d-EN", ts), fmt.Sprintf("%d-ZH", ts)
		ie, iz := strings.Index(out, en), strings.Index(out, zh)
		if ie < 0 || iz < 0 {
			t.Fatalf("%d 秒的双语行丢了：%q", ts, out)
		}
		if ie > iz {
			t.Fatalf("%d 秒的双语行被对调（英文在后），写回会串行：%q", ts, out)
		}
	}
	// 时间顺序本身仍要正确：1 秒的行必须排在 20 秒的行前面。
	if strings.Index(out, "1-EN") > strings.Index(out, "20-EN") {
		t.Fatalf("时间轴没按时间排序：%q", out)
	}
}

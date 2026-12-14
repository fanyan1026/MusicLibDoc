package core

import (
	"strings"
	"testing"
)

func TestRawTimeRangeUsesAllTags(t *testing.T) {
	text := "[ti:标题]\r\n[00:01.00][00:02.00]合唱\r\n第二句 [00:03.50]\r\n[00:00.75]开场\r\n"
	first, last, ok := RawTimeRange(text)
	if !ok || first != 0.75 || last != 3.5 {
		t.Fatalf("首末时间 = %v/%v ok=%v，应为 0.75/3.5", first, last, ok)
	}
	if _, _, ok := RawTimeRange("[ti:只有抬头]"); ok {
		t.Fatal("没有时间标签时不应判定为有时间轴")
	}
}

func TestOffsetRangeAndFeasible(t *testing.T) {
	// 首句 1.0s、末句 175s、时长 180s：可调 -1000 ~ +5000ms
	lo, hi, known, ok := OffsetFeasible(1.0, 175.0, 180.0, -1000)
	if !ok || !known || lo != -1000 || hi != 5000 {
		t.Fatalf("边界值应可行：lo=%d hi=%d known=%v ok=%v", lo, hi, known, ok)
	}
	if _, _, _, ok := OffsetFeasible(1.0, 175.0, 180.0, -1001); ok {
		t.Fatal("首句越过 0 应判不可行")
	}
	if _, _, _, ok := OffsetFeasible(1.0, 175.0, 180.0, 5501); ok {
		t.Fatal("末句越出歌尾 1 秒以上应判不可行")
	}
	// 上界留 0.5s 容差：时长多为估算值
	if _, _, _, ok := OffsetFeasible(1.0, 175.0, 180.0, 5500); !ok {
		t.Fatal("上界容差内应放行")
	}
	// 时长未知时只判下界
	lo2, hi2, known2, ok := OffsetFeasible(1.0, 175.0, 0, -900)
	if !ok || known2 || lo2 != -1000 || hi2 != maxOffsetMS {
		t.Fatalf("时长未知应只判下界：lo=%d hi=%d known=%v ok=%v", lo2, hi2, known2, ok)
	}
	// 跨度超过时长：任何偏移都救不了
	if lo3, hi3, _, ok := OffsetFeasible(10, 200, 180, 0); ok || hi3 >= lo3 {
		t.Fatalf("跨度超时长时区间应为空：lo=%d hi=%d ok=%v", lo3, hi3, ok)
	}
}

func TestFoldLRCOffsetShiftsTagsOnly(t *testing.T) {
	in := "[ti:标题]\n[offset:100]\n[00:01.00][00:02.00]合唱\n第二句 [00:02.50]\n无时间轴的一行\n"
	out := FoldLRCOffset(in, -500)
	if strings.Contains(out, "[offset:") {
		t.Fatalf("offset 行应被删除：%q", out)
	}
	for _, want := range []string{"[00:00.50][00:01.50]合唱", "第二句 [00:02.00]", "无时间轴的一行", "[ti:标题]"} {
		if !strings.Contains(out, want) {
			t.Fatalf("缺少 %q：%q", want, out)
		}
	}
}

func TestFoldLRCOffsetKeepsPrecision(t *testing.T) {
	if got := FoldLRCOffset("[00:01.234]词", 500); got != "[00:01.734]词" {
		t.Fatalf("三位小数应保真：%q", got)
	}
	if got := FoldLRCOffset("[00:01.5]词", 250); got != "[00:01.8]词" {
		t.Fatalf("一位小数应保真：%q", got)
	}
	if got := FoldLRCOffset("[00:01]词", 2000); got != "[00:03]词" {
		t.Fatalf("无小数位不应补零：%q", got)
	}
}

func TestFoldLRCOffsetKeepsEOLAndUnsignedLines(t *testing.T) {
	if got := FoldLRCOffset("[ti:a]\r\n[00:02.00]词\r\n", 250); got != "[ti:a]\r\n[00:02.25]词\r\n" {
		t.Fatalf("CRLF 应保留：%q", got)
	}
}

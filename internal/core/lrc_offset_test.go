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
	// 首句 1.0s、末句 175s、时长 180s：可调 -1000 ~ +5500ms（含 0.5s 容差）
	lo, hi, known, ok := OffsetFeasible(1.0, 175.0, 180.0, -1000)
	if !ok || !known || lo != -1000 || hi != 5500 {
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
	for _, want := range []string{"[00:00.60][00:01.60]合唱", "第二句 [00:02.10]", "无时间轴的一行", "[ti:标题]"} {
		if !strings.Contains(out, want) {
			t.Fatalf("缺少 %q：%q", want, out)
		}
	}
}

func TestEffectiveTimeRangeAndOffsetFold(t *testing.T) {
	text := "[offset:500]\n[00:01.00]第一句\n[00:03.00]第二句"
	first, last, ok := EffectiveTimeRange(text)
	if !ok || first != 1.5 || last != 3.5 {
		t.Fatalf("生效首末时间 = %v/%v ok=%v，应为 1.5/3.5", first, last, ok)
	}
	if _, _, ok := EffectiveTimeRange("[ti:只有抬头]"); ok {
		t.Fatal("没有时间轴时不应判定为有时间轴")
	}
	if got := LrcOffsetMS(text); got != 500 {
		t.Fatalf("LrcOffsetMS=%d，应为 500", got)
	}
	// 文件已有 +500，再点 +200：总偏移 +700，原始 1.0 的生效时间应从 1.5 变成 1.7。
	out := FoldLRCOffset(text, 200)
	if strings.Contains(out, "[offset:") || !strings.Contains(out, "[00:01.70]第一句") || !strings.Contains(out, "[00:03.70]第二句") {
		t.Fatalf("已有 offset 叠加增量错误：%q", out)
	}
	if got := ParseText(out).Entries[0].Start; got != 1.7 {
		t.Fatalf("折算后首行生效时间=%v，应为 1.7", got)
	}
}

func TestFoldLRCOffsetKeepsPrecision(t *testing.T) {
	if got := FoldLRCOffset("[00:01.234]词", 500); got != "[00:01.734]词" {
		t.Fatalf("三位小数应保真：%q", got)
	}
	// 源只有一位小数、增量是 250ms：必须升到两位才能不丢精度（1.5+0.25=1.75）。
	if got := FoldLRCOffset("[00:01.5]词", 250); got != "[00:01.75]词" {
		t.Fatalf("增量精度高于源标签时应升位：%q", got)
	}
	if got := FoldLRCOffset("[00:01]词", 2000); got != "[00:03]词" {
		t.Fatalf("整秒增量不应补零：%q", got)
	}
}

func TestFoldLRCOffsetRaisesPrecisionForSubSecondOffset(t *testing.T) {
	// 无小数时间标签 + 小增量：不能按源精度四舍五入，否则 200ms 会整个丢掉、
	// 600ms 会被放大成 1 秒。
	if got := FoldLRCOffset("[00:01]A\n[00:02.00]B\n", 200); got != "[00:01.2]A\n[00:02.20]B\n" {
		t.Fatalf("200ms 偏移应按需要补足小数位：%q", got)
	}
	if got := FoldLRCOffset("[00:01]A\n[00:02.00]B\n", 600); got != "[00:01.6]A\n[00:02.60]B\n" {
		t.Fatalf("600ms 偏移应按需要补足小数位：%q", got)
	}
	if got := FoldLRCOffset("[00:02]A\n", -250); got != "[00:01.75]A\n" {
		t.Fatalf("负向 250ms 偏移应保真：%q", got)
	}
	// 已有 offset 与本次增量合并后仍需按总偏移精度输出。
	if got := FoldLRCOffset("[offset:100]\n[00:01]A\n", 200); got != "[00:01.3]A\n" {
		t.Fatalf("叠加已有 offset 后应保真：%q", got)
	}
	// 连续两次偏移不能累积漂移。
	once := FoldLRCOffset("[00:01]A\n", 200)
	twice := FoldLRCOffset(once, 200)
	if twice != "[00:01.4]A\n" {
		t.Fatalf("两次 200ms 偏移应累计为 400ms：%q", twice)
	}
	if got := ParseText(twice).Entries[0].Start; got != 1.4 {
		t.Fatalf("累计后生效时间 = %v，应为 1.4", got)
	}
}

func TestFoldLRCOffsetKeepsEOLAndUnsignedLines(t *testing.T) {
	if got := FoldLRCOffset("[ti:a]\r\n[00:02.00]词\r\n", 250); got != "[ti:a]\r\n[00:02.25]词\r\n" {
		t.Fatalf("CRLF 应保留：%q", got)
	}
}

func TestNegativeOffsetPreservesTimelineSpacing(t *testing.T) {
	text := "[offset:-5000]\n[00:01.00]第一句\n[00:02.00]第二句\n[00:03.00]第三句\n"
	p := ParseText(text)
	if len(p.Entries) != 3 {
		t.Fatalf("应解析 3 行，实际 %d", len(p.Entries))
	}
	want := []float64{-4, -3, -2}
	for i, w := range want {
		if p.Entries[i].Start != w {
			t.Fatalf("第 %d 行生效时间=%v，应为 %v（不能逐行钳到 0）", i+1, p.Entries[i].Start, w)
		}
	}
	out := CleanTimeline(p, 0)
	for _, line := range []string{"[00:00.00]第一句", "[00:01.00]第二句", "[00:02.00]第三句"} {
		if !strings.Contains(out, line) {
			t.Fatalf("整体平移后应包含 %q：%q", line, out)
		}
	}
	if strings.Contains(out, "[offset:") {
		t.Fatalf("清理输出不应保留 offset 标签：%q", out)
	}
}

func TestFoldLRCOffsetNegativeShiftDoesNotFlatten(t *testing.T) {
	out := FoldLRCOffset("[offset:-5000]\n[00:01.00]A\n[00:02.00]B\n[00:03.00]C\n", 0)
	for _, line := range []string{"[00:00.00]A", "[00:01.00]B", "[00:02.00]C"} {
		if !strings.Contains(out, line) {
			t.Fatalf("负偏移应整体平移而非压平，缺少 %q：%q", line, out)
		}
	}
}

package core

import (
	"strings"
	"testing"
)

// 官方双语中的无时间戳译文行不能在解析/渲染/清理/双语整理中丢失。
func TestUntimedTranslationPreserved(t *testing.T) {
	src := "[ti:测试]\n[00:01.00]Hello\n你好\n[00:03.00]World\n世界\n"
	p := ParseText(src)
	if len(p.Entries) != 2 || len(p.Untimed) != 2 {
		t.Fatalf("无时间行未被单独保留：entries=%d untimed=%d", len(p.Entries), len(p.Untimed))
	}
	if p.Untimed[0].After != 1 || p.Untimed[1].After != 2 {
		t.Fatalf("无时间行绑定位置错误：%+v", p.Untimed)
	}
	if got := renderParsed(p); got != src {
		t.Fatalf("renderParsed 丢了译文行：\n%q\nwant\n%q", got, src)
	}
	if got := CleanTimeline(p, 20); got != src {
		t.Fatalf("CleanTimeline 丢了译文行：\n%q\nwant\n%q", got, src)
	}
	if got, _ := StandardizeBilingualMode(p, 0.5, "std"); got != src {
		t.Fatalf("StandardizeBilingualMode(std) 丢了译文行：\n%q", got)
	}
	if got, _ := StandardizeBilingualMode(p, 0.5, "inter"); got != src {
		t.Fatalf("StandardizeBilingualMode(inter) 丢了译文行：\n%q", got)
	}
}

// 排序/去重后无时间行必须跟随原来的前一条歌词，而不是固定按原行号漂移。
func TestUntimedRemapAfterSortAndDedupe(t *testing.T) {
	src := "[00:03.00]B\n译B\n[00:01.00]A\n译A\n[00:01.02]A\n重\n"
	p := ParseText(src)
	got, _ := StandardizeBilingualMode(p, 0.5, "inter")
	lines := strings.Split(strings.TrimSpace(got), "\n")
	want := []string{"[00:01.00]A", "译A", "重", "[00:03.00]B", "译B"}
	if len(lines) != len(want) {
		t.Fatalf("去重后行数不对：%q", got)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("第 %d 行=%q want %q\n完整输出：\n%s", i, lines[i], want[i], got)
		}
	}
}

// 负 offset 折算后整份渲染必须整体平移，不能逐行钳零。
func TestNegativeOffsetRenderShift(t *testing.T) {
	src := "[offset:-5000]\n[00:01.00]a\n[00:02.00]b\n"
	p := ParseText(src)
	if p.Entries[0].Start >= 0 || p.Entries[1].Start <= p.Entries[0].Start {
		t.Fatalf("解析应保留负生效时间和行间距：%+v", p.Entries)
	}
	for name, out := range map[string]string{
		"renderParsed":    renderParsed(p),
		"bilingual-std":   func() string { s, _ := StandardizeBilingualMode(p, 0.5, "std"); return s }(),
		"bilingual-merge": func() string { s, _ := StandardizeBilingualMode(p, 0.5, "merge"); return s }(),
		"CleanTimeline":   CleanTimeline(p, 20),
	} {
		if !strings.Contains(out, "a") || !strings.Contains(out, "b") {
			t.Fatalf("%s 丢了歌词行：%q", name, out)
		}
		if strings.Contains(out, "[00:00.00]a") && strings.Contains(out, "[00:00.00]b") {
			t.Fatalf("%s 把两行都钳到了 0：%q", name, out)
		}
		if !strings.Contains(out, "b") || strings.Count(out, "00:00") > 1 {
			t.Fatalf("%s 负时间渲染未整体平移：%q", name, out)
		}
	}
}

// 平台常见占位句和繁体制作名单都应识别。
func TestNoiseAndTraditionalCreditLines(t *testing.T) {
	for _, s := range []string{
		"纯音乐，请欣赏",
		"此歌曲为没有填词的纯音乐，请您欣赏",
		"此歌曲為沒有填詞的純音樂，請您欣賞",
		"此歌曲为没有填词的音乐，请欣赏",
		"本歌曲暂无歌词",
		"纯音乐 请欣赏",
		"（Instrumental）",
	} {
		if !IsNoiseLine(s) || !matchNoiseLine.MatchString(s) {
			t.Fatalf("占位句未识别：%q", s)
		}
	}
	for _, s := range []string{"音乐", "为音乐而生", "本歌曲旋律很美"} {
		if IsNoiseLine(s) {
			t.Fatalf("正常歌词不应判为占位句：%q", s)
		}
	}
	for _, s := range []string{"作詞：某人", "編曲：某人", "製作人：某人", "監製：某人", "發行：某公司", "OP：某公司", "歌手：某某"} {
		if !IsCreditLine(s) {
			t.Fatalf("繁体制作名单未识别：%q", s)
		}
	}
}

// 无时间轴的广告、制作名单、平台占位不能在解析阶段永久保留；官方译文必须保留。
func TestUntimedNoiseCreditsAdsDropped(t *testing.T) {
	src := "[ti:测试]\n[00:01.00]Hello\n译文：这是官方中文翻译\n" +
		"歌手：某某\n网易云音乐，听见好时光\n作词：林夕\n" +
		"本歌曲暂无歌词\n[00:03.00]World\n世界\n"
	p := ParseText(src)
	var got []string
	for _, u := range p.Untimed {
		got = append(got, u.Text)
	}
	want := []string{"译文：这是官方中文翻译", "世界"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("无时间轴保留行=%q，应为 %q", got, want)
	}
	if p.Untimed[0].After != 1 || p.Untimed[1].After != 2 {
		t.Fatalf("保留行位置错误：%+v", p.Untimed)
	}
}

// 占位句即使没有时间轴也不能被当作有效正文保留，且噪声识别覆盖常见平台写法。
func TestUntimedPlaceholdersDropped(t *testing.T) {
	for _, s := range []string{
		"本歌曲暂无歌词",
		"暂无歌词，请欣赏",
		"此歌曲为没有填词的音乐，请欣赏",
		"此歌曲为没有填词的纯音乐，请欣赏",
		"純音樂，請欣賞",
	} {
		if !IsNoiseLine(s) || keepUntimedLine(s) {
			t.Fatalf("占位句应识别并丢弃：%q", s)
		}
	}
	for _, s := range []string{"译文：这是官方中文翻译", "譯文：這是官方中文翻譯", "Translation: official line"} {
		if !keepUntimedLine(s) {
			t.Fatalf("官方译文行必须保留：%q", s)
		}
	}
}

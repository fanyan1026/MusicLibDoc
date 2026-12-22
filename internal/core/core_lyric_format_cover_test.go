package core

// 歌词终处理与双语整理的用例：这条链路是所有写盘路径共用的唯一入口
// （FinalizeLyricText），此前两个 0%：一旦 offset/排序/合并逻辑改坏，
// 用户拿到的歌词就会被「整理」成错的顺序。

import (
	"strings"
	"testing"
)

func TestLyricOptionsFromReq(t *testing.T) {
	opt := LyricOptionsFromReq(map[string]any{})
	if opt.Zh != "off" || opt.Bi != "std" || !opt.FillMeta {
		t.Fatalf("默认选项错误：%+v", opt)
	}
	opt = LyricOptionsFromReq(map[string]any{"zh_convert": true})
	if opt.Zh != "t2s" {
		t.Fatalf("旧字段 zh_convert=true 应等价 t2s：%+v", opt)
	}
	opt = LyricOptionsFromReq(map[string]any{"zh": "s2t", "bi": "merge", "fill_meta": false})
	if opt.Zh != "s2t" || opt.Bi != "merge" || opt.FillMeta {
		t.Fatalf("显式选项错误：%+v", opt)
	}
	opt = LyricOptionsFromReq(map[string]any{"zh": "T2S", "bi": "weird"})
	if opt.Zh != "off" || opt.Bi != "std" {
		t.Fatalf("非法值必须归一：%+v", opt)
	}
}

func TestEnsureMetaFillsAndKeepsUserEdit(t *testing.T) {
	// 标题艺人都不给：原样返回
	if got := ensureMeta("[00:01.00]词", "", ""); got != "[00:01.00]词" {
		t.Fatalf("无标签时不该改动正文：%q", got)
	}
	// 补抬头，并清掉旧的同名字段（避免出现两个 [ti:]）
	got := ensureMeta("[ti:旧]\n[ar:旧人]\n[00:01.00]词", "新歌", "新人")
	if !strings.Contains(got, "[ti:新歌]") || strings.Contains(got, "[ti:旧]") {
		t.Fatalf("应替换旧 ti：%q", got)
	}
	if !strings.Contains(got, "[ar:新人]") || strings.Contains(got, "[ar:旧人]") {
		t.Fatalf("应替换旧 ar：%q", got)
	}
	// 已有 [al:] 时保留用户手改的专辑名，不覆盖
	got = ensureMetaFull("[al:手改的专辑]\n[00:01.00]词", "新歌", "新人", "库里专辑")
	if !strings.Contains(got, "[al:手改的专辑]") || strings.Contains(got, "库里专辑") {
		t.Fatalf("已有 al 不应被覆盖：%q", got)
	}
	// 没有 [al:] 时补一条，并排在 ti/ar 之后
	got = ensureMetaFull("[ti:歌]\n[by:某人]\n[00:01.00]词", "歌", "人", "专辑")
	idxAl := strings.Index(got, "[al:专辑]")
	idxBy := strings.Index(got, "[by:某人]")
	if idxAl < 0 || idxBy < 0 || idxAl > idxBy {
		t.Fatalf("al 应插在 ti/ar 后、其它抬头前：%q", got)
	}
}

func TestFinalizeLyricTextModes(t *testing.T) {
	track := map[string]any{"title": "歌", "artist": "人", "album": "专辑"}
	body := "[00:10.00]我们在一起的时光\n[00:10.30]We are together now\n"

	// 标准模式：不动双语顺序，但补抬头
	out := FinalizeLyricText(track, body, LyricWriteOptions{Bi: "std", FillMeta: true})
	if !strings.Contains(out, "[00:10.00]我们在一起的时光") ||
		!strings.Contains(out, "[00:10.30]We are together now") {
		t.Fatalf("标准模式不该重排：%q", out)
	}
	if !strings.Contains(out, "[ti:歌]") || !strings.Contains(out, "[al:专辑]") {
		t.Fatalf("应补齐抬头：%q", out)
	}

	// 交错模式：英文行必须在中文行之上，且用同一条时间
	inter := FinalizeLyricText(track, body, LyricWriteOptions{Bi: "inter", FillMeta: false})
	iEn := strings.Index(inter, "We are together now")
	iZh := strings.Index(inter, "我们在一起的时光")
	if iEn < 0 || iZh < 0 || iEn > iZh {
		t.Fatalf("交错模式应先英文后中文：%q", inter)
	}
	if strings.Count(inter, "[00:10.") != 2 {
		t.Fatalf("交错模式两行共用同一时间戳：%q", inter)
	}

	// 合并模式：并成一行 "英文 / 中文"
	merge := FinalizeLyricText(track, body, LyricWriteOptions{Bi: "merge", FillMeta: false})
	if !strings.Contains(merge, "We are together now / 我们在一起的时光") {
		t.Fatalf("合并模式输出异常：%q", merge)
	}
	if strings.Count(merge, "[00:10.") != 1 {
		t.Fatalf("合并模式应只留一行：%q", merge)
	}

	// 简繁转换
	if got := FinalizeLyricText(track, "[00:01.00]我們的時光", LyricWriteOptions{Zh: "t2s"}); !strings.Contains(got, "我们的时光") {
		t.Fatalf("t2s 未生效：%q", got)
	}
	if got := FinalizeLyricText(track, "[00:01.00]我们的时光", LyricWriteOptions{Zh: "s2t"}); !strings.Contains(got, "我們的時光") {
		t.Fatalf("s2t 未生效：%q", got)
	}
}

func TestStandardizeBilingualModeStdNoChange(t *testing.T) {
	text := "[ti:歌]\n[00:10.00]我们在一起的时光\n[00:10.30]We are together now\n"
	p := ParseText(text)
	out, changed := StandardizeBilingualMode(p, BilingualGap, "std")
	if changed != 0 {
		t.Fatalf("标准模式不该报改动：%d", changed)
	}
	if out != text {
		t.Fatalf("标准模式必须原样输出：%q", out)
	}
}

func TestBilingualProblemsListsNonOkPairs(t *testing.T) {
	// 中文在上、英文在下：顺序反了，交错模式必须调过来
	entries := ParseText("[00:10.00]我们在一起的时光\n[00:10.30]We are together now\n").Entries
	probs := BilingualProblems(entries, BilingualGap)
	if len(probs) != 1 || probs[0].Kind != "order" {
		t.Fatalf("中文在上应报 order：%+v", probs)
	}
	// 英文在上、中文在下但时间差超过容差：要报 gap（提示时间不同步）
	entries = ParseText("[00:10.00]We are together now\n[00:10.30]我们在一起的时光\n").Entries
	probs = BilingualProblems(entries, BilingualGap)
	if len(probs) != 1 || probs[0].Kind != "gap" {
		t.Fatalf("时间差超过容差应报 gap：%+v", probs)
	}
	// 完全同时间、英文在前：规范写法，不算问题
	entries = ParseText("[00:10.00]We are together now\n[00:10.00]我们在一起的时光\n").Entries
	if probs := BilingualProblems(entries, BilingualGap); len(probs) != 0 {
		t.Fatalf("同时间英文在上不该报问题：%+v", probs)
	}
}

func TestSplitInlineBilingualAndRatio(t *testing.T) {
	latin, cjk, ok := splitInlineBilingual("We are together now / 我们在一起的时光")
	if !ok {
		t.Fatal("斜杠分隔的中英同行应能拆开")
	}
	if latin != "We are together now" || cjk != "我们在一起的时光" {
		t.Fatalf("拆分结果异常：%q / %q", latin, cjk)
	}
	if _, _, ok := splitInlineBilingual("我们在一起的时光"); ok {
		t.Fatal("纯中文行不该拆分")
	}
	if _, _, ok := splitInlineBilingual("[翻唱] We are together / 们在一起"); ok {
		t.Fatal("署名行不该当歌词拆")
	}
	if _, _, ok := splitInlineBilingual("Hello world / 中文"); ok {
		t.Fatal("中文侧不足 4 字不该拆")
	}
	if !inlineRatioOk("We are together now", "我们在一起的时光") {
		t.Fatal("正常中英比例应通过")
	}
	if inlineRatioOk("Hi", "我们在一起的时光啊朋友们") {
		t.Fatal("英文只有 1 个词，不该通过")
	}
}

func TestDedupeNearDupsAndRenderParsed(t *testing.T) {
	entries := []Entry{
		{Start: 1.00, Text: "同一句", Precision: 2},
		{Start: 1.02, Text: "同一句", Precision: 2},
		{Start: 5.00, Text: "另一句", Precision: 2},
	}
	out := dedupeNearDups(entries, sameTsTol)
	if len(out) != 2 {
		t.Fatalf("近时间重复行应去重，实际 %+v", out)
	}
	text := "[ti:歌]\n[00:01.00]同一句\n[00:05.00]另一句\n"
	if got := renderParsed(ParseText(text)); got != text {
		t.Fatalf("原样渲染应保持格式：%q", got)
	}
	// 精度为 0 的时间戳不能被补成两位小数
	if got := renderParsed(ParseText("[00:01]没有小数\n")); !strings.HasPrefix(got, "[00:01]") {
		t.Fatalf("无小数时间戳应原样保留：%q", got)
	}
}

func TestMatchScoreHelpers(t *testing.T) {
	if got := CombinedFinalScore(100, 100, 80, 0); got != 100 {
		t.Fatalf("上限应封顶 100：%v", got)
	}
	if got := CombinedFinalScore(0, 0, -50, -50); got != 0 {
		t.Fatalf("下限应钳到 0：%v", got)
	}
	c := Candidate{Source: "LRCLIB", Score: 60}
	if got := CombinedScore(c, Quality{Score: 60}); got != 66 {
		t.Fatalf("同分 60 叠加 LRCLIB 源先验 +6 应为 66，实际 %v", got)
	}
	reasons := combinedReasons(c, Quality{Sync: true, Score: 80, Lines: 30, Coverage: 0.9})
	if len(reasons) != 3 || !strings.Contains(reasons[2], "源可信度 +6") {
		t.Fatalf("应包含元数据/质量/源先验三条：%+v", reasons)
	}
	// 元数据低于地板：不给源先验，但要说明原因
	low := Candidate{Source: "LRCLIB", Score: 30}
	reasons = combinedReasons(low, Quality{})
	if len(reasons) != 2 || !strings.Contains(reasons[1], "不计源先验") {
		t.Fatalf("低分候选应说明不计先验：%+v", reasons)
	}
	// 不在先验表里的来源：只说元数据，不编造先验说明
	reasons = combinedReasons(Candidate{Source: "unknown", Score: 70}, Quality{})
	if len(reasons) != 1 {
		t.Fatalf("未知来源不该有先验条目：%+v", reasons)
	}
}

func TestHeadKeyAndVariants(t *testing.T) {
	text := "[ti:歌]\n[00:01.00]第一句\n[00:02.00]Second line\n[00:03.00]第三句\n"
	key := HeadKey(text)
	if key == "" || strings.Contains(key, "歌") {
		t.Fatalf("HeadKey 只取正文前 5 句、不含抬头：%q", key)
	}
	tv := TitleVariants(map[string]any{"title": "Hello", "artist": "Artist"})
	if len(tv) == 0 || tv[0] != "Hello" {
		t.Fatalf("标题变体首个应是原标题：%+v", tv)
	}
	for i := 1; i < len(tv); i++ {
		if tv[i] == tv[0] {
			t.Fatalf("变体不应重复：%+v", tv)
		}
	}
	// 简体输入不额外派生变体
	if got := TrackSearchVariants(map[string]any{"title": "我们的时光"}); len(got) != 1 {
		t.Fatalf("简体不该派生变体：%+v", got)
	}
	// 繁体输入要补一组简体检索参数
	got := TrackSearchVariants(map[string]any{"title": "我們的時光"})
	if len(got) != 2 || Str(got[1]["title"]) != "我们的时光" {
		t.Fatalf("繁体应补简体变体：%+v", got)
	}
	// 变体不能改动原对象
	if Str(got[0]["title"]) != "我們的時光" {
		t.Fatalf("原始检索参数被改写：%+v", got)
	}
}

func TestPyBlocksMatchesSequences(t *testing.T) {
	blocks := PyBlocks([]string{"a", "b", "c"}, []string{"a", "b", "c"})
	total := 0
	for _, b := range blocks {
		total += b[2]
	}
	if total != 3 {
		t.Fatalf("完全相同的序列应匹配 3 个元素，实际 %+v", blocks)
	}
	blocks = PyBlocks([]string{"a", "b", "c"}, []string{"x", "y"})
	total = 0
	for _, b := range blocks {
		total += b[2]
	}
	if total != 0 {
		t.Fatalf("无公共元素应匹配 0，实际 %+v", blocks)
	}
}

package core_test

import (
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func TestFoldLRCOffsetWritesIntoTimestamps(t *testing.T) {
	in := "[ti:测试]\n[offset:100]\n[00:01.00]第一句\n[00:02.00]第二句\n"
	out := core.FoldLRCOffset(in, -500)
	if strings.Contains(strings.ToLower(out), "[offset:") {
		t.Fatalf("偏移折进时间戳后不应再保留 offset 标签：%q", out)
	}
	if !strings.Contains(out, "[00:00.60]第一句") || !strings.Contains(out, "[00:01.60]第二句") {
		t.Fatalf("已有 offset 应和本次增量一起折进每行时间戳：%q", out)
	}
	parsed := core.ParseText(out)
	if len(parsed.Entries) != 2 || parsed.Entries[0].Start != 0.6 || parsed.Entries[1].Start != 1.6 {
		t.Fatalf("负偏移应让歌词提前：%+v", parsed.Entries)
	}
	cleared := core.FoldLRCOffset(out, 0)
	if strings.Contains(strings.ToLower(cleared), "[offset:") {
		t.Fatalf("偏移归零不应重新插入 offset：%q", cleared)
	}
	if got := core.ParseText(cleared).Entries[0].Start; got != 0.6 {
		t.Fatalf("归零后首行时间 = %v，应为 0.6", got)
	}
}

func TestFoldLRCOffsetKeepsMetaOrderAndPrecision(t *testing.T) {
	in := "[ti:标题]\r\n[ar:歌手]\r\n[00:02.00]歌词\r\n"
	out := core.FoldLRCOffset(in, 250)
	if !strings.HasPrefix(out, "[ti:标题]\r\n[ar:歌手]\r\n[00:02.25]歌词") {
		t.Fatalf("抬头顺序或时间精度被改：%q", out)
	}
	if got := core.ParseText(out).Entries[0].Start; got != 2.25 {
		t.Fatalf("正偏移后首行时间 = %v，应为 2.25", got)
	}
}

func TestFinalizeLyricTextZhAndMeta(t *testing.T) {
	track := map[string]any{"title": "測試", "artist": "歌手", "album": "專輯"}
	in := "[ti:旧标题]\n[00:01.00]這是繁體歌詞\n"
	out := core.FinalizeLyricText(track, in, core.LyricWriteOptions{Zh: "t2s", Bi: "std", FillMeta: true})
	if strings.Contains(out, "這是") {
		t.Fatalf("繁体未转换为简体: %s", out)
	}
	if !strings.Contains(out, "[ti:測試]") || !strings.Contains(out, "[ar:歌手]") || !strings.Contains(out, "[al:專輯]") {
		t.Fatalf("抬头未补齐: %s", out)
	}
}

func TestFinalizeBilingualMerge(t *testing.T) {
	track := map[string]any{"title": "Song", "artist": "Artist", "album": "Album"}
	in := "[00:01.00]Hello\n[00:01.00]你好世界\n[00:02.00]World\n[00:02.00]美丽世界\n"
	out := core.FinalizeLyricText(track, in, core.LyricWriteOptions{Zh: "off", Bi: "merge", FillMeta: false})
	if !strings.Contains(out, "Hello / 你好世界") || !strings.Contains(out, "World / 美丽世界") {
		t.Fatalf("合并没有写成同一行: %s", out)
	}
	if strings.Contains(out, "[00:01.00]Hello\n[00:01.00]你好世界") {
		t.Fatalf("合并仍是两行: %s", out)
	}
}

func TestFinalizeBilingualInter(t *testing.T) {
	track := map[string]any{"title": "Song", "artist": "Artist", "album": "Album"}
	in := "[00:01.00]Hello\n[00:01.00]你好世界\n"
	out := core.FinalizeLyricText(track, in, core.LyricWriteOptions{Zh: "off", Bi: "inter", FillMeta: false})
	if !strings.Contains(out, "[00:01.00]Hello\n[00:01.00]你好世界") {
		t.Fatalf("交错模式不是英文上/中文下: %s", out)
	}
}

func TestFinalizeBilingualStdKeepsText(t *testing.T) {
	track := map[string]any{"title": "Song", "artist": "Artist", "album": "Album"}
	in := "[00:01.00]你好 / Hello\n"
	out := core.FinalizeLyricText(track, in, core.LyricWriteOptions{Zh: "off", Bi: "std", FillMeta: false})
	if !strings.Contains(out, "你好 / Hello") {
		t.Fatalf("标准模式不应改动原文: %s", out)
	}
}

func TestStandardizeBilingualOffsetAppliedOnceAndIdempotent(t *testing.T) {
	for _, tt := range []struct {
		name   string
		offset int
		want   string
	}{
		{name: "正偏移", offset: 500, want: "[00:01.50]Hello"},
		{name: "负偏移", offset: -500, want: "[00:00.50]Hello"},
	} {
		for _, mode := range []string{"std", "inter"} {
			t.Run(tt.name+"/"+mode, func(t *testing.T) {
				in := "[offset:" + strconv.Itoa(tt.offset) + "]\n[00:01.00]Hello\n[00:01.00]你好世界\n"
				got, _ := core.StandardizeBilingualMode(core.ParseText(in), core.BilingualGap, mode)
				if strings.Contains(strings.ToLower(got), "[offset:") || !strings.Contains(got, tt.want) {
					t.Fatalf("偏移被重复输出或应用：%q", got)
				}
				again, _ := core.StandardizeBilingualMode(core.ParseText(got), core.BilingualGap, mode)
				if again != got {
					t.Fatalf("二次处理不幂等：\n第一次 %q\n第二次 %q", got, again)
				}
			})
		}
	}
}

func TestEffectiveLyricTextReplacesTimelineOnlySync(t *testing.T) {
	tests := []struct {
		name string
		text string
		want bool
	}{
		{name: "真实正文", text: "[00:01.00]真实歌词\n", want: true},
		{name: "纯时间戳", text: "[00:01.00]\n[00:02.00]   \n", want: false},
		{name: "制作名单", text: "[00:01.00]作词：张三\n[00:02.00]Composer: Alice\n", want: false},
		{name: "中文占位", text: "[00:01.00]暂无歌词\n", want: false},
		{name: "英文占位", text: "[00:01.00]instrumental\n", want: false},
		{name: "无时间轴", text: "真实歌词\n", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := core.HasEffectiveLyricText(tt.text); got != tt.want {
				t.Fatalf("HasEffectiveLyricText = %v，应为 %v", got, tt.want)
			}
			if got := core.AnalyzeLyric(tt.text, map[string]any{}, 0).Sync; got != tt.want {
				t.Fatalf("analyzeLyric.Sync = %v，应为 %v", got, tt.want)
			}
		})
	}
}

func TestSaveLyricRejectsTimelineWithoutEffectiveText(t *testing.T) {
	_, _, err := fix.SaveLyricWithOptions(&model.Track{}, "[00:01.00]\n[00:02.00]   \n", false, core.LyricWriteOptions{})
	if err == nil || !strings.Contains(err.Error(), "有效歌词正文") {
		t.Fatalf("纯时间戳歌词应被拒绝写入：%v", err)
	}
}

func TestParseTextOnlyTreatsWholeLineAsMetadata(t *testing.T) {
	p := core.ParseText("[ar:歌手]\n[00:01.00][ar:正文]\n[00:02.00]保留 [ti:正文标题]\n")
	if p.Meta["ar"] != "歌手" || p.Meta["ti"] != "" {
		t.Fatalf("正文中的元标签被误吞：%+v", p.Meta)
	}
	if len(p.Entries) != 2 || p.Entries[0].Text != "[ar:正文]" || p.Entries[1].Text != "保留 [ti:正文标题]" {
		t.Fatalf("正文未保留：%+v", p.Entries)
	}
}

func TestDetectEncodingUTF16DropsBOM(t *testing.T) {
	want := "[00:01.00]歌词"
	raw := []byte{0xff, 0xfe}
	for _, u := range utf16.Encode([]rune(want)) {
		raw = append(raw, byte(u), byte(u>>8))
	}
	info := core.DetectEncoding(raw)
	if info.Text != want || strings.ContainsRune(info.Text, '\ufeff') {
		t.Fatalf("UTF-16 解码 = %q，应为 %q", info.Text, want)
	}
}

func TestHeadKeyUsesOnlyParsedEntryText(t *testing.T) {
	a := core.HeadKey("[00:01.00]第一句\n[00:02.00]第二句\n")
	b := core.HeadKey("[00:11.00]第一句\n[00:22.00]第二句\n")
	if a == "" || a != b {
		t.Fatalf("首句键不应包含时间戳：%q vs %q", a, b)
	}
	if got := core.HeadKey("[00:01.00]\n[00:02.00]   \n"); got != "" {
		t.Fatalf("空正文首句键 = %q", got)
	}
}

func TestMergeTranslationKeepsSameTimestampOrder(t *testing.T) {
	lyric := "[00:01.00]one\n[00:02.00]two"
	trans := "[00:01.000]甲\n[00:01]乙\n[00:02.00]丙"
	want := "[00:01.00]one\n甲\n乙\n[00:02.00]two\n丙"
	if got := provider.MergeTranslation(lyric, trans); got != want {
		t.Fatalf("译文顺序/位置错误：\n%q\n应为：\n%q", got, want)
	}
}

func TestSameNameCountsRunes(t *testing.T) {
	if core.SameName("甲", "甲乙") {
		t.Fatal("单个汉字不能被当成两个字以上的包含匹配")
	}
	if !core.SameName("甲乙", "甲乙丙") {
		t.Fatal("两个及以上汉字的包含匹配应保留")
	}
}

func TestLyricOptionsFromFieldsMatchesReqParsing(t *testing.T) {
	off, on := false, true
	cases := []struct {
		zh        string
		zhConvert bool
		bi        string
		fill      *bool
		want      core.LyricWriteOptions
	}{
		{"", true, "", nil, core.LyricWriteOptions{Zh: "t2s", Bi: "std", FillMeta: true}},
		{"s2t", true, "inter", nil, core.LyricWriteOptions{Zh: "s2t", Bi: "inter", FillMeta: true}},
		{"bad", false, "merge", &off, core.LyricWriteOptions{Zh: "off", Bi: "merge", FillMeta: false}},
		{"", false, "", &on, core.LyricWriteOptions{Zh: "off", Bi: "std", FillMeta: true}},
	}
	for _, tc := range cases {
		got := core.LyricOptionsFromFields(tc.zh, tc.zhConvert, tc.bi, tc.fill)
		if got != tc.want {
			t.Fatalf("LyricOptionsFromFields(%q,%v,%q,%v)=%+v，want %+v", tc.zh, tc.zhConvert, tc.bi, tc.fill, got, tc.want)
		}
		req := map[string]any{"zh": tc.zh, "zh_convert": tc.zhConvert, "bi": tc.bi}
		if tc.fill != nil {
			req["fill_meta"] = *tc.fill
		}
		if fromReq := core.LyricOptionsFromReq(req); fromReq != tc.want {
			t.Fatalf("LyricOptionsFromReq(%v)=%+v，want %+v", req, fromReq, tc.want)
		}
	}
}

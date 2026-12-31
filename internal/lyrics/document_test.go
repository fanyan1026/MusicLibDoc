package lyrics

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func TestReadAndSummarize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.lrc")
	text := "[ti:晴天]\n[ar:周杰伦]\n[00:01.00]English\n[00:01.00]中文\n[00:02.00]Solo\n"
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	doc := Read(path)
	if doc.Text == "" || doc.Encoding == "" {
		t.Fatalf("读取/编码识别失败：%+v", doc)
	}
	sum := Summarize(doc, 10)
	if sum.LineCount != 3 || len(sum.Lines) != 2 || len(sum.Plain) != 3 {
		t.Fatalf("摘要行数错误：count=%d lines=%d plain=%d", sum.LineCount, len(sum.Lines), len(sum.Plain))
	}
	if sum.Bilingual != 1 {
		t.Fatalf("双语行统计错误：%d", sum.Bilingual)
	}
	if sum.Meta["ti"] != "晴天" || sum.Meta["ar"] != "周杰伦" {
		t.Fatalf("meta 丢失：%v", sum.Meta)
	}
	if sum.Raw == "" || sum.Duration != 10 || !sum.OffsetRange.MaxKnown || sum.OffsetRange.MaxMS <= 0 {
		t.Fatalf("摘要字段错误：%+v", sum)
	}
}

func TestBadLineStatsAndPreview(t *testing.T) {
	text := "ok\n坏\ufffd行\n再坏\ufffd\n"
	bad, samples := BadLineStats(text, 1)
	if bad != 2 || len(samples) != 1 {
		t.Fatalf("坏行统计错误：bad=%d samples=%v", bad, samples)
	}
	if samples[0].Line != 2 {
		t.Fatalf("坏行行号错误：%v", samples[0])
	}
	if got := RawPreview("一二三四五", 3); got != "一二三" {
		t.Fatalf("RawPreview=%q", got)
	}
	if got := RawPreview("abc", 0); got != "" {
		t.Fatalf("maxRunes<=0 应返回空：%q", got)
	}
}

func TestMergeSameTimeForPlay(t *testing.T) {
	entries := []core.Entry{
		{Start: 1, Text: "English"}, {Start: 1, Text: "中文"},
		{Start: 2, Text: "A"}, {Start: 2, Text: "B"}, {Start: 2, Text: "C"},
	}
	out := MergeSameTimeForPlay(entries)
	if len(out) != 2 {
		t.Fatalf("同时间戳连续多行应合并为 2 条：%v", out)
	}
	if out[0].Text != "English\n中文" {
		t.Fatalf("双语合并不对：%v", out[0])
	}
	if out[1].Text != "A\nB\nC" {
		t.Fatalf("三行同时间戳应全部并入：%v", out[1])
	}
}

func TestReadRejectsOversizeDocument(t *testing.T) {
	path := filepath.Join(t.TempDir(), "huge.lrc")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(MaxDocumentBytes + 1); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	doc := Read(path)
	if doc.Text != "" || doc.Path != path || !doc.TooLarge {
		t.Fatalf("超限歌词文件应返回带 Path 的空文档并标记 TooLarge：%+v", doc)
	}
	if got := RawPreview("ab一二三", 4); got != "ab一二" {
		t.Fatalf("RawPreview 多字节截断不对：%q", got)
	}
}

func TestReadMissingAndFromBytes(t *testing.T) {
	if doc := Read(filepath.Join(t.TempDir(), "missing.lrc")); doc.Text != "" || doc.Path == "" {
		t.Fatalf("缺失文件应返回空文本：%+v", doc)
	}
	if LineCount("[00:01.00]a\n[00:02.00]b") != 2 {
		t.Fatal("LineCount 错误")
	}
	if doc := FromBytes("x", []byte("[00:01.00]a")); doc.Text != "[00:01.00]a" {
		t.Fatalf("FromBytes 错误：%+v", doc)
	}
}

func TestTargetPathAndNormalizeSave(t *testing.T) {
	rec := model.Track{Path: "/music/歌手/01 - 晴天.flac"}
	if got := TargetPath(rec); got != filepath.Join("/music/歌手", "01 - 晴天.lrc") {
		t.Fatalf("推导目标路径错误：%q", got)
	}
	rec.LrcPath = "/music/歌手/已存在.lrc"
	if got := TargetPath(rec); got != "/music/歌手/已存在.lrc" {
		t.Fatalf("已有 lrc_path 应优先：%q", got)
	}
	if got, ok := NormalizeSaveText(" \r\n\t"); ok || got != "" {
		t.Fatalf("空文本应拒绝：%q %v", got, ok)
	}
	if got, ok := NormalizeSaveText("[00:01.00]词"); !ok || got == "" {
		t.Fatalf("正常文本不应拒绝：%q %v", got, ok)
	}
}

func TestCheckOffset(t *testing.T) {
	text := "[00:01.00]a\n[00:05.00]b"
	if c := CheckOffset(text, 10, 0); !c.Feasible || !c.UpperKnown {
		t.Fatalf("0 偏移应直接放行：%+v", c)
	}
	if c := CheckOffset("[ti:x]", 10, 100); c.Feasible || c.Reason != "no_timeline" {
		t.Fatalf("无时间轴应拒绝：%+v", c)
	}
	if c := CheckOffset(text, 10, -1000); !c.Feasible || !c.UpperKnown {
		t.Fatalf("-1s 应可行：%+v", c)
	}
	c := CheckOffset(text, 10, -1001)
	if c.Feasible || c.Reason != "infeasible" || c.MinMS != -1000 || c.MaxMS != 5500 {
		t.Fatalf("越界应回传区间：%+v", c)
	}
	if c := CheckOffset(text, 0, 500); c.UpperKnown {
		t.Fatalf("时长未知时上界应未知：%+v", c)
	}
	// 文件自带 [offset:500]：当前生效时间是 1.5~5.5，可调下界应是 -1500 而不是 -1000。
	tagged := "[offset:500]\n[00:01.00]a\n[00:05.00]b"
	if c := CheckOffset(tagged, 10, -1500); !c.Feasible || c.MinMS != -1500 || c.MaxMS != 5000 {
		t.Fatalf("带 offset 的可调范围应按生效时间计算：%+v", c)
	}
	if c := CheckOffset(tagged, 10, -1501); c.Feasible || c.Reason != "infeasible" {
		t.Fatalf("按生效时间判断越界，-1501 应拒绝：%+v", c)
	}
}

func TestSummarizeOffsetRangeUsesEffectiveTime(t *testing.T) {
	doc := Document{Text: "[offset:500]\n[00:01.00]a\n[00:05.00]b", Encoding: "utf-8"}
	sum := Summarize(doc, 10)
	if sum.OffsetRange.MinMS != -1500 || sum.OffsetRange.MaxMS != 5000 || !sum.OffsetRange.MaxKnown {
		t.Fatalf("摘要可调区间应按生效时间：%+v", sum.OffsetRange)
	}
}

func TestFoldOffsetAndLabel(t *testing.T) {
	// 已有 +500 再叠加 +500，总偏移 +1000：1.0 → 2.0，而不是按绝对目标值算成 1.5。
	if got := FoldOffset("[offset:500]\n[00:01.00]词", 500); got != "[00:02.00]词" {
		t.Fatalf("偏移折算错误：%q", got)
	}
	if OffsetLabel(1500) != "+1.5" || OffsetLabel(-250) != "-0.25" {
		t.Fatalf("OffsetLabel 错误：%q %q", OffsetLabel(1500), OffsetLabel(-250))
	}
	for ms, want := range map[int]string{0: "0", 50: "+0.05", -50: "-0.05", -1000: "-1", 125: "+0.125"} {
		if got := OffsetLabel(ms); got != want {
			t.Fatalf("OffsetLabel(%d)=%q，应为 %q", ms, got, want)
		}
	}
}

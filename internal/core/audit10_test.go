package core

import (
	"fmt"
	"strings"
	"testing"
)

func lrcLines(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "[00:%02d.00]第%d句正常歌词内容\n", i, i)
	}
	return b.String()
}

// 正文里出现「翻唱/独家/首发/试听/伴奏」这类普通词不应被当成广告扣分。
func TestAdWordsInBodyNotPenalized(t *testing.T) {
	text := "[00:01.00]我们翻唱这首歌\n[00:03.00]独家记忆在心里\n[00:05.00]首发试听也不怕\n" + lrcLines(8)
	q := AnalyzeLyric(text, map[string]any{"duration": 120.0}, 120)
	if q.Ads {
		t.Fatalf("正文里的普通词被当成广告：%v", q.Reasons)
	}
	if strings.Contains(strings.Join(q.Reasons, "；"), "推广") {
		t.Fatalf("正文含普通词不应写出推广理由：%v", q.Reasons)
	}
	if q.Score < 50 {
		t.Fatalf("正常歌词不应被扣到 50 分以下：%v（%v）", q.Score, q.Reasons)
	}
}

// 整行推广文案即使带时间轴也要识别；无时间轴的独立行同理。
func TestPromoLineDetected(t *testing.T) {
	text := "[00:00.00]本歌曲来自网易云音乐\n[00:00.50]未经许可请勿翻唱\n" + lrcLines(10)
	q := AnalyzeLyric(text, map[string]any{"duration": 60.0}, 60)
	if !q.Ads {
		t.Fatal("整行推广文案应判定为广告")
	}
	joined := strings.Join(q.Reasons, "；")
	if !strings.Contains(joined, "本歌曲来自") {
		t.Fatalf("理由里应写清命中的推广行：%v", q.Reasons)
	}
}

// 没有时间轴是 NoTimeline，不是 Ads。
func TestNoTimelineFlag(t *testing.T) {
	q := AnalyzeLyric("第一句\n第二句\n第三句", map[string]any{"duration": 60.0}, 60)
	if q.Ads {
		t.Fatal("无时间轴不应标成广告")
	}
	if !q.NoTimeline {
		t.Fatal("应标记 NoTimeline")
	}
	if q.Score != 0 {
		t.Fatalf("无时间轴得分应为 0，实际 %v", q.Score)
	}
}

// 行数只算有效正文，纯音乐占位不算。
func TestEffectiveLineCount(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 10; i++ {
		fmt.Fprintf(&b, "[00:%02d.00]纯音乐\n", i*5)
	}
	q := AnalyzeLyric(b.String(), map[string]any{"duration": 60.0}, 60)
	if q.Lines != 0 {
		t.Fatalf("占位行不应计进行数：%d", q.Lines)
	}
	if !strings.Contains(strings.Join(q.Reasons, "；"), "纯音乐占位") {
		t.Fatalf("应给出占位原因：%v", q.Reasons)
	}
}

// SecPerLine 是「每行多少秒」，不是行间间隔。
func TestSecPerLine(t *testing.T) {
	q := AnalyzeLyric(lrcLines(10), map[string]any{"duration": 60.0}, 60)
	if q.SecPerLine <= 0 || q.SecPerLine < 5.9 || q.SecPerLine > 6.1 {
		t.Fatalf("60s/10 行应约 6s 一行，实际 %v", q.SecPerLine)
	}
}

// 元数据明显偏低的候选不再吃源先验。
func TestMetaPriorFloor(t *testing.T) {
	bad := Candidate{Source: "LRCLIB", Score: 40}
	good := Candidate{Source: "LRCLIB", Score: 80}
	if effectivePrior(bad) != 0 {
		t.Fatal("低元数据不应计源先验")
	}
	if effectivePrior(good) != 6 {
		t.Fatal("高元数据应保留源先验")
	}
}

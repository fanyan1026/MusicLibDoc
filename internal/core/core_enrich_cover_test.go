package core

// 候选补全与交叉共识：多源首句一致会加 3 分（EnrichCandidates 的 consensus 段），
// 这段逻辑此前 0% —— 改坏会让「两个源都拿到同一首歌词」的候选排不进推荐位。

import (
	"fmt"
	"strings"
	"testing"
)

func TestEnrichCandidatesDedupesAndConsensus(t *testing.T) {
	orig := EnsureLyric
	EnsureLyric = nil // 默认走候选自带正文（装配层才会注入拉取函数）
	t.Cleanup(func() { EnsureLyric = orig })

	track := map[string]any{"title": "我们在一起的时光", "artist": "某人", "duration": float64(200)}
	text := "[00:05.00]我们在一起的时光\n[00:09.00]We are together now\n" +
		"[00:14.00]第二句中文歌词在这里\n[00:19.00]And the second line\n"
	cands := []Candidate{
		{Source: "LRCLIB", Title: "我们在一起的时光", Artist: "某人", Duration: 200, Score: 80, Text: text},
		{Source: "LRCLIB", Title: "我们在一起的时光", Artist: "某人", Duration: 201, Score: 79, Text: text}, // 同源同曲：去重
		{Source: "网易云", Title: "我们在一起的时光", Artist: "某人", Duration: 200, Score: 78, Text: text},
		{Source: "QQ音乐", Title: "不同曲", Artist: "别人", Duration: 90, Score: 60, Text: ""},
	}
	got := EnrichCandidates(track, cands, map[string]any{}, 4)
	if len(got) != 3 {
		t.Fatalf("同源同曲应去重，期望 3 条，实际 %d：%+v", len(got), got)
	}
	// 同源候选应被过滤掉（只剩一条 LRCLIB）
	// 前两条跨源首句一致，应各得 +3 共识分
	found := false
	for _, e := range got {
		for _, r := range e.Reasons {
			if strings.Contains(r, "与其它源交叉一致 +3") {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("跨源首句一致应加共识分：%+v", got)
	}
	// 第三条没有正文：不得参与共识，质量应为「没有时间轴」
	if got[len(got)-1].Text != "" && got[len(got)-1].Quality.Sync {
		t.Logf("末条：%+v", got[len(got)-1])
	}
	for _, e := range got {
		if e.Text == "" && !e.Quality.NoTimeline {
			t.Fatalf("空正文候选必须判为无时间轴：%+v", e)
		}
	}
	// 排序：FinalScore 必须单调不增
	for i := 1; i < len(got); i++ {
		if got[i].FinalScore > got[i-1].FinalScore {
			t.Fatalf("结果应按综合分降序：%+v", got)
		}
	}
}

func TestEnrichCandidatesTopN(t *testing.T) {
	orig := EnsureLyric
	EnsureLyric = nil
	t.Cleanup(func() { EnsureLyric = orig })

	track := map[string]any{"title": "歌", "duration": float64(120)}
	cands := []Candidate{
		{Source: "A", Title: "a", Score: 70},
		{Source: "B", Title: "b", Score: 65},
		{Source: "C", Title: "c", Score: 60},
	}
	if got := EnrichCandidates(track, cands, map[string]any{}, 2); len(got) != 2 {
		t.Fatalf("topN=2 时只评估前两条，实际 %d", len(got))
	}
	// topN<=0 回落 4；这里只有 3 条，应全部评估
	if got := EnrichCandidates(track, cands, map[string]any{}, 0); len(got) != 3 {
		t.Fatalf("topN<=0 应回落 4，实际 %d", len(got))
	}
}

func TestEnrichCandidatesKeepsUnknownLocalDuration(t *testing.T) {
	orig := EnsureLyric
	EnsureLyric = nil
	t.Cleanup(func() { EnsureLyric = orig })

	// 本地时长未知，候选自称 300 秒、歌词排到 295 秒：不能拿候选时长兜底，
	// 否则串烧/错版本歌词会算出满覆盖并判 TimelineOK 合格。
	var b strings.Builder
	for i := 0; i < 30; i++ {
		fmt.Fprintf(&b, "[%02d:%02d.00]第%d句歌词\n", (i*10)/60, (i*10)%60, i+1)
	}
	b.WriteString("[04:55.00]最后一句\n")
	track := map[string]any{"title": "串烧", "artist": "某人", "duration": float64(0)}
	cand := Candidate{Source: "A", Title: "串烧", Artist: "某人", Duration: 300, Score: 80, Text: b.String()}
	got := EnrichCandidates(track, []Candidate{cand}, map[string]any{}, 1)
	if len(got) != 1 {
		t.Fatalf("期望 1 条结果，实际 %d", len(got))
	}
	if got[0].Quality.Duration != 0 {
		t.Fatalf("本地时长未知时 Quality.Duration 应保持 0，实际 %v", got[0].Quality.Duration)
	}
	if TimelineOK(got[0].Quality) {
		t.Fatalf("本地时长未知时不能判 TimelineOK 合格：%+v", got[0].Quality)
	}
}

func TestEnrichCandidatesUsesInjectedFetcher(t *testing.T) {
	orig := EnsureLyric
	fetched := 0
	EnsureLyric = func(cfg map[string]any, c *Candidate) string {
		fetched++
		return "[00:01.00]注入的正文\n[00:03.00]another line here\n"
	}
	t.Cleanup(func() { EnsureLyric = orig })

	track := map[string]any{"duration": float64(60)}
	got := EnrichCandidates(track, []Candidate{
		{Source: "A", Title: "a", Score: 50, Duration: 60},
		{Source: "B", Title: "b", Score: 50, Duration: 60},
	}, map[string]any{}, 2)
	if fetched != 2 {
		t.Fatalf("每个候选都应调用一次注入的拉取函数，实际 %d", fetched)
	}
	for _, e := range got {
		if !strings.Contains(e.Text, "注入的正文") {
			t.Fatalf("候选正文应来自注入函数：%+v", e)
		}
	}
}

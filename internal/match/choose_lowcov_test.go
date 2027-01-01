package match

import (
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// 时间轴能铺满的候选必须排在覆盖偏低候选前面，同档按最终分降序；
// 排序不能改动调用方传入的切片。
func TestRankEnrichedOrdersTimelineOKThenScore(t *testing.T) {
	okQuality := Quality{Sync: true, Duration: 200, Coverage: 0.9, Last: 190}
	lowQuality := Quality{Sync: true, Duration: 200, Coverage: 0.2, Last: 40, TailGap: 160}
	input := []Enriched{
		{Cand: Candidate{Source: "a", ID: "low-high"}, FinalScore: 95, Quality: lowQuality},
		{Cand: Candidate{Source: "b", ID: "ok-low"}, FinalScore: 70, Quality: okQuality},
		{Cand: Candidate{Source: "c", ID: "ok-high"}, FinalScore: 88, Quality: okQuality},
		{Cand: Candidate{Source: "d", ID: "low-low"}, FinalScore: 60, Quality: lowQuality},
	}
	before := append([]Enriched(nil), input...)

	ranked := rankEnriched(input)
	want := []string{"ok-high", "ok-low", "low-high", "low-low"}
	for i, id := range want {
		if ranked[i].Cand.ID != id {
			t.Fatalf("第 %d 位应为 %s，实际 %s（完整顺序 %+v）", i, id, ranked[i].Cand.ID, ranked)
		}
	}
	for i := range input {
		if input[i].Cand.ID != before[i].Cand.ID {
			t.Fatalf("rankEnriched 不应修改入参切片：%+v", input)
		}
	}
}

// 专辑版本不可信时不能采用低覆盖候选；可信时采用最靠前（最贴合）的候选并标记来源路径。
func TestBestLowcovRequiresTrusted(t *testing.T) {
	track := model.Track{ID: "t1", Name: "歌"}
	low := []Enriched{{
		Cand:       Candidate{Source: "qq", ID: "1", Title: "歌"},
		Text:       "[00:01.00]a",
		Quality:    Quality{Sync: true, Duration: 200, Coverage: 0.2, Last: 40, TailGap: 160},
		FinalScore: 72,
	}}
	untrusted := newPicker(track, testRuntime(nil), nil, nil, 1, 1, false)
	if got := untrusted.bestLowcov(low); got != nil {
		t.Fatalf("专辑版本不可信时不应采用低覆盖候选：%#v", got)
	}

	trusted := newPicker(track, testRuntime(nil), nil, nil, 1, 1, true)
	// 日志回调为 nil 时会走 noopLog，不应 panic。
	got := trusted.bestLowcov(low)
	if got == nil || got.How != "album_perfect_lowcov" || got.Text != "[00:01.00]a" ||
		got.Cand.Text != got.Text || got.Score != 72 {
		t.Fatalf("可信专辑应采用低覆盖候选并标记 album_perfect_lowcov：%#v", got)
	}
}

// 低覆盖告警只列前三条候选，并用中文分号拼接来源、覆盖率和尾部空白。
func TestReportLowcovListsTopThree(t *testing.T) {
	track := model.Track{ID: "t1", Name: "歌"}
	var lines []string
	p := newPicker(track, testRuntime(nil), nil, func(level, msg string) {
		lines = append(lines, level+"|"+msg)
	}, 1, 1, false)
	low := []Enriched{
		{Cand: Candidate{Source: "QQ"}, Quality: Quality{Coverage: 0.11, TailGap: 101}},
		{Cand: Candidate{Source: "网易云"}, Quality: Quality{Coverage: 0.22, TailGap: 102}},
		{Cand: Candidate{Source: "酷狗"}, Quality: Quality{Coverage: 0.33, TailGap: 103}},
		{Cand: Candidate{Source: "酷我"}, Quality: Quality{Coverage: 0.44, TailGap: 104}},
	}
	p.reportLowcov(low)
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "warn|") || !strings.Contains(lines[0], "候选时间轴覆盖都偏低") {
		t.Fatalf("应输出一条 warn 告警：%v", lines)
	}
	for _, src := range []string{"QQ", "网易云", "酷狗"} {
		if !strings.Contains(lines[0], src) {
			t.Fatalf("告警应包含候选 %s：%s", src, lines[0])
		}
	}
	if strings.Contains(lines[0], "酷我") {
		t.Fatalf("告警最多只列前三条，不应包含第四条：%s", lines[0])
	}
	if strings.Count(lines[0], "；") != 2 {
		t.Fatalf("三条候选应有两个分号分隔：%s", lines[0])
	}
}

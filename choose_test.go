package main

import "testing"

func TestAnalyzeDirectLyricPrefersLocalDuration(t *testing.T) {
	// 平台曲目 240s，本地剪辑版 100s；歌词最后一行在 90s。
	// 用平台时长算会判覆盖不足，用本地时长才算覆盖正常。
	text := "[00:00.00]1\n[00:10.00]2\n[00:20.00]3\n[00:30.00]4\n[00:40.00]5\n" +
		"[00:50.00]6\n[00:60.00]7\n[00:70.00]8\n[00:80.00]9\n[00:90.00]10"
	track := Obj{"duration": 100.0}

	if q := analyzeLyric(text, track, 240.0); timelineOK(q) {
		t.Fatalf("平台时长应判覆盖不足，实际 coverage=%.2f tail=%.1f", q.Coverage, q.TailGap)
	}
	q := analyzeDirectLyric(text, track, 240.0)
	if !timelineOK(q) {
		t.Fatalf("本地时长应判覆盖正常，实际 coverage=%.2f tail=%.1f", q.Coverage, q.TailGap)
	}
	if q.Duration != 100.0 {
		t.Fatalf("评估应使用本地时长 100，实际 %v", q.Duration)
	}
}

func TestAnalyzeDirectLyricFallsBackToPlatformDuration(t *testing.T) {
	text := "[00:00.00]1\n[00:90.00]2"
	track := Obj{}
	q := analyzeDirectLyric(text, track, 240.0)
	if q.Duration != 240.0 {
		t.Fatalf("本地时长缺失时应回退平台时长 240，实际 %v", q.Duration)
	}
}

func TestApplyLyricReviewMarksAndClears(t *testing.T) {
	rec := Obj{}
	applyLyricReview(rec, &PickResult{How: "direct_lowcov", Quality: Quality{Coverage: 0.4, TailGap: 75}})
	if str(rec["lyric_review"]) == "" {
		t.Fatalf("覆盖不足的直取结果应写入待确认标记")
	}
	applyLyricReview(rec, &PickResult{How: "direct"})
	if _, ok := rec["lyric_review"]; ok {
		t.Fatalf("正常直取结果应清除旧的待确认标记")
	}
}

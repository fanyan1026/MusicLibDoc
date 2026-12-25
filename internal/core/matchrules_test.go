package core

// 时间轴合格性：末行明显晚于音频结束时不能再靠「覆盖高」蒙混过关。

import (
	"strings"
	"testing"
)

func TestTimelineOKRejectsLyricFarBeyondDuration(t *testing.T) {
	// 3 分钟的音频，歌词却排到 8 分钟（串烧/错版本）。
	text := "[00:00.00]a\n[01:00.00]b\n[02:00.00]c\n[08:00.00]d"
	q := AnalyzeLyric(text, map[string]any{"duration": 180.0}, 180.0)
	if q.Coverage < 0.60 {
		t.Fatalf("前置条件不成立：覆盖 %.2f 应因截断而上限化", q.Coverage)
	}
	if TimelineOK(q) {
		t.Fatalf("末行 %.0fs 远超时长 %.0fs，必须判不合格", q.Last, q.Duration)
	}
}

func TestTimelineOKToleratesSmallOvershoot(t *testing.T) {
	// 末尾多出 30 秒（版本差异/片尾字幕）仍算合格。
	text := "[00:00.00]a\n[01:00.00]b\n[02:00.00]c\n[03:30.00]d"
	q := AnalyzeLyric(text, map[string]any{"duration": 180.0}, 180.0)
	if !TimelineOK(q) {
		t.Fatalf("末行 %.0fs、时长 %.0fs，30 秒余量内不该判不合格", q.Last, q.Duration)
	}
}

func TestAnalyzeLyricNegativeOffsetClampsCoverage(t *testing.T) {
	// 负 offset 尚未清理时末行为负；诊断不能出现负数覆盖率。
	text := "[offset:-5000]\n[00:01.00]第一句\n[00:02.00]第二句\n[00:03.00]第三句\n"
	q := AnalyzeLyric(text, map[string]any{"duration": 180.0}, 180.0)
	if q.Coverage != 0 {
		t.Fatalf("负时间覆盖率应归零，实际 %.2f", q.Coverage)
	}
	if joined := strings.Join(q.Reasons, "；"); strings.Contains(joined, "-") {
		t.Fatalf("诊断不应出现负数百分比：%v", q.Reasons)
	}
}

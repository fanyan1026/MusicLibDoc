package lossless

import "testing"

// 部分采样段解码失败时不能把成功段数当成预期抽段数来缩 fake quorum；
// 只有真正的短文件（预期抽段数本身 < fakeQuorum）才允许单段定 fake。
func TestDecideSegmentsPartialFailureDoesNotLowerQuorum(t *testing.T) {
	oneFake := []SegmentVerdict{segOf(18000, 0.50, 61)}
	if v := decideSegments(oneFake, 3); v.Level == LevelFake {
		t.Fatalf("预期 3 段只成功 1 段时不应直接定 fake：%+v", v)
	}
	if v := decideSegments(oneFake, 1); v.Level != LevelFake {
		t.Fatalf("短文件只抽 1 段时仍应允许判 fake，实际 %s", v.Level)
	}
	twoFake := []SegmentVerdict{
		segOf(18000, 0.50, 62),
		segOf(18000, 0.52, 63),
	}
	if v := decideSegments(twoFake, 5); v.Level != LevelFake {
		t.Fatalf("成功段已满足 quorum 时应维持 fake，实际 %s", v.Level)
	}
}

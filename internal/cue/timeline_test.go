package cue

// 时间轴校验：缺 INDEX / 非递增的 cue 不允许拿到 ffmpeg 前面去切，
// 否则缺 INDEX 的轨会从 0 秒重切、和上一轨完全重叠。

import "testing"

const goodTimeline = `FILE "整轨.flac" WAVE
  TRACK 01 AUDIO
    INDEX 01 00:00:00
  TRACK 02 AUDIO
    INDEX 01 03:10:00
  TRACK 03 AUDIO
    INDEX 01 06:20:00
`

func TestValidateTimelineAcceptsGoodCue(t *testing.T) {
	sh, err := Parse(goodTimeline)
	if err != nil {
		t.Fatal(err)
	}
	if err := sh.ValidateTimeline(); err != nil {
		t.Fatalf("正常时间轴被拒：%v", err)
	}
}

func TestValidateTimelineRejectsMissingIndex(t *testing.T) {
	sh, err := Parse(`FILE "整轨.flac" WAVE
  TRACK 01 AUDIO
    INDEX 01 00:00:00
  TRACK 02 AUDIO
    TITLE "忘了写 INDEX"
  TRACK 03 AUDIO
    INDEX 01 06:20:00
`)
	if err != nil {
		t.Fatal(err)
	}
	if err := sh.ValidateTimeline(); err == nil {
		t.Fatal("缺 INDEX 01 的轨应当拒绝切分")
	}
}

func TestValidateTimelineRejectsNonMonotonic(t *testing.T) {
	sh, err := Parse(`FILE "整轨.flac" WAVE
  TRACK 01 AUDIO
    INDEX 01 00:00:00
  TRACK 02 AUDIO
    INDEX 01 03:10:00
  TRACK 03 AUDIO
    INDEX 01 02:00:00
`)
	if err != nil {
		t.Fatal(err)
	}
	if err := sh.ValidateTimeline(); err == nil {
		t.Fatal("时间轴倒退应当拒绝切分")
	}
}

// 多 FILE 一轨一文件（只补标签）本来就没有 INDEX，不能因此拒绝。
func TestValidateTimelineAllowsOneTrackPerFile(t *testing.T) {
	sh, err := Parse(`FILE "01.mp3" MP3
  TRACK 01 AUDIO
    TITLE "一"
FILE "02.mp3" MP3
  TRACK 02 AUDIO
    TITLE "二"
`)
	if err != nil {
		t.Fatal(err)
	}
	if err := sh.ValidateTimeline(); err != nil {
		t.Fatalf("一轨一文件不该要求 INDEX：%v", err)
	}
}

package cue

import (
	"os"
	"path/filepath"
	"testing"
)

// 单曲 cue 也应走「补标签 + 改名」，不需要 ffmpeg 重切（审计第七份 minor 1）。
func TestOneTrackPerFileSingleTrack(t *testing.T) {
	sh, err := Parse("FILE \"song.flac\"\n  TRACK 01 AUDIO\n    TITLE \"晴天\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if !sh.OneTrackPerFile() {
		t.Fatal("1 个 FILE + 1 个 TRACK 应属于一轨一文件")
	}
	// 没有 FILE 行的单轨 cue 同样成立
	sh2, err := Parse("TRACK 01 AUDIO\n  TITLE \"晴天\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if !sh2.OneTrackPerFile() {
		t.Fatal("无 FILE 行的单轨 cue 也应属于一轨一文件")
	}
	// 一个 FILE 挂两轨仍然是整轨写法
	sh3, err := Parse("FILE \"cd.flac\"\n  TRACK 01 AUDIO\n  INDEX 01 00:00:00\n  TRACK 02 AUDIO\n  INDEX 01 03:20:00\n")
	if err != nil {
		t.Fatal(err)
	}
	if sh3.OneTrackPerFile() {
		t.Fatal("一个 FILE 挂两轨不能算一轨一文件")
	}
}

// 非法时间戳要按「没读到 INDEX」处理，交给 ValidateTimeline 拒绝（minor 2）。
func TestParseStampRejectsOutOfRange(t *testing.T) {
	cases := []struct {
		s    string
		want float64
		ok   bool
	}{
		{"00:10:25", 10.0 + 25.0/75, true},
		{"03:20", 200, true},
		{"00:99:99", 0, false},
		{"00:10:99", 0, false},
		{"xx:yy", 0, false},
		{"1:2:3:4", 0, false},
	}
	for _, c := range cases {
		v, ok := parseStamp(c.s)
		if ok != c.ok || (ok && v != c.want) {
			t.Fatalf("parseStamp(%q)=%v,%v，期望 %v,%v", c.s, v, ok, c.want, c.ok)
		}
	}
	sh, err := Parse("FILE \"cd.flac\"\n TRACK 01 AUDIO\n INDEX 01 00:00:00\n TRACK 02 AUDIO\n INDEX 01 00:99:99\n")
	if err != nil {
		t.Fatal(err)
	}
	if err := sh.ValidateTimeline(); err == nil {
		t.Fatal("非法 INDEX 必须被时间轴校验拒绝")
	}
}

// 重跑补标签时按「曲号 + 歌名」认领，多个候选或歌名对不上就报歧义（major 1）。
func TestFindByTrackNoMatchesTitle(t *testing.T) {
	dir := t.TempDir()
	right := filepath.Join(dir, "01 - 晴天.flac")
	other := filepath.Join(dir, "01 - 别的歌.flac")
	if err := os.WriteFile(right, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got, amb := findByTrackNo(dir, 1, "晴天"); got != right || amb {
		t.Fatalf("应按歌名认领，得到 %q amb=%v", got, amb)
	}
	if _, amb := findByTrackNo(dir, 1, "第三首歌"); !amb {
		t.Fatal("同曲号但歌名对不上应报歧义，不能硬认")
	}
	// 再放一个同名不同扩展的副本 → 两个都匹配，必须拒绝
	dup := filepath.Join(dir, "01 - 晴天.mp3")
	if err := os.WriteFile(dup, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got, amb := findByTrackNo(dir, 1, "晴天"); got != "" || !amb {
		t.Fatalf("多个同名候选必须报歧义，得到 %q amb=%v", got, amb)
	}
	// cue 没写歌名时，该曲号只有一个文件才敢认
	if err := os.Remove(dup); err != nil {
		t.Fatal(err)
	}
	os.Remove(right)
	if got, amb := findByTrackNo(dir, 1, ""); got != other || amb {
		t.Fatalf("无歌名且唯一候选应认领，得到 %q amb=%v", got, amb)
	}
}

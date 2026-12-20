package cue

// 带封面的 CUE 分轨曾经每轨都切成「本轨起点到整轨结尾」：-t 写在 -i src 之后、
// -i cover 之前，被 ffmpeg 当成封面输入的选项，输出端没有时长限制。参数位置的
// 断言只能证明「-t 存在」，所以这里真的跑一遍 ffmpeg 量输出时长。

import (
	"context"
	"os/exec"
	"path/filepath"
	"testing"
)

func hasFFmpeg() bool { return FindFFmpeg() != "" }

func ffmpegRun(t *testing.T, args ...string) {
	t.Helper()
	cmd := exec.Command(FindFFmpeg(), append([]string{"-hide_banner", "-loglevel", "error", "-y"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg 失败：%v\n%s", err, out)
	}
}

// TestBuildArgsTrimAppliesToOutputWithCover 真实切一段：10 秒整轨，从 2 秒切 3 秒，
// 带封面，输出时长必须是 3 秒而不是 8 秒。
func TestBuildArgsTrimAppliesToOutputWithCover(t *testing.T) {
	if !hasFFmpeg() {
		t.Skip("本机没有 ffmpeg")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "整轨.flac")
	dst := filepath.Join(dir, "第3轨.flac")
	cover := filepath.Join(dir, "cover.png")
	ffmpegRun(t, "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100", "-t", "10", "-c:a", "flac", src)
	ffmpegRun(t, "-f", "lavfi", "-i", "color=c=black:s=64x64", "-frames:v", "1", cover)

	sh := &Sheet{Album: "整轨", Tracks: []Track{
		{No: 1, Title: "一", Start: 0, indexed: true},
		{No: 2, Title: "二", Start: 2, indexed: true},
	}}
	args := buildArgs(src, dst, Track{No: 2, Title: "二", Start: 2}, 3, cover, sh, 2)
	if err := exec.Command(FindFFmpeg(), args...).Run(); err != nil {
		t.Fatalf("按 buildArgs 参数切分失败：%v", err)
	}
	got := ProbeDurationCtx(context.Background(), dst)
	if got < 2.5 || got > 3.5 {
		t.Fatalf("输出时长应约 3 秒（-t 被封面吃掉时会变成 8 秒），实际 %.3f", got)
	}
	// 封面必须真的被贴进去，否则这条用例只证明了时长（用文件大小判会误报：
	// 10 秒单声道正弦 flac 本身就只有几十 KB）
	probe := exec.Command(FindFFmpeg(), "-hide_banner", "-loglevel", "error", "-i", dst,
		"-map", "0:v:0", "-c", "copy", "-f", "null", "-")
	if out, err := probe.CombinedOutput(); err != nil {
		t.Fatalf("输出里没有封面流：%v\n%s", err, out)
	}
}

// TestBuildArgsTrimAfterAllInputs 不依赖 ffmpeg 的位置断言：-t 必须排在最后一个
// -i 之后，防止有人再把它挪回输入侧。
func TestBuildArgsTrimAfterAllInputs(t *testing.T) {
	args := buildArgs("src.flac", "dst.flac", Track{No: 2, Start: 4}, 6, "cover.jpg", nil, 2)
	lastInput, trimAt := -1, -1
	for i, a := range args {
		switch a {
		case "-i":
			lastInput = i
		case "-t":
			trimAt = i
		}
	}
	if trimAt < 0 {
		t.Fatalf("dur>0 必须带 -t：%v", args)
	}
	if trimAt < lastInput {
		t.Fatalf("-t 必须在最后一个 -i 之后（否则会被当成输入选项）：%v", args)
	}

}

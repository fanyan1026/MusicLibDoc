package avio

import (
	"os/exec"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
)

func TestFindFFmpegUsesEnvOverride(t *testing.T) {
	p, err := exec.LookPath("go")
	if err != nil {
		t.Skip("当前环境没有 go 可执行文件")
	}
	t.Setenv(envkeys.MusicLibFFmpeg, p)
	if got := FindFFmpeg(); got != p {
		t.Fatalf("MUSICLIB_FFMPEG 未生效：want=%s got=%s", p, got)
	}
}

func TestFindFFprobeUsesEnvOverride(t *testing.T) {
	p, err := exec.LookPath("go")
	if err != nil {
		t.Skip("当前环境没有 go 可执行文件")
	}
	t.Setenv(envkeys.MusicLibFFprobe, p)
	if got := FindFFprobe(); got != p {
		t.Fatalf("MUSICLIB_FFPROBE 未生效：want=%s got=%s", p, got)
	}
}

func TestFindFFmpegInvalidOverrideFallsBack(t *testing.T) {
	t.Setenv(envkeys.MusicLibFFmpeg, "/musiclibdoc/definitely/not/ffmpeg")
	if got := FindFFmpeg(); got == "/musiclibdoc/definitely/not/ffmpeg" {
		t.Fatal("无效的路径覆盖不应被采用")
	}
}

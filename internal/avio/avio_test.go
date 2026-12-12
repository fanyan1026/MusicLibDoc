package avio

import (
	"testing"
)

func TestCommandCarriesExecutableAndArgs(t *testing.T) {
	cmd := Command("ffmpeg", "-v", "error", "-i", "in.flac")
	if len(cmd.Args) != 5 || cmd.Args[0] != "ffmpeg" || cmd.Args[1] != "-v" || cmd.Args[4] != "in.flac" {
		t.Fatalf("命令参数未完整保留：%v", cmd.Args)
	}
}

func TestLookPathRejectsMissingCommand(t *testing.T) {
	if _, err := LookPath("musiclibdoc-definitely-missing-command"); err == nil {
		t.Fatal("不存在的命令应返回错误")
	}
}

package cue

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestCheckSplitTargetsReturnsTargetDuplicateCode(t *testing.T) {
	sh := &Sheet{
		Album:  "Album",
		Artist: "Artist",
		Tracks: []Track{
			{No: 1, Title: "Same", Artist: "Artist", Start: 0},
			{No: 1, Title: "Same", Artist: "Artist", Start: 100},
		},
	}
	err := checkSplitTargets(sh, t.TempDir(), SplitOptions{})
	if err == nil {
		t.Fatal("批内目标重名时应整批拒绝")
	}
	appErr, ok := core.AppErrorOf(err)
	if !ok || appErr.Code != "cue_target_duplicate" {
		t.Fatalf("错误应带 cue_target_duplicate，实际 %#v", err)
	}
	if appErr.Params["first"] != 1 || appErr.Params["second"] != 1 {
		t.Fatalf("错误参数 = %#v", appErr.Params)
	}
}

func TestCheckSplitTargetsReturnsTargetExistsCode(t *testing.T) {
	outDir := t.TempDir()
	sh := &Sheet{
		Album:  "Album",
		Artist: "Artist",
		Tracks: []Track{{No: 1, Title: "Song", Artist: "Artist", Start: 0}},
	}
	// 用实际输出名建一个占位文件，模拟上次切到一半留下的分轨。
	name := OutputName(sh.Tracks[0])
	if err := os.WriteFile(filepath.Join(outDir, name), []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}

	err := checkSplitTargets(sh, outDir, SplitOptions{})
	if err == nil {
		t.Fatal("目标已存在时应拒绝")
	}
	appErr, ok := core.AppErrorOf(err)
	if !ok || appErr.Code != "cue_target_exists" {
		t.Fatalf("错误应带 cue_target_exists，实际 %#v", err)
	}
	if appErr.Params["file"] != name {
		t.Fatalf("错误参数 file=%v，期望 %q", appErr.Params["file"], name)
	}
}

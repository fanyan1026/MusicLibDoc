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

// 续切/覆盖时输出目录就是整轨所在目录、且整轨文件名撞上某轨输出名：
// 整轨原文件绝不能被当旧分轨备份后删除，必须整批拒绝且内容不变。
func TestSplitAllRejectsTargetSameAsSourceAudio(t *testing.T) {
	dir := t.TempDir()
	const audioName = "02 - 第二首.flac"
	audio := writeAudio(t, dir, audioName)
	useFakeFFmpeg(t, "ok")
	sh := &Sheet{Album: "专辑", Artist: "歌手", File: audioName, Tracks: []Track{
		{No: 1, Title: "第一首", Artist: "歌手", Start: 0, Duration: 100, indexed: true},
		{No: 2, Title: "第二首", Artist: "歌手", Start: 100, Duration: 100, indexed: true},
	}}
	for _, opt := range []SplitOptions{{Overwrite: true}, {Resume: true}} {
		opt.OutDir = dir
		opt.Total = 200
		files, err := SplitAll(sh, dir, opt)
		if err == nil {
			t.Fatalf("整轨被当成输出目标时必须拒绝（opt=%+v）", opt)
		}
		appErr, ok := core.AppErrorOf(err)
		if !ok || appErr.Code != "cue_target_is_source" {
			t.Fatalf("错误应带 cue_target_is_source，实际 %#v", err)
		}
		if len(files) != 0 {
			t.Fatalf("拒绝时不应切出任何文件：%v", files)
		}
		if data, rerr := os.ReadFile(audio); rerr != nil || string(data) != "audio" {
			t.Fatalf("整轨原文件被改动：%q err=%v", data, rerr)
		}
	}
	// 同一整轨换到别的输出目录时正常放行（避免误把整目录都拒了）。
	useFakeFFmpeg(t, "ok")
	out := t.TempDir()
	files, err := SplitAll(sh, dir, SplitOptions{OutDir: out, Total: 200, Overwrite: true})
	if err != nil {
		t.Fatalf("输出到其他目录不应被拒：%v", err)
	}
	if len(files) != 2 {
		t.Fatalf("应切出 2 轨，实际 %v", files)
	}
	if data, rerr := os.ReadFile(audio); rerr != nil || string(data) != "audio" {
		t.Fatalf("正常切分不应改动整轨原文件：%q err=%v", data, rerr)
	}
}

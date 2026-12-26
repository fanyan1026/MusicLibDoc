package cue

// CUE 分轨整路径长度预检：单段文件名合规不代表 目录+文件名 合规。

import (
	"errors"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestSplitTargetPathLenForWindows(t *testing.T) {
	ok := `C:\Music\` + strings.Repeat("a", 150) + `\01 - 歌名.flac`
	if err := checkSplitTargetPathLenFor("windows", ok, 1); err != nil {
		t.Fatalf("未超 Windows 上限不应拒绝：%v", err)
	}
	long := `C:\Music\` + strings.Repeat("歌", 220) + `\01.flac`
	err := checkSplitTargetPathLenFor("windows", long, 3)
	if err == nil {
		t.Fatal("超过 Windows 整路径上限应拒绝")
	}
	if ae, ok := core.AppErrorOf(err); !ok || ae.Code != "cue_target_path_too_long" {
		t.Fatalf("应返回稳定错误码，实际 %#v", err)
	}
	if !strings.Contains(err.Error(), "第 3 轨输出路径过长") {
		t.Fatalf("错误信息应指出轨号与原因：%v", err)
	}
}

func TestSplitTargetPathLenForUnix(t *testing.T) {
	ok := "/music/" + strings.Repeat("a", 3000) + "/01.flac"
	if err := checkSplitTargetPathLenFor("linux", ok, 1); err != nil {
		t.Fatalf("未超 PATH_MAX 不应拒绝：%v", err)
	}
	long := "/music/" + strings.Repeat("歌", 1400) + "/01.flac" // 约 4200+ 字节
	if err := checkSplitTargetPathLenFor("linux", long, 2); err == nil {
		t.Fatal("超过 POSIX 整路径字节上限应拒绝")
	}
}

func TestCheckSplitTargetsRejectsTooLongPath(t *testing.T) {
	outDir := t.TempDir()
	longDir := outDir + string([]byte{'/'}) + strings.Repeat("d", 4100)
	sh := &Sheet{Album: "专辑", Artist: "歌手", Tracks: []Track{{No: 1, Title: "夜曲", Start: 0}}}
	err := checkSplitTargets(sh, longDir, SplitOptions{Overwrite: true})
	if err == nil {
		t.Fatal("整路径超限应在切分前拒绝，即使开启覆盖/续切")
	}
	if ae, ok := core.AppErrorOf(err); !ok || ae.Code != "cue_target_path_too_long" {
		t.Fatalf("应返回 cue_target_path_too_long，实际 %#v", err)
	}
}

func TestCheckSplitTargetsRejectsAbsFailure(t *testing.T) {
	old := splitTargetAbs
	splitTargetAbs = func(string) (string, error) { return "", errors.New("getwd failed") }
	t.Cleanup(func() { splitTargetAbs = old })

	sh := &Sheet{Album: "专辑", Artist: "歌手", Tracks: []Track{{No: 1, Title: "夜曲", Start: 0}}}
	err := checkSplitTargets(sh, "relative-output", SplitOptions{Overwrite: true})
	if err == nil {
		t.Fatal("无法解析绝对路径时应在切分前拒绝")
	}
	if ae, ok := core.AppErrorOf(err); !ok || ae.Code != "cue_target_path_invalid" {
		t.Fatalf("应返回 cue_target_path_invalid，实际 %#v", err)
	}
}

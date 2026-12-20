package cue

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 回归：重跑同一张 cue 不能静默覆盖上次切好的分轨，也不能等切到一半才发现。
func TestCheckSplitTargetsRefusesExisting(t *testing.T) {
	outDir := t.TempDir()
	tr := Track{No: 1, Title: "夜曲", Start: 0}
	sh := &Sheet{Album: "十一月的萧邦", Artist: "周杰伦", Tracks: []Track{tr, {No: 2, Title: "发如雪", Start: 200}}}
	name := OutputName(tr)
	if err := os.WriteFile(filepath.Join(outDir, name), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkSplitTargets(sh, outDir, SplitOptions{}); err == nil {
		t.Fatal("目标已存在时必须拒绝，不能静默覆盖")
	} else if !strings.Contains(err.Error(), name) {
		t.Fatalf("错误信息应指出冲突文件，实际：%v", err)
	}
	if err := checkSplitTargets(sh, outDir, SplitOptions{Overwrite: true}); err != nil {
		t.Fatalf("显式覆盖时不应拦：%v", err)
	}
}

// 分轨中间态必须是隐藏文件并保留扩展名，避免被扫描当成正式歌曲。
func TestSplitPartPathIsHiddenWithExt(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "01 - 夜曲.flac")
	tmp, err := uniquePartTempFile(dst)
	if err != nil {
		t.Fatalf("生成中间态路径失败：%v", err)
	}
	if filepath.Dir(tmp) != filepath.Dir(dst) {
		t.Fatalf("中间态应与目标同目录：%s", tmp)
	}
	if !strings.HasPrefix(filepath.Base(tmp), ".") {
		t.Fatalf("中间态必须是隐藏文件：%s", tmp)
	}
	if filepath.Ext(tmp) != ".flac" {
		t.Fatalf("中间态要保留扩展名：%s", tmp)
	}
	if tmp == dst {
		t.Fatal("中间态不能等于目标")
	}
}

// 中间态和备份都必须用唯一名字：固定 .mldpart/.mldbak 一旦恰好是用户文件，
// 旧实现的 os.Remove 会在覆盖/切轨前把它删掉。
func TestSplitUniquePathsDoNotReuseUserFiles(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "01 - 夜曲.flac")
	fixedPart := filepath.Join(dir, ".01 - 夜曲"+partSuffix+".flac")
	if err := os.WriteFile(fixedPart, []byte("用户文件"), 0o644); err != nil {
		t.Fatal(err)
	}
	p1, err := uniquePartTempFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := uniquePartTempFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if p1 == fixedPart || p2 == fixedPart {
		t.Fatalf("唯一中间态不能复用固定 .mldpart 路径：%s", fixedPart)
	}
	if p1 == p2 {
		t.Fatalf("两次生成的中间态路径应不同：%s", p1)
	}
	if data, err := os.ReadFile(fixedPart); err != nil || string(data) != "用户文件" {
		t.Fatalf("固定 .mldpart 用户文件被改动：%q err=%v", data, err)
	}
	if !strings.HasPrefix(filepath.Base(p1), ".") || filepath.Ext(p1) != ".flac" {
		t.Fatalf("唯一中间态仍须隐藏并保留扩展名：%s", p1)
	}

	b1, err := uniqueBackupPath(dst)
	if err != nil {
		t.Fatal(err)
	}
	if b1 == dst || !strings.Contains(filepath.Base(b1), ".mldbak") {
		t.Fatalf("备份名不应等于目标，且要带 .mldbak 标记：%s", b1)
	}
}

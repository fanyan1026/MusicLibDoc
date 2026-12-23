package organize

// 「cue 指向的整轨不进整理」的单元测试：只靠文件名比对，不读音频内容。

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDropCueWholeTracks(t *testing.T) {
	dir := t.TempDir()
	// 整轨 whole.flac 被 cue 指向，other.flac 是普通曲目
	for _, n := range []string{"whole.flac", "other.flac", "album.cue"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// cue 里写的是大写扩展名：比对必须不区分大小写
	cueText := "FILE \"WHoLe.FLAC\" WAVE\nTRACK 01 AUDIO\nTITLE \"a\"\nINDEX 01 00:00:00\n"
	if err := os.WriteFile(filepath.Join(dir, "album.cue"), []byte(cueText), 0o644); err != nil {
		t.Fatal(err)
	}
	files := []string{filepath.Join(dir, "whole.flac"), filepath.Join(dir, "other.flac")}
	got, skipped := dropCueWholeTracks(files)
	if skipped != 1 {
		t.Fatalf("跳过 %d 首，想要 1", skipped)
	}
	if len(got) != 1 || filepath.Base(got[0]) != "other.flac" {
		t.Fatalf("保留 %v，想要只有 other.flac", got)
	}
}

func TestDropCueWholeTracksNoCue(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.flac")
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, skipped := dropCueWholeTracks([]string{p})
	if skipped != 0 || len(got) != 1 {
		t.Fatalf("没有 cue 时不该动任何文件：跳过 %d，保留 %v", skipped, got)
	}
}

// 待整理目录里的软链 .cue 不应被解析，否则库外 cue 文件可以影响整轨跳过判断。
func TestDropCueWholeTracksSkipsSymlinkCue(t *testing.T) {
	base := t.TempDir()
	inbox := filepath.Join(base, "inbox")
	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	whole := filepath.Join(inbox, "whole.flac")
	if err := os.WriteFile(whole, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	cueText := "FILE \"whole.flac\" WAVE\nTRACK 01 AUDIO\nTITLE \"a\"\nINDEX 01 00:00:00\n"
	externalCue := filepath.Join(outside, "album.cue")
	if err := os.WriteFile(externalCue, []byte(cueText), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(externalCue, filepath.Join(inbox, "album.cue")); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}

	got, skipped := dropCueWholeTracks([]string{whole})
	if skipped != 0 || len(got) != 1 || got[0] != whole {
		t.Fatalf("软链 cue 不应影响整轨过滤：跳过 %d，保留 %v", skipped, got)
	}
}

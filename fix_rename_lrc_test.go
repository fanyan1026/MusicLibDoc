package main

import (
	"os"
	"path/filepath"
	"testing"
)

// 目标 .lrc 已存在时不能再报“目标文件已存在”，应直接改用该文件且不丢数据。
func TestActRenameLrcAdoptsExistingTarget(t *testing.T) {
	dir := t.TempDir()
	cur := writeTestLRC(t, dir, "14 - 707 (伴奏).lrc")
	target := writeTestLRC(t, dir, "一支榴莲 - 707 (伴奏).lrc")
	track := Obj{
		"path":     filepath.Join(dir, "14 - 707 (伴奏).flac"),
		"lrc_path": cur,
		"lrc_name": filepath.Base(cur),
		"title":    "707 (伴奏)",
		"artist":   "一支榴莲",
	}
	issue := Obj{"extra": Obj{"expected_name": "一支榴莲 - 707 (伴奏).lrc"}}
	msg, err := actRenameLrc(track, issue, false, "")
	if err != nil {
		t.Fatalf("目标已存在时应改用而不是报错：%v", err)
	}
	if got := str(track["lrc_path"]); got != target {
		t.Fatalf("曲目应指向已存在的规范歌词，得到 %q，期望 %q", got, target)
	}
	if _, err := os.Stat(cur); err != nil {
		t.Fatalf("原歌词不应被删除：%v", err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("规范歌词不应被改动：%v", err)
	}
	if msg == "" {
		t.Fatal("应返回可展示的处理说明")
	}
}

func TestActRenameLrcAdoptDryRunDoesNotMutate(t *testing.T) {
	dir := t.TempDir()
	cur := writeTestLRC(t, dir, "old.lrc")
	target := writeTestLRC(t, dir, "一支榴莲 - 707 (伴奏).lrc")
	track := Obj{"path": filepath.Join(dir, "old.flac"), "lrc_path": cur, "lrc_name": "old.lrc"}
	issue := Obj{"extra": Obj{"expected_name": "一支榴莲 - 707 (伴奏).lrc"}}
	if _, err := actRenameLrc(track, issue, true, ""); err != nil {
		t.Fatalf("预检不应报错：%v", err)
	}
	if got := str(track["lrc_path"]); got != cur {
		t.Fatalf("预检不应修改曲目路径，得到 %q", got)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("预检不应改动目标歌词：%v", err)
	}
}

// 同目录已有规范命名歌词时，扫描给出“改用同名歌词”动作，避免用户点了才撞名失败。
func TestInspectTrackSuggestsAdoptWhenNamedLrcExists(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "一支榴莲", "荒芜之境")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	audio := filepath.Join(dir, "14 - 707 (伴奏).flac")
	if err := os.WriteFile(audio, []byte("not a real flac"), 0o644); err != nil {
		t.Fatal(err)
	}
	cur := writeTestLRC(t, dir, "伴奏.lrc")
	writeTestLRC(t, dir, "一支榴莲 - 707 (伴奏).lrc")
	rec := inspectTrack(audio, cur, Obj{})
	found := false
	for _, i := range issueList(rec) {
		if str(i["code"]) == "filename_mismatch" {
			found = true
			if str(i["fix"]) != "adopt_named_lrc" {
				t.Fatalf("应给出 adopt_named_lrc，得到 %q（detail=%s）", str(i["fix"]), str(i["detail"]))
			}
			if str(getExtra(i)["target_lrc"]) == "" {
				t.Fatal("应带上已存在的规范歌词路径")
			}
		}
	}
	if !found {
		t.Fatal("期望出现 filename_mismatch 提醒")
	}
}

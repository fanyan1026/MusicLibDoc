package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 标记纯音乐用的曲目 + 临时数据目录，开启自动备份。
func initInstrumentalTest(t *testing.T, audioPath string) Obj {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()
	cfg := loadConfig()
	cfg["auto_backup"] = true
	if err := saveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	return Obj{
		"id": "t1", "path": audioPath, "name": filepath.Base(audioPath),
		"title": "测试曲", "artist": "测试歌手", "album": "测试专辑",
		"status": "bad", "issues": []interface{}{
			Obj{"code": "lyric_missing", "level": "high", "fix": "download_lyric"},
		},
	}
}

// 纯音乐被错配挂了带歌词的 .lrc：人工标记纯音乐应备份后替换为占位歌词。
func TestInstrumentalReplacesWrongLyricWithBackup(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "song.flac")
	if err := os.WriteFile(audio, []byte("fake flac"), 0o600); err != nil {
		t.Fatal(err)
	}
	lrc := filepath.Join(dir, "song.lrc")
	wrongLyric := "[ti:错误的歌]\n[ar:别人]\n[00:10.00]这是一份错配的带歌词文件\n"
	if err := os.WriteFile(lrc, []byte(wrongLyric), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := initInstrumentalTest(t, audio)
	rec["lrc_path"] = lrc
	rec["lrc_name"] = "song.lrc"

	ok, msg := setFlag(rec, "instrumental", true, false)
	if !ok {
		t.Fatal("标记纯音乐应成功")
	}
	if !strings.Contains(msg, "替换") || !strings.Contains(msg, "备份") {
		t.Fatalf("提示应说明已替换并备份，得到：%s", msg)
	}
	got, err := os.ReadFile(lrc)
	if err != nil {
		t.Fatal(err)
	}
	if !isPlaceholderLrc(lrc) || strings.Contains(string(got), "这是一份错配") {
		t.Fatalf("错配歌词应被替换为占位歌词，得到：%s", got)
	}
	if str(rec["lrc_path"]) != lrc {
		t.Fatalf("lrc_path 应保持指向同一路径，得到 %q", str(rec["lrc_path"]))
	}
	// 备份里应有原错配歌词。
	backupRoot := store.BackupRoot()
	found := false
	filepath.Walk(backupRoot, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		b, e := os.ReadFile(p)
		if e == nil && strings.Contains(string(b), "这是一份错配") {
			found = true
		}
		return nil
	})
	if !found {
		t.Fatal("原错配歌词应被备份")
	}
}

// 已是占位歌词时重复标记：幂等跳过，不应再次替换/改写。
func TestInstrumentalPlaceholderIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "song.flac")
	if err := os.WriteFile(audio, []byte("fake flac"), 0o600); err != nil {
		t.Fatal(err)
	}
	lrc := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(lrc, []byte("[by:乐库医生]\n[00:00.00]纯音乐，请欣赏\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := initInstrumentalTest(t, audio)
	rec["lrc_path"] = lrc
	rec["lrc_name"] = "song.lrc"

	ok, msg := setFlag(rec, "instrumental", true, false)
	if !ok {
		t.Fatal("标记纯音乐应成功")
	}
	if strings.Contains(msg, "替换") {
		t.Fatalf("已是占位歌词不应提示替换，得到：%s", msg)
	}
}

// dryRun 预检：提示将替换，但不写盘、不改 rec 的歌词字段。
func TestInstrumentalDryRunDoesNotWrite(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "song.flac")
	if err := os.WriteFile(audio, []byte("fake flac"), 0o600); err != nil {
		t.Fatal(err)
	}
	lrc := filepath.Join(dir, "song.lrc")
	wrongLyric := "[ti:错误的歌]\n[00:10.00]错配歌词\n"
	if err := os.WriteFile(lrc, []byte(wrongLyric), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := initInstrumentalTest(t, audio)
	rec["lrc_path"] = lrc
	rec["lrc_name"] = "song.lrc"

	ok, msg := setFlag(rec, "instrumental", true, true)
	if !ok {
		t.Fatal("预检应通过")
	}
	if !strings.Contains(msg, "预检") || !strings.Contains(msg, "替换") {
		t.Fatalf("预检应提示将替换，得到：%s", msg)
	}
	got, _ := os.ReadFile(lrc)
	if string(got) != wrongLyric {
		t.Fatalf("dryRun 不应改写歌词，得到：%s", got)
	}
}

// 扫描恢复标记 / 批量自动写占位用的 writePlaceholder：不覆盖已有歌词。
func TestWritePlaceholderKeepsExistingLyric(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "song.flac")
	if err := os.WriteFile(audio, []byte("fake flac"), 0o600); err != nil {
		t.Fatal(err)
	}
	lrc := filepath.Join(dir, "song.lrc")
	userLyric := "[ti:用户自己放的]\n[00:00.00]我的歌词\n"
	if err := os.WriteFile(lrc, []byte(userLyric), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := initInstrumentalTest(t, audio)

	p := writePlaceholder(rec)
	if p != lrc {
		t.Fatalf("应返回已有歌词路径，得到 %q", p)
	}
	got, _ := os.ReadFile(lrc)
	if string(got) != userLyric {
		t.Fatalf("writePlaceholder 不应覆盖已有歌词，得到：%s", got)
	}
}

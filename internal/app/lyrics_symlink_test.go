package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func TestSaveLyricsRejectsSymlinkTargetAndOutsideTrack(t *testing.T) {
	root := t.TempDir()
	useTempConfig(t, map[string]any{"music_dirs": []string{root}})
	audio := filepath.Join(root, "song.flac")
	if err := os.WriteFile(audio, []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	secretDir := t.TempDir()
	secret := filepath.Join(secretDir, "config.json")
	if err := os.WriteFile(secret, []byte(`{"cookies":"COOKIE-SECRET"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "song.lrc")
	if err := os.Symlink(secret, target); err != nil {
		t.Skipf("当前环境不能创建文件符号链接：%v", err)
	}

	track := model.Track{ID: "t1", Path: audio}
	_, fail := New().Lyrics.SaveLyrics(track, "[00:01.00]new\n", false, nil)
	if fail == nil || fail.Status != 403 || fail.Code != "track_path_outside_library" {
		t.Fatalf("歌词目标为符号链接时应被 403 拒绝：%+v", fail)
	}
	if _, err := os.Lstat(target + ".bak"); !os.IsNotExist(err) {
		t.Fatalf("拒绝写入后不应生成歌词备份：%v", err)
	}
	if got, err := os.ReadFile(secret); err != nil || !strings.Contains(string(got), "COOKIE-SECRET") {
		t.Fatalf("库外文件不应被改写或泄露：%q err=%v", got, err)
	}
	if fi, err := os.Lstat(target); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("拒绝写入后原符号链接应保持不动：fi=%v err=%v", fi, err)
	}

	outsideDir := t.TempDir()
	outsideAudio := filepath.Join(outsideDir, "outside.flac")
	if err := os.WriteFile(outsideAudio, []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, fail := New().Lyrics.SaveLyrics(model.Track{Path: outsideAudio}, "[00:01.00]new\n", true, nil); fail == nil || fail.Status != 403 {
		t.Fatalf("音乐目录外的曲目预检也应返回 403：%+v", fail)
	}

	// 正常路径仍应允许保存。
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if _, fail := New().Lyrics.SaveLyrics(track, "[00:01.00]new\n", false, nil); fail != nil {
		t.Fatalf("音乐目录内正常保存应成功：%+v", fail)
	}
	if raw, err := os.ReadFile(target); err != nil || !strings.Contains(string(raw), "new") {
		t.Fatalf("正常保存的歌词内容不对：%q err=%v", raw, err)
	}
}

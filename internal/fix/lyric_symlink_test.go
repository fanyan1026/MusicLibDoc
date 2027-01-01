package fix

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
)

func localMP3ID3v23(body []byte) []byte {
	hdr := []byte{'I', 'D', '3', 3, 0, 0,
		byte((len(body) >> 21) & 0x7f),
		byte((len(body) >> 14) & 0x7f),
		byte((len(body) >> 7) & 0x7f),
		byte(len(body) & 0x7f)}
	return append(append(hdr, body...), 0xFF, 0xFB, 0x90, 0x64, 0, 0)
}

func symlinkFileOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("当前环境不能创建文件符号链接：%v", err)
	}
	t.Cleanup(func() { _ = os.Remove(link) })
}

func TestWriteTextWithBackupLockedRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	secretDir := t.TempDir()
	secret := filepath.Join(secretDir, "config.json")
	if err := os.WriteFile(secret, []byte(`{"cookies":"COOKIE-SECRET"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "song.lrc")
	symlinkFileOrSkip(t, secret, target)

	err := WriteTextWithBackupLocked(target, "[00:01.00]new\n")
	if err == nil || !strings.Contains(err.Error(), "非普通歌词文件") {
		t.Fatalf("覆盖符号链接歌词目标应被拒绝，实际 err=%v", err)
	}
	if _, err := os.Lstat(target + ".bak"); !os.IsNotExist(err) {
		t.Fatalf("拒绝写入后不应生成 .bak：%v", err)
	}
	if got, err := os.ReadFile(secret); err != nil || !strings.Contains(string(got), "COOKIE-SECRET") {
		t.Fatalf("库外文件不应被改写或泄露：%q err=%v", got, err)
	}
}

func TestWriteTextVerifiedRejectsSymlink(t *testing.T) {
	dir := t.TempDir()
	secretDir := t.TempDir()
	secret := filepath.Join(secretDir, "config.json")
	if err := os.WriteFile(secret, []byte(`{"cookies":"COOKIE-SECRET"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "song.lrc")
	symlinkFileOrSkip(t, secret, target)

	err := WriteTextVerified(target, "[00:01.00]new\n")
	if err == nil || !strings.Contains(err.Error(), "非普通歌词文件") {
		t.Fatalf("WriteTextVerified 应拒绝符号链接目标，实际 err=%v", err)
	}
	if de, ok := core.DetailErrorOf(err); !ok || de.Code != "lrc_write_io" {
		t.Fatalf("应返回 lrc_write_io，实际 %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".*.mltx-*")); len(left) != 0 {
		t.Fatalf("拒绝写入后不应生成留底文件：%v", left)
	}
	if got, err := os.ReadFile(secret); err != nil || !strings.Contains(string(got), "COOKIE-SECRET") {
		t.Fatalf("库外文件不应被改写或泄露：%q err=%v", got, err)
	}
	if fi, err := os.Lstat(target); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("拒绝后原符号链接应保持不变：fi=%v err=%v", fi, err)
	}
}

func TestActExportInlineRejectsSymlinkLrcTarget(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	audio := filepath.Join(dir, "song.mp3")
	body := append(media.TextFrameVersion(3, "TIT2", "song"), media.TextFrameVersion(3, "TPE1", "artist")...)
	if err := os.WriteFile(audio, localMP3ID3v23(body), 0o600); err != nil {
		t.Fatal(err)
	}
	lyricsText := "[00:01.00]hello\n"
	if err := media.WriteAudioTags(audio, nil, &lyricsText, false); err != nil {
		t.Fatalf("构造内嵌歌词夹具失败：%v", err)
	}
	if info, err := media.ReadAudio(audio); err != nil || len(info.Lyrics) == 0 {
		t.Fatalf("夹具应包含内嵌歌词：info=%+v err=%v", info, err)
	}
	secretDir := t.TempDir()
	secret := filepath.Join(secretDir, "config.json")
	if err := os.WriteFile(secret, []byte(`{"cookies":"COOKIE-SECRET"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "song.lrc")
	symlinkFileOrSkip(t, secret, dest)

	_, err := testActExportInline(map[string]any{"path": audio}, map[string]any{"overwrite": true}, false)
	if err == nil || !strings.Contains(err.Error(), "不在音乐目录内") {
		t.Fatalf("同名 .lrc 为符号链接时应被拒绝，实际 err=%v", err)
	}
	if _, err := os.Lstat(dest + ".bak"); !os.IsNotExist(err) {
		t.Fatalf("拒绝写入后不应生成 .bak：%v", err)
	}
	if got, err := os.ReadFile(secret); err != nil || !strings.Contains(string(got), "COOKIE-SECRET") {
		t.Fatalf("库外文件不应被改写或泄露：%q err=%v", got, err)
	}
}

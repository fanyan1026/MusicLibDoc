package fix

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/state"
)

func TestLrcNewline(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"a\r\nb", "\r\n"},
		{"a\nb", "\n"},
		{"a\rb", "\r"},
		{"", "\n"},
	}
	for _, c := range cases {
		if got := lrcNewline([]byte(c.raw)); got != c.want {
			t.Errorf("lrcNewline(%q)=%q，应为 %q", c.raw, got, c.want)
		}
	}
}

func TestApplyLRCNewline(t *testing.T) {
	text := "a\nb\r\nc\rd"
	if got := applyLRCNewline(text, "\n"); got != text {
		t.Fatalf("LF 模式不应改写，实际 %q", got)
	}
	if got := applyLRCNewline(text, "\r\n"); got != "a\r\nb\r\nc\r\nd" {
		t.Fatalf("CRLF=%q", got)
	}
	if got := applyLRCNewline(text, "\r"); got != "a\rb\rc\rd" {
		t.Fatalf("CR=%q", got)
	}
}

func TestInlineCapable(t *testing.T) {
	for _, p := range []string{"a.flac", "a.MP3", "a.mp3", "a.wav", "a.ape", "a.dsf"} {
		if !inlineCapable(p) {
			t.Errorf("%s 应支持内嵌歌词", p)
		}
	}
	for _, p := range []string{"a.m4a", "a.ogg", "a.dff", ""} {
		if inlineCapable(p) {
			t.Errorf("%s 不应支持内嵌歌词", p)
		}
	}
}

func TestManualOfAndLyricLocked(t *testing.T) {
	if testManualOf(nil) != nil {
		t.Fatal("nil 记录的 manual 应为 nil")
	}
	rec := map[string]any{"manual": map[string]any{"instrumental": true}}
	if !testLyricLocked(rec) {
		t.Fatal("人工标记纯音乐应锁定歌词")
	}
	if testLyricLocked(map[string]any{"perfect": true}) != true {
		t.Fatal("perfect 应锁定歌词")
	}
	if testLyricLocked(map[string]any{}) {
		t.Fatal("普通记录不应锁定歌词")
	}
	if testLyricLocked(nil) {
		t.Fatal("nil 记录不应锁定歌词")
	}
}

func TestFileSig(t *testing.T) {
	if FileSig("") != "" {
		t.Fatal("空路径应返回空签名")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "a.lrc")
	if err := os.WriteFile(p, []byte("[00:01]hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	sig := FileSig(p)
	if len(sig) != 32 {
		t.Fatalf("MD5 签名应为 32 位，实际 %q", sig)
	}
	if sig != FileSig(p) {
		t.Fatal("同一文件签名应稳定")
	}
}

func TestFileSigInternalPreservesFailureReasons(t *testing.T) {
	if _, err := fileSig(""); err == nil {
		t.Fatal("空路径应返回明确错误")
	}
	missing := filepath.Join(t.TempDir(), "missing.lrc")
	if _, err := fileSig(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("不存在的歌词应保留 ErrNotExist，实际 %v", err)
	}
	if _, err := fileSig(t.TempDir()); err == nil {
		t.Fatal("目录路径应返回错误")
	}
	huge := filepath.Join(t.TempDir(), "huge.lrc")
	if err := os.WriteFile(huge, make([]byte, (8<<20)+1), 0o600); err != nil {
		t.Fatal(err)
	}
	sig, err := fileSig(huge, func(string, string) {})
	if sig != "" || !errors.Is(err, errLyricTooLarge) {
		t.Fatalf("超限歌词应返回空签名与 errLyricTooLarge，实际 sig=%q err=%v", sig, err)
	}
}

func TestIsPlaceholderLrc(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.lrc")
	if IsPlaceholderLrc(p) {
		t.Fatal("不存在的文件不应判为占位歌词")
	}
	text := "[by:乐库医生]\n[00:00]纯音乐，请欣赏"
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if !IsPlaceholderLrc(p) {
		t.Fatal("带标记的占位歌词应识别成功")
	}
	if err := os.WriteFile(p, []byte("[00:01]真实歌词"), 0o600); err != nil {
		t.Fatal(err)
	}
	if IsPlaceholderLrc(p) {
		t.Fatal("真实歌词不应判为占位")
	}
}

func TestDropLyricIssuesKeepsEmptySlice(t *testing.T) {
	track := model.Track{Scan: state.Scan{Issues: []model.Issue{{Code: "lyric_missing"}, {Code: "tag_mismatch"}}}}
	dropLyricIssues(&track, false)
	if track.Issues == nil || len(track.Issues) != 0 {
		t.Fatalf("应保留空切片而不是 nil：%#v", track.Issues)
	}
}

// SetFlag 的成功消息码会直接当 message_code 透传给前端，空码会让英文界面
// 退回中文文案，所以每种成功分支都必须给码。
func TestSetFlagSuccessCodes(t *testing.T) {
	dir := t.TempDir()
	rec := map[string]any{"path": filepath.Join(dir, "a.flac")}
	if ok, code, msg, _ := testSetFlag(rec, "instrumental", true, true); !ok || code != "flag_instrumental_dry_create" {
		t.Fatalf("纯音乐预检码不对: ok=%v code=%q msg=%s", ok, code, msg)
	}
	if _, code, _, _ := testSetFlag(rec, "instrumental", false, true); code != "flag_instrumental_cleared" {
		t.Fatalf("取消纯音乐码不对: %q", code)
	}
	if _, code, _, _ := testSetFlag(rec, "perfect", false, true); code != "flag_perfect_cleared" {
		t.Fatalf("取消已处理码不对: %q", code)
	}
}

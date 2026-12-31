package scan

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func writeSparseLyric(t *testing.T, path string, size int64) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(size); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestCheckLrcFileTooLargeUsesDedicatedIssue(t *testing.T) {
	oldLog := logFallback
	logFallback = func(level, msg string) {}
	t.Cleanup(func() { logFallback = oldLog })

	path := filepath.Join(t.TempDir(), "huge.lrc")
	writeSparseLyric(t, path, core.MaxLyricFileBytes+1)
	c := &inspectCtx{lrcPath: path}
	c.checkLrcFile()
	if len(c.issues) != 1 || c.issues[0].Code != "lyric_too_large" || c.issues[0].Level != "high" {
		t.Fatalf("超限歌词应报独立问题码 lyric_too_large：%+v", c.issues)
	}
	if c.issues[0].Fix != "report" {
		t.Fatalf("超限歌词动作应为 report：%+v", c.issues[0])
	}
	if got := core.Str(c.issues[0].Extra["label"]); got != "歌词文件过大" {
		t.Fatalf("超限歌词应带中文标签，实际 %q", got)
	}
}

func TestDuplicateLyricsSkipsOversizedWithoutUnreadableWarn(t *testing.T) {
	oldLog := logFallback
	var logs []string
	logFallback = func(level, msg string) { logs = append(logs, level+"|"+msg) }
	t.Cleanup(func() { logFallback = oldLog })

	dir := t.TempDir()
	path := filepath.Join(dir, "huge.lrc")
	writeSparseLyric(t, path, core.MaxLyricFileBytes+1)
	tracks := []model.Track{
		{ID: "t1", Name: "A", LrcPath: path},
		{ID: "t2", Name: "B", LrcPath: path},
	}
	if hits := duplicateLyrics(tracks); len(hits) != 0 {
		t.Fatalf("超限歌词不应进入正文指纹判重：%+v", hits)
	}
	if len(logs) != 0 {
		t.Fatalf("超限歌词属于预期降级，不应再按不可读告警：%v", logs)
	}
}

func TestLrcSigArrTooLargeKeepsStatSignature(t *testing.T) {
	oldLog := logFallback
	logFallback = func(level, msg string) {}
	t.Cleanup(func() { logFallback = oldLog })

	path := filepath.Join(t.TempDir(), "huge.lrc")
	writeSparseLyric(t, path, core.MaxLyricFileBytes+1)
	sig := LrcSigArr(path)
	size, ok := sig[0].(int)
	if !ok || size <= 0 {
		t.Fatalf("超限歌词签名应保留文件大小而不是归零：%#v", sig)
	}
	if mt, ok := sig[1].(int64); !ok || mt <= 0 {
		t.Fatalf("超限歌词签名应保留 mtime：%#v", sig)
	}
	if sig[2] != "" {
		t.Fatalf("未读正文时 MD5 应为空：%#v", sig)
	}
	writeSparseLyric(t, path, core.MaxLyricFileBytes+1024)
	sig2 := LrcSigArr(path)
	if size2, _ := sig2[0].(int); size2 == size {
		t.Fatalf("超限歌词文件大小变化后签名应变化：%#v -> %#v", sig, sig2)
	}
}

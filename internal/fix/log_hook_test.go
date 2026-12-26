package fix_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/fix"
)

// 任务执行器注入的日志回调要能接住修复动作内的告警（带任务 ID）。
func TestFileSigUsesInjectedLogHook(t *testing.T) {
	p := filepath.Join(t.TempDir(), "huge.lrc")
	if err := os.WriteFile(p, make([]byte, (8<<20)+1), 0o600); err != nil {
		t.Fatal(err)
	}
	var got []string
	if sig := fix.FileSig(p, func(level, msg string) { got = append(got, level+":"+msg) }); sig != "" {
		t.Fatalf("超限歌词不应返回签名：%q", sig)
	}
	if len(got) != 1 || !strings.Contains(got[0], "read limit") {
		t.Fatalf("注入的日志回调应收到一条超限告警，实际 %v", got)
	}
}

// 未注入回调时回退到包级 Logf，保持现有装配方式不变。
func TestFileSigFallsBackToPackageLogf(t *testing.T) {
	old := fix.Logf
	t.Cleanup(func() { fix.Logf = old })
	var got []string
	fix.Logf = func(level, msg string) { got = append(got, level+":"+msg) }
	p := filepath.Join(t.TempDir(), "huge.lrc")
	if err := os.WriteFile(p, make([]byte, (8<<20)+1), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = fix.FileSig(p)
	if len(got) != 1 || !strings.Contains(got[0], "read limit") {
		t.Fatalf("未注入回调时应回退包级 Logf，实际 %v", got)
	}
}

// 写入标记前读不到歌词时，应把具体原因写进注入的任务日志，不只回一个空指纹。
func TestSetFlagLogsUnreadableLyricReason(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.lrc")
	rec := map[string]any{"lrc_path": missing}
	var got []string
	ok, code, _, _ := fix.SetFlag(rec, "perfect", true, false, func(level, msg string) {
		got = append(got, level+":"+msg)
	})
	if ok || code != "flag_lyrics_unreadable" {
		t.Fatalf("不存在的歌词不应写入标记：ok=%v code=%s", ok, code)
	}
	if len(got) != 1 || !strings.Contains(got[0], "missing.lrc") {
		t.Fatalf("应记录一条带歌词路径的失败原因，实际 %v", got)
	}
}

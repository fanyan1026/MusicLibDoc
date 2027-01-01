package organize

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
)

// 同大小文件被替换并改回 mtime 时，内容哈希必须拦住自动撤销。
func TestCheckRevertFingerprintRejectsSameSizeSameMTimeContentSwap(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "song.flac")
	if err := os.WriteFile(p, []byte("AAAA"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Unix(1700000000, 0)
	if err := os.Chtimes(p, old, old); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	h, err := intake.HashFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkRevertFingerprint(p, st, st.Size(), st.ModTime().UnixNano(), h, false); err != nil {
		t.Fatalf("内容指纹一致时应通过：%v", err)
	}
	// 同大小替换内容，并把 mtime 改回原值。
	if err := os.WriteFile(p, []byte("BBBB"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, old, old); err != nil {
		t.Fatal(err)
	}
	st2, _ := os.Stat(p)
	if st2.Size() != st.Size() || st2.ModTime().UnixNano() != st.ModTime().UnixNano() {
		t.Fatal("测试前提失效：大小/mtime 应保持一致")
	}
	err = checkRevertFingerprint(p, st2, st2.Size(), st2.ModTime().UnixNano(), h, false)
	if !errors.Is(err, ErrRevertNeedsConfirm) {
		t.Fatalf("内容指纹失配应拒绝自动撤销，实际 %v", err)
	}
	// 旧账本没有哈希时默认 fail-closed：同大小替换不能靠大小自动通过，必须人工确认。
	err = checkRevertFingerprint(p, st2, st2.Size(), st2.ModTime().UnixNano(), "", false)
	if !errors.Is(err, ErrRevertNeedsConfirm) || !errors.Is(err, ErrRevertLegacyNoFingerprint) {
		t.Fatalf("无哈希记录默认应要求人工确认，实际 %v", err)
	}
	// 用户明确确认旧账本后仍兼容按大小/mtime 辅助判断。
	if err := checkRevertFingerprint(p, st2, st2.Size(), st2.ModTime().UnixNano(), "", true); err != nil {
		t.Fatalf("旧账本确认后应允许按大小校验：%v", err)
	}
}

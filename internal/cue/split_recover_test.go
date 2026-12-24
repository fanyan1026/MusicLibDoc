package cue

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func isolateCueRecoveryDir(t *testing.T) {
	t.Helper()
	old, had := os.LookupEnv("TRIM_PKGVAR")
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()
	t.Cleanup(func() {
		if had {
			_ = os.Setenv("TRIM_PKGVAR", old)
		} else {
			_ = os.Unsetenv("TRIM_PKGVAR")
		}
		store.InitPathsForTest()
	})
}

// 模拟两次 rename 之间进程被杀：正式名缺失、隐藏备份仍在，启动恢复必须把
// 旧分轨搬回正式名并清掉清单。
func TestRecoverPendingRestoresBackupWhenTargetMissing(t *testing.T) {
	isolateCueRecoveryDir(t)
	out := t.TempDir()
	dst := filepath.Join(out, "01 - 第一首.flac")
	bak := filepath.Join(out, ".01 - 第一首.mldbak-abc.flac")
	if err := os.WriteFile(bak, []byte("旧分轨"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeCueRecoveryRecord(dst, bak); err != nil {
		t.Fatalf("写恢复清单失败：%v", err)
	}
	if err := RecoverPending(); err != nil {
		t.Fatalf("恢复失败：%v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "旧分轨" {
		t.Fatalf("正式分轨名应恢复为旧文件：%q err=%v", got, err)
	}
	if _, err := os.Stat(bak); !os.IsNotExist(err) {
		t.Fatalf("备份应改名回正式名：%v", err)
	}
	if _, err := os.Stat(cueRecoveryFile(dst)); !os.IsNotExist(err) {
		t.Fatalf("处理完成后清单应删除：%v", err)
	}
}

// 新文件已发布、只差删备份时被杀：保留正式新文件并清掉隐藏备份与清单。
func TestRecoverPendingKeepsPublishedTargetAndCleansBackup(t *testing.T) {
	isolateCueRecoveryDir(t)
	out := t.TempDir()
	dst := filepath.Join(out, "01 - 第一首.flac")
	bak := filepath.Join(out, ".01 - 第一首.mldbak-def.flac")
	if err := os.WriteFile(dst, []byte("新分轨"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bak, []byte("旧分轨"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeCueRecoveryRecord(dst, bak); err != nil {
		t.Fatal(err)
	}
	if err := RecoverPending(); err != nil {
		t.Fatalf("恢复失败：%v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "新分轨" {
		t.Fatalf("已发布的新分轨不能被覆盖：%q err=%v", got, err)
	}
	if _, err := os.Stat(bak); !os.IsNotExist(err) {
		t.Fatalf("已发布后旧备份应清理：%v", err)
	}
}

// 损坏/伪造的清单不能借恢复机制搬动任意路径。
func TestCueRecoveryRejectsForeignPaths(t *testing.T) {
	validDir := t.TempDir()
	validDst := filepath.Join(validDir, "a.flac")
	validBak := filepath.Join(validDir, ".a.mldbak-1.flac")
	if !validCueRecoveryPair(validDst, validBak) {
		t.Fatal("同目录隐藏备份应被允许")
	}
	other := t.TempDir()
	noBak := filepath.Join(validDir, "a.flac.bak")
	cases := [][2]string{
		{validDst, filepath.Join(other, ".a.mldbak-1.flac")},
		{validDst, noBak},
		{filepath.Join("relative", "a.flac"), validBak},
		{validDst, ""},
	}
	for _, c := range cases {
		if validCueRecoveryPair(c[0], c[1]) {
			t.Fatalf("不应允许非法恢复对：%v", c)
		}
	}
	// 损坏 JSON 只报错，不崩溃。
	isolateCueRecoveryDir(t)
	dir := cueRecoveryDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bad.json"), []byte("{oops"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := RecoverPending()
	if err == nil || !strings.Contains(err.Error(), "损坏") {
		t.Fatalf("损坏清单应报错但不执行恢复：%v", err)
	}
}

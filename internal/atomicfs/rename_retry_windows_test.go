//go:build windows

package atomicfs

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func withRenameRetryTestHooks(t *testing.T, rename func(string, string) error, delays []time.Duration) {
	t.Helper()
	oldRename := renameOnce
	oldDelays := renameRetryDelays
	renameOnce = rename
	if delays != nil {
		renameRetryDelays = delays
	}
	t.Cleanup(func() {
		renameOnce = oldRename
		renameRetryDelays = oldDelays
	})
}

func TestRenameRetryRetriesTransientError(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	dst := filepath.Join(dir, "dst")
	if err := os.WriteFile(src, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	calls := 0
	withRenameRetryTestHooks(t, func(s, d string) error {
		calls++
		if calls < 3 {
			return &os.LinkError{Op: "rename", Old: s, New: d, Err: windows.ERROR_SHARING_VIOLATION}
		}
		return os.Rename(s, d)
	}, []time.Duration{time.Millisecond, time.Millisecond})
	if err := RenameRetry(src, dst); err != nil {
		t.Fatalf("瞬态错误重试后应成功：%v", err)
	}
	if calls != 3 {
		t.Fatalf("应对瞬态错误重试至成功，实际调用 %d 次", calls)
	}
	if got, _ := os.ReadFile(dst); string(got) != "ok" {
		t.Fatalf("目标内容不对：%q", got)
	}
}

func TestRenameRetryDoesNotRetryDeterministicError(t *testing.T) {
	calls := 0
	withRenameRetryTestHooks(t, func(s, d string) error {
		calls++
		return &os.LinkError{Op: "rename", Old: s, New: d, Err: windows.ERROR_ALREADY_EXISTS}
	}, []time.Duration{time.Millisecond})
	err := RenameRetry("src", "dst")
	if err == nil {
		t.Fatal("确定性错误应原样返回")
	}
	if calls != 1 {
		t.Fatalf("确定性错误不应重试，实际调用 %d 次", calls)
	}
}

func TestRenameRetryIsBounded(t *testing.T) {
	calls := 0
	withRenameRetryTestHooks(t, func(s, d string) error {
		calls++
		return &os.LinkError{Op: "rename", Old: s, New: d, Err: windows.ERROR_ACCESS_DENIED}
	}, []time.Duration{time.Millisecond, time.Millisecond})
	err := RenameRetry("src", "dst")
	if err == nil {
		t.Fatal("持续失败应返回最后错误")
	}
	if calls != 3 {
		t.Fatalf("应在重试次数用尽后停止，实际调用 %d 次", calls)
	}
}

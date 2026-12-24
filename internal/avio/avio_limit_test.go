package avio

// 覆盖率补齐：输出上限截断、进程守卫、可执行文件发现回退、降权 nil 分支。

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestCappedBufferLimitAndCallback(t *testing.T) {
	fired := 0
	w := &cappedBuffer{limit: 3, onLimit: func() { fired++ }}
	if n, err := w.Write([]byte("abc")); n != 3 || err != nil {
		t.Fatalf("未超限写入应成功：n=%d err=%v", n, err)
	}
	if n, err := w.Write([]byte("de")); n != 0 || !errors.Is(err, errOutputLimit) {
		t.Fatalf("超限写入应返回 errOutputLimit：n=%d err=%v", n, err)
	}
	// 再写一次：仍超限，onLimit 只能触发一次。
	if _, err := w.Write([]byte("f")); !errors.Is(err, errOutputLimit) {
		t.Fatalf("持续超限仍应返回 errOutputLimit：%v", err)
	}
	if !w.exceeded || fired != 1 {
		t.Fatalf("exceeded=%v onLimit 触发次数=%d，期望 true/1", w.exceeded, fired)
	}
	// limit<=0 表示不限；onLimit 为空也不能 panic。
	unlimited := &cappedBuffer{limit: 0}
	if n, err := unlimited.Write([]byte("hello")); n != 5 || err != nil {
		t.Fatalf("无上限写入应成功：n=%d err=%v", n, err)
	}
	noHook := &cappedBuffer{limit: 1}
	if _, err := noHook.Write([]byte("ab")); !errors.Is(err, errOutputLimit) {
		t.Fatalf("未设置回调也应返回 errOutputLimit：%v", err)
	}
}

func TestRunGuardKillsProcessBeforeAndAfterStart(t *testing.T) {
	// 空守卫：无进程时 kill / setProcess(nil) 都不应 panic。
	var empty runGuard
	empty.kill()
	empty.setProcess(nil)

	t.Setenv("AVIO_WANT_HELPER", "1")
	t.Setenv("AVIO_HELPER", "sleep")

	// 先 kill 再绑定进程：setProcess 看到已杀标记后必须立刻 Kill 新进程。
	cmd := exec.Command(os.Args[0], helperArgs()...)
	if err := cmd.Start(); err != nil {
		t.Skipf("无法启动辅助子进程：%v", err)
	}
	var g runGuard
	g.kill()
	g.setProcess(cmd.Process)
	_ = cmd.Wait()

	// 先绑定进程再 kill：kill 必须真的杀到已绑定的进程。
	cmd2 := exec.Command(os.Args[0], helperArgs()...)
	if err := cmd2.Start(); err != nil {
		t.Skipf("无法启动辅助子进程：%v", err)
	}
	var g2 runGuard
	g2.setProcess(cmd2.Process)
	g2.kill()
	_ = cmd2.Wait()
}

func TestRunLimitRejectsOutputOverLimit(t *testing.T) {
	t.Setenv("AVIO_WANT_HELPER", "1")
	t.Setenv("AVIO_HELPER", "spam")
	out, err := RunLimit(os.Args[0], 30*time.Second, 1024, helperArgs()...)
	if err == nil || !errors.Is(err, errOutputLimit) {
		t.Fatalf("超过 stdout 上限应返回 errOutputLimit，实际 out=%d err=%v", len(out), err)
	}
	if out != nil {
		t.Fatalf("超限时不应返回不完整输出：%d 字节", len(out))
	}
}

func TestFindExecutableFallbackOrder(t *testing.T) {
	dir := t.TempDir()
	name := "avio-fake-tool"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	exe := filepath.Join(dir, name)
	if err := os.WriteFile(exe, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	const key = "MLD_AVIO_TEST_EXE"
	const missing = "musiclibdoc-definitely-missing-cmd"

	// 环境变量为空、PATH 查不到：遍历候选列表，命中可执行文件才采用。
	t.Setenv(key, "")
	got := findExecutable([]string{filepath.Join(dir, "missing"), exe}, missing, key)
	if runtime.GOOS == "windows" {
		// Windows 的 os.Stat 不给普通文件执行位，候选扫描不应把普通文件当可执行。
		if got != "" {
			t.Fatalf("Windows 上普通文件不应被当成可执行：%q", got)
		}
	} else if got != exe {
		t.Fatalf("候选列表里的可执行文件应被采用：got %q want %q", got, exe)
	}

	// 环境变量给绝对路径：Unix 上直接采用。
	t.Setenv(key, exe)
	if runtime.GOOS != "windows" {
		if got := findExecutable(nil, missing, key); got != exe {
			t.Fatalf("环境变量绝对路径应被采用：got %q", got)
		}
	}

	// 环境变量给 cwd 下不在 PATH 的相对文件名：LookPath 失败后按文件直接采用。
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv(key, name)
	got = findExecutable(nil, missing, key)
	if runtime.GOOS == "windows" {
		if got != "" {
			t.Fatalf("Windows 上普通文件不应被当成可执行：%q", got)
		}
	} else if got == "" {
		t.Fatal("cwd 下带执行位的文件应被 envExecutable 采用")
	}
}

func TestLowerChildPriorityHandlesNil(t *testing.T) {
	lowerChildPriority(nil)
}

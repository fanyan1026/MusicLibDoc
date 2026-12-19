package avio

// 这四个包装（Command / CommandContext / Run / Output / CombinedOutput）此前 0%：
// 它们决定 ffmpeg 超时会不会真的被杀、取消会不会被吞成「成功」。
// 用「把自己这个测试二进制当子进程」的标准做法测，不依赖本机有没有 ffmpeg，
// Windows 与 Linux 都能跑。

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// TestAvioHelperProcess 只作为子进程被调用：父测试通过 -test.run 精确命中它。
func TestAvioHelperProcess(t *testing.T) {
	if os.Getenv("AVIO_WANT_HELPER") != "1" {
		t.Skip("不是作为子进程调用")
	}
	switch os.Getenv("AVIO_HELPER") {
	case "print":
		fmt.Fprintln(os.Stdout, "hello-avio")
		os.Exit(0)
	case "fail":
		fmt.Fprintln(os.Stdout, "out-avio")
		fmt.Fprintln(os.Stderr, "boom-avio")
		os.Exit(3)
	case "sleep":
		// 故意睡得比超时阈值长很多：只有「Kill 真的生效」才会在阈值内返回。
		// 30s 是为了和「-race 全量并行时可能几秒才起来」的冷启动区分开。
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}
	os.Exit(0)
}

func helperArgs() []string {
	return []string{"-test.run=TestAvioHelperProcess", "--"}
}

func TestRunCollectsStdout(t *testing.T) {
	t.Setenv("AVIO_WANT_HELPER", "1")
	t.Setenv("AVIO_HELPER", "print")
	// 超时只用来兜住「子进程卡死」，不能拿来量冷启动：-race 全量并行时，race 版
	// 测试二进制在 Windows 上起一个子进程本身就要好几秒（实测 >5s 就会误判 timeout）。
	out, err := Run(os.Args[0], 30*time.Second, helperArgs()...)
	if err != nil {
		t.Fatalf("子进程应正常退出：%v", err)
	}
	if !strings.Contains(string(out), "hello-avio") {
		t.Fatalf("Run 应收集 stdout，实际 %q", out)
	}
}

func TestRunTimeoutKillsProcess(t *testing.T) {
	t.Setenv("AVIO_WANT_HELPER", "1")
	t.Setenv("AVIO_HELPER", "sleep")
	start := time.Now()
	_, err := Run(os.Args[0], 200*time.Millisecond, helperArgs()...)
	if err == nil || !strings.Contains(err.Error(), "timeout") {
		t.Fatalf("超时应返回 timeout 错误，实际 %v", err)
	}
	// 断言只看「有没有杀掉」：Run 内部是先 Start 再起超时计时器，进程启动耗时
	// （Windows 冷启动 + 杀毒扫描 + 并发抢 IO）不受 200ms 约束。子进程故意睡 30s，
	// 所以只要在 15s 内返回就说明 Kill 生效；阈值按 -race 全量并行的冷启动留量。
	if d := time.Since(start); d > 15*time.Second {
		t.Fatalf("超时后必须杀掉子进程，实际耗时 %v", d)
	}
}

func TestRunPropagatesStartFailure(t *testing.T) {
	_, err := Run("definitely-not-a-real-binary-mld", 2*time.Second, "--version")
	if err == nil {
		t.Fatal("不存在的可执行文件必须报错")
	}
}

func TestOutputAndCombinedOutput(t *testing.T) {
	t.Setenv("AVIO_WANT_HELPER", "1")
	t.Setenv("AVIO_HELPER", "print")
	out, err := Output(context.Background(), os.Args[0], helperArgs()...)
	if err != nil || !strings.Contains(string(out), "hello-avio") {
		t.Fatalf("Output 结果异常：%q err=%v", out, err)
	}

	// 失败时：Output 只给 stdout，CombinedOutput 还要带 stderr
	t.Setenv("AVIO_HELPER", "fail")
	out, err = Output(context.Background(), os.Args[0], helperArgs()...)
	if err == nil || strings.Contains(string(out), "boom-avio") {
		t.Fatalf("Output 不该收 stderr：%q err=%v", out, err)
	}
	both, err := CombinedOutput(context.Background(), os.Args[0], helperArgs()...)
	if err == nil {
		t.Fatal("退出码非 0 必须返回错误")
	}
	if !strings.Contains(string(both), "boom-avio") || !strings.Contains(string(both), "out-avio") {
		t.Fatalf("CombinedOutput 应同时带上 stdout 与 stderr：%q", both)
	}
}

func TestOutputRespectsCancelledContext(t *testing.T) {
	t.Setenv("AVIO_WANT_HELPER", "1")
	t.Setenv("AVIO_HELPER", "sleep")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// 关键：即使命令本身失败了，ctx 已取消时也必须返回 ctx.Err()，
	// 否则上层无法区分「用户取消」与「命令报错」。
	if _, err := Output(ctx, os.Args[0], helperArgs()...); err != context.Canceled {
		t.Fatalf("取消必须返回 context.Canceled，实际 %v", err)
	}
	if _, err := CombinedOutput(ctx, os.Args[0], helperArgs()...); err != context.Canceled {
		t.Fatalf("取消必须返回 context.Canceled，实际 %v", err)
	}
}

func TestCommandConstructors(t *testing.T) {
	t.Setenv("AVIO_WANT_HELPER", "1")
	t.Setenv("AVIO_HELPER", "print")

	cmd := Command(os.Args[0], helperArgs()...)
	if cmd == nil || cmd.Path == "" {
		t.Fatalf("Command 应构造出可执行命令：%+v", cmd)
	}
	out, err := cmd.Output()
	if err != nil || !strings.Contains(string(out), "hello-avio") {
		t.Fatalf("Command 输出异常：%q err=%v", out, err)
	}

	cmd = CommandContext(context.Background(), os.Args[0], helperArgs()...)
	out, err = cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "hello-avio") {
		t.Fatalf("CommandContext 输出异常：%q err=%v", out, err)
	}
}

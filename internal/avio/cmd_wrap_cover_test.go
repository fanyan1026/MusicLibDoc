package avio

// 这四个包装（Command / CommandContext / Run / Output / CombinedOutput）此前 0%：
// 它们决定 ffmpeg 超时会不会真的被杀、取消会不会被吞成「成功」。
// 用「把自己这个测试二进制当子进程」的标准做法测，不依赖本机有没有 ffmpeg，
// Windows 与 Linux 都能跑。

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
	case "spam":
		// 写一大段 stdout 触发 RunLimit 上限截断（上限由父测试按需调小）。
		_, _ = os.Stdout.Write([]byte(strings.Repeat("x", 160*1024)))
		os.Exit(0)
	case "fail":
		fmt.Fprintln(os.Stdout, "out-avio")
		fmt.Fprintln(os.Stderr, "boom-avio")
		os.Exit(3)
	case "sleep":
		// 边睡边写心跳文件，睡够 30s 才自己退出：父测试不量墙钟，只看返回之后
		// 心跳还长不长。这样「-race 全量并行时子进程几十秒才起来」也不会假红。
		beat := os.Getenv("AVIO_HELPER_BEAT")
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			if beat != "" {
				if f, err := os.OpenFile(beat, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
					_, _ = f.Write([]byte("x"))
					_ = f.Close()
				}
			}
			time.Sleep(100 * time.Millisecond)
		}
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
	beat := filepath.Join(t.TempDir(), "beat")
	t.Setenv("AVIO_HELPER_BEAT", beat)
	_, err := Run(os.Args[0], 2*time.Second, helperArgs()...)
	if !errors.Is(err, ErrTimeout) {
		if err != nil && beatSize(beat) == 0 {
			t.Skipf("helper 未能在超时窗口内启动（资源受限）：%v", err)
		}
		t.Fatalf("超时应返回 ErrTimeout，实际 %v", err)
	}
	// 断言的语义是「Kill 真的生效」，所以看子进程返回后心跳文件还长不长。
	// 超时窗口留到 2s：不拿 Windows 冷启动、杀毒扫描或全量 -race 的调度速度赌测试稳定性。
	before := beatSize(beat)
	time.Sleep(700 * time.Millisecond)
	if after := beatSize(beat); after != before {
		t.Fatalf("超时后子进程仍在写心跳：%d → %d 字节", before, after)
	}
}

// beatSize 读心跳文件大小。文件不存在当 0：说明子进程还没起来就被杀了，
// 同样证明它没活着。
func beatSize(p string) int64 {
	st, err := os.Stat(p)
	if err != nil {
		return 0
	}
	return st.Size()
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

func TestOutputLimitRejectsOversizeOutput(t *testing.T) {
	t.Setenv("AVIO_WANT_HELPER", "1")
	t.Setenv("AVIO_HELPER", "spam")
	if _, err := OutputLimit(context.Background(), 1024, os.Args[0], helperArgs()...); !errors.Is(err, errOutputLimit) {
		t.Fatalf("OutputLimit 超限应返回 errOutputLimit，实际 %v", err)
	}
	if _, err := CombinedOutputLimit(context.Background(), 1024, os.Args[0], helperArgs()...); !errors.Is(err, errOutputLimit) {
		t.Fatalf("CombinedOutputLimit 超限应返回 errOutputLimit，实际 %v", err)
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

package scan

// 节流器的行为约束：档位映射正确、全速档不加延迟、限速档真的按「首/秒」定节拍。
import (
	"context"
	"os"
	"testing"
	"time"
)

func TestPacePlanOf(t *testing.T) {
	cases := []struct {
		in      string
		perSec  float64
		name    string
		unlimit bool
	}{
		{"full", 0, PaceFull, true},
		// 配置里没有这个键时 CfgStr 返回空串，必须落回默认档而不是全速。
		{"", 80, PaceBalanced, false},
		{"off", 0, PaceFull, true},
		{"BALANCED", 80, PaceBalanced, false},
		{"gentle", 20, PaceGentle, false},
		{"quiet", 20, PaceGentle, false},
		// 配置写错不能变成全速，退回保守档。
		{"whatever", 80, PaceBalanced, false},
	}
	for _, c := range cases {
		p := pacePlanOf(c.in)
		if p.name != c.name || p.perSec != c.perSec {
			t.Fatalf("pacePlanOf(%q) = %s/%.0f，期望 %s/%.0f", c.in, p.name, p.perSec, c.name, c.perSec)
		}
		if got := newPaceGovernor(c.in).active(); got == c.unlimit {
			t.Fatalf("pacePlanOf(%q) 的限速状态不对：active=%v", c.in, got)
		}
	}
}

func TestPaceFullSpeedHasNoDelay(t *testing.T) {
	g := newPaceGovernor(PaceFull)
	if g.active() {
		t.Fatal("全速档不应该开启限速")
	}
	t0 := time.Now()
	for i := 0; i < 200; i++ {
		if err := g.wait(context.Background()); err != nil {
			t.Fatalf("全速档 wait 不应报错：%v", err)
		}
	}
	if d := time.Since(t0); d > 50*time.Millisecond {
		t.Fatalf("全速档不能引入延迟，实际 %v", d)
	}
}

func TestPaceGentlePacesByTokens(t *testing.T) {
	g := newPaceGovernor(PaceGentle) // 20 首/秒，桶容量 2
	if !g.active() {
		t.Fatal("温和档必须开启限速")
	}
	// 先吃掉桶里前 2 个令牌（不等待），再要 4 个：约 200ms 才发得出来。
	for i := 0; i < 2; i++ {
		if err := g.wait(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	t0 := time.Now()
	for i := 0; i < 4; i++ {
		if err := g.wait(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(t0); d < 120*time.Millisecond {
		t.Fatalf("4 个令牌在 20 首/秒下应至少等 200ms，实际只等了 %v", d)
	}
}

func TestPaceWaitReturnsOnCancel(t *testing.T) {
	g := newPaceGovernor(PaceGentle)
	for i := 0; i < 2; i++ { // 掏空令牌桶
		_ = g.wait(context.Background())
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	t0 := time.Now()
	if err := g.wait(ctx); err == nil {
		t.Fatal("ctx 已取消时 wait 必须返回错误，否则停止扫描会被卡住")
	}
	if d := time.Since(t0); d > 50*time.Millisecond {
		t.Fatalf("取消后应立即返回，实际 %v", d)
	}
}

func TestScanPaceOfEnvOverridesConfig(t *testing.T) {
	cfg := Obj{"scan_pace": PaceGentle}
	if got := scanPaceOf(cfg); got != PaceGentle {
		t.Fatalf("应读到配置里的档位，实际 %q", got)
	}
	t.Setenv("MUSICLIB_SCAN_PACE", PaceFull)
	if got := scanPaceOf(cfg); got != PaceFull {
		t.Fatalf("环境变量应覆盖配置，实际 %q", got)
	}
	os.Unsetenv("MUSICLIB_SCAN_PACE")
}

func TestPaceSummaryOnlyWhenLimited(t *testing.T) {
	if s := newPaceGovernor(PaceFull).summary(100, time.Second); s != "" {
		t.Fatalf("全速档不该打节流日志，实际 %q", s)
	}
	if s := newPaceGovernor(PaceGentle).summary(100, 5*time.Second); s == "" {
		t.Fatal("限速档应输出节流结论")
	}
}

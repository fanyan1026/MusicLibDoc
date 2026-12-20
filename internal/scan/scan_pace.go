package scan

// 扫描节流：令牌桶按「首/秒」定节拍，外加拿进程 nice 让路。
//
// 为什么不用「读 CPU 秒再 sleep 追平」：那个做法只把墙钟拉长，同时在跑的
// worker 数量没变，CPU 峰值（并发数 × 单首算力）几乎不动 —— 实测 24s→27s，
// 峰值只从 58.8% 挪到 55.7%，等于白牺牲速度。
//
// 现在换成 Go 的常规限速件 golang.org/x/time/rate：worker 取到令牌才处理
// 下一首，每秒放行的曲目数就是节拍，同时在跑的数量自然被压住；再叠加 nice，
// 空闲时内核照样给满核，别的服务一忙就先给我们让路。

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"golang.org/x/time/rate"
)

// 节流档位。full 是旧行为（全速），balanced 是默认值，gentle 给同时在跑
// 下载、转码、相册缩略图的机器用。
const (
	PaceFull     = "full"
	PaceBalanced = "balanced"
	PaceGentle   = "gentle"
)

// pacePlan 是一个档位的完整参数。
type pacePlan struct {
	name   string
	perSec float64 // 每秒放行曲目数；0 表示不限速
	burst  int     // 令牌桶容量：太小节拍会抖，太大会一阵一阵地冲
	nice   int     // 扫描期间把进程调到这个 nice；0 表示不动
}

// pacePlanOf 把档位名翻成参数。只认界面上的三档和两个顺手写法（off/quiet），
// 其余一律按 balanced 处理：宁可慢一点，也不要因为配置写错就全速跑。
func pacePlanOf(name string) pacePlan {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case PaceFull, "off":
		return pacePlan{name: PaceFull, nice: 10}
	case PaceGentle, "quiet":
		return pacePlan{name: PaceGentle, perSec: 20, burst: 2, nice: 15}
	default:
		return pacePlan{name: PaceBalanced, perSec: 80, burst: 8, nice: 10}
	}
}

// scanPaceOf 取本次扫描的节流档位：环境变量优先，其次配置文件。
// 这样临时试验不用改配置，容器里也能用 -e 直接压住。
func scanPaceOf(cfg Obj) string {
	if v := strings.TrimSpace(os.Getenv(envkeys.MusicLibScanPace)); v != "" {
		return v
	}
	return strings.TrimSpace(core.CfgStr(cfg, "scan_pace"))
}

// paceGovernor 是整次扫描共享的节流器：所有 worker 抢同一个令牌桶，
// 合计每秒放行量才是配置里那个数。
type paceGovernor struct {
	plan pacePlan
	lim  *rate.Limiter // nil 表示不限速（全速档）
}

func newPaceGovernor(name string) *paceGovernor {
	p := pacePlanOf(name)
	g := &paceGovernor{plan: p}
	if p.perSec > 0 {
		g.lim = rate.NewLimiter(rate.Limit(p.perSec), p.burst)
	}
	return g
}

// active 报告本档位是否真的限速，全速档返回 false，worker 里不产生开销。
func (g *paceGovernor) active() bool {
	return g != nil && g.lim != nil
}

// wait 取一个令牌，按档位定节拍。ctx 取消（用户点停止）时立即返回错误，
// worker 据此退出，不必等满一个节拍。
func (g *paceGovernor) wait(ctx context.Context) error {
	if !g.active() {
		return nil
	}
	return g.lim.Wait(ctx)
}

func (g *paceGovernor) summary(tracks int, wall time.Duration) string {
	if g == nil || g.plan.perSec <= 0 {
		return ""
	}
	secs := wall.Seconds()
	got := 0.0
	if secs > 0 {
		got = float64(tracks) / secs
	}
	return fmt.Sprintf("扫描节流 %s：目标 %.0f 首/秒 / 实际 %.1f 首/秒，%d 首耗时 %.1fs",
		g.plan.name, g.plan.perSec, got, tracks, secs)
}

// watchScanStop 把「用户点了停止」转成 ctx 取消，让还在等令牌的 worker 立刻
// 退出。100ms 轮询：比每首查一次便宜，停止响应也在可感知范围内。
func watchScanStop(ctx context.Context, cancel context.CancelFunc, shouldStop func() bool) {
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			// shouldStop 回调会读写扫描状态；单拍 panic 只该丢这一拍，
			// 不能让常驻 goroutine 消失、更不能终止进程。
			if func() (stop bool) {
				defer store.RecoverLog("扫描停止监视", nil)
				return shouldStop()
			}() {
				cancel()
				return
			}
		}
	}
}

// StartScanPriority 在整次扫描任务期间把进程优先级调低，返回恢复函数。
// 范围要盖住扫描之后的收尾判重与整库写库：那几段都是一次性的重活，跑在
// 正常 nice 上照样会和 NAS 上的下载、转码抢 CPU。降多少由档位决定，全速档不动。
func StartScanPriority(cfg Obj) func() {
	return lowerScanPriority(pacePlanOf(scanPaceOf(cfg)).nice)
}

// startScanPool 建节流器和能被打断的 ctx。返回的清理函数只取消 ctx，
// 进程优先级的恢复由 StartScanPriority 那一层负责。
func startScanPool(cfg Obj, shouldStop func() bool) (*paceGovernor, context.Context, func()) {
	pace := newPaceGovernor(scanPaceOf(cfg))
	ctx, cancel := context.WithCancel(context.Background())
	if shouldStop != nil {
		go watchScanStop(ctx, cancel, shouldStop)
	}
	return pace, ctx, cancel
}

package scan

// 扫描并发池：worker、喂料、结果关流和 panic 记账。
//
// Pool 不碰曲库、不读标签，只通过 scanAnalyzer 处理单首文件。这样并发、
// 取消和残缺判定可以单独测试；scanCtx.runPool 只负责断点恢复和结果记账。

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// scanAnalyzer 是池对单曲分析的最小接口。trackAnalyzer 在生产侧实现；
// 测试可以注入一个只记录路径的假实现，验证每首恰好处理一次。
type scanAnalyzer interface {
	fastReuse(scanJob) (rec model.Track, aliasFrom string, ok bool)
	process(scanJob) (rec model.Track, aliasFrom string)
}

type scanPool struct {
	analyzer   scanAnalyzer
	budget     *memBudget
	shouldStop func() bool
	workers    int
	pace       *paceGovernor
	paceCtx    context.Context
	// logf 是本次扫描注入的日志钩子；为 nil 时回退包级 Logf。
	logf func(level, msg string)
	// panics 统计 worker / 喂料 goroutine 的 panic 次数。大于 0 表示本次
	// 结果缺曲目，调用方必须按「未完成」返回，不能覆盖整库。
	panics int32
}

func newScanPool(analyzer scanAnalyzer, budget *memBudget, shouldStop func() bool, workers int, pace *paceGovernor, paceCtx context.Context) *scanPool {
	if workers <= 0 {
		workers = 1
	}
	if paceCtx == nil {
		paceCtx = context.Background()
	}
	return &scanPool{
		analyzer: analyzer, budget: budget, shouldStop: shouldStop,
		workers: workers, pace: pace, paceCtx: paceCtx,
	}
}

// Run 处理 pending 中的所有文件，每产出一条结果调用一次 onResult。
// 返回时所有 worker、喂料和关流 goroutine 都已退出。
func (p *scanPool) Run(pending []string, onResult func(scanJob)) {
	// 缓冲只为吸收 worker 抖动，不按曲目总数预分配：几千首的库直接开
	// total+1 的缓冲会白占一段常驻内存。
	jobsCh := make(chan scanJob, 4)
	results := make(chan scanJob, p.workers*2)
	p.startGoroutines(jobsCh, results, pending)
	for j := range results {
		if onResult != nil {
			// 单条结果回调异常不能把扫描池/任务线程带崩，并要标记本次扫描
			// 残缺，防止半份结果被当成完整扫描覆盖整库。
			func() {
				defer func() {
					if r := recover(); r != nil {
						atomic.AddInt32(&p.panics, 1)
						scanLogf(p.logf, "ERROR", "扫描结果回调异常："+fmt.Sprint(r))
					}
				}()
				onResult(j)
			}()
		}
	}
}

// worker 从 jobsCh 取曲目、按令牌桶定节拍、解析、投回结果。
// 节拍由整次扫描共享的 paceGovernor 控制：拿到令牌才处理下一首，同时在跑的
// 曲目数自然被压住，CPU 峰值跟着下来。用户点停止时 ctx 立刻取消，这里直接
// 退出，不用等满一个节拍。
func (p *scanPool) worker(jobsCh <-chan scanJob, results chan<- scanJob) {
	for j := range jobsCh {
		// 已取消时不能直接 return：喂任务那边是阻塞式发送，worker 全退了
		// 它就会永久堵在 jobsCh 上，连带 audio 切片一起泄漏。继续把队列吃空
		// 但不再处理，喂任务看到 shouldStop 会自己 break 并关队列。
		if p.paceCtx.Err() != nil {
			continue
		}
		// 复用快路径（签名未变，只克隆旧记录）不吃令牌：节流要压的是读标签、
		// 封面这类真解析开销，不是几乎零成本的沿用判定；否则增量扫描会被
		// 令牌桶按曲目总数卡成和强制全量同一节拍。
		if rec, aliasFrom, ok := p.analyzer.fastReuse(j); ok {
			j.rec, j.aliasFrom = rec, aliasFrom
			results <- j
			continue
		}
		if err := p.pace.wait(p.paceCtx); err != nil {
			continue
		}
		j.rec, j.aliasFrom = p.analyzer.process(j)
		results <- j
	}
}

// startGoroutines 起 workers 个解析 worker、一个汇总关流的 goroutine 和一个
// 喂料 goroutine。三处都带 panic 兜底：单首曲目解析出异常只该废掉那一首，
// 不能让整个进程退出；喂料崩了也必须关掉 jobsCh，否则 worker 会一直等下一个任务。
func (p *scanPool) startGoroutines(jobsCh chan scanJob, results chan scanJob, pending []string) {
	var wg sync.WaitGroup
	wg.Add(p.workers)
	// workersGone 在所有 worker 都退出后关闭。喂料是阻塞式发送，worker 全崩之后
	// 它会永久堵在 jobsCh 上、连着整个 audio 切片泄漏，必须有个信号能打断它。
	// 「全都退出」= wg.Wait() 返回，不需要自己数人头（也就不必把 workers 转 int32）。
	workersGone := make(chan struct{})
	for w := 0; w < p.workers; w++ {
		go p.guardWorker("扫描工作线程", &wg, func() {
			p.worker(jobsCh, results)
		})
	}
	go func() {
		defer store.RecoverLog("扫描收尾", nil)
		wg.Wait()
		// 先放喂料，再关结果：worker 全没时喂料正卡在发送上。
		close(workersGone)
		close(results)
	}()
	go func() {
		// feed 正常退出时会自己关 jobsCh；只有它 panic 提前收场时才需要这里补关，
		// 否则 worker 会一直等下一个任务。不能无条件 defer close（那就是关两次）。
		// 同时记一次残缺：喂料崩掉意味着有文件根本没被扫描。
		defer store.RecoverLog("扫描喂料", func() {
			atomic.AddInt32(&p.panics, 1)
			close(jobsCh)
		})
		p.feed(jobsCh, pending, workersGone)
	}()
}

// feed 按顺序投喂音频路径；取消时先关预算再关队列。
// workersGone 在 worker 全部退出后关闭：发送是阻塞的，worker 崩光之后必须能被
// 它打断，否则喂料 goroutine 会永久堵在 jobsCh 上、连带整个 audio 切片泄漏。
func (p *scanPool) feed(jobsCh chan<- scanJob, pending []string, workersGone <-chan struct{}) {
	stopped := false
	for i, a := range pending {
		if p.shouldStop != nil && p.shouldStop() {
			stopped = true
			break
		}
		select {
		case jobsCh <- scanJob{idx: i, path: a}:
		case <-workersGone:
			// 已经没有 worker 会取任务了：guardWorker 已记过 panics，
			// 调用方会把本次扫描判成残缺、任务层放弃提交。
			scanLogf(p.logf, "ERROR", "扫描 worker 全部退出，停止喂料")
			p.closeBudget()
			close(jobsCh)
			return
		}
	}
	if stopped {
		// 取消后先关预算再关队列：正在等内存的 worker 会立刻返回 0 退出，
		// 否则它们要等手上那个几百 MB 的文件读完才能让出（进程看起来像没停）。
		p.closeBudget()
	}
	close(jobsCh)
}

func (p *scanPool) closeBudget() {
	if p.budget != nil {
		p.budget.Close()
	}
}

// guardWorker 跑一个 worker 并兜住 panic，同时记一笔「本次结果残缺」。
//
// 只记日志不够：worker 在 process 里崩掉后那首曲目不会投结果，合并时会被
// 当成「扫描时已经不存在」而从曲库删掉。Incomplete() 为真时调用方把本次
// 扫描标成 Stopped，任务层随即放弃提交，半份结果不会覆盖整库。
func (p *scanPool) guardWorker(what string, wg *sync.WaitGroup, fn func()) {
	defer wg.Done()
	defer func() {
		if r := recover(); r != nil {
			atomic.AddInt32(&p.panics, 1)
			scanLogf(p.logf, "ERROR", what+"异常退出："+fmt.Sprint(r))
		}
	}()
	fn()
}

// Incomplete 报告本次扫描有没有 worker/喂料崩过。
func (p *scanPool) Incomplete() bool {
	return atomic.LoadInt32(&p.panics) > 0
}

// scanWorkerCount 决定并发数。复用本次扫描已经读进来的 cfg，别为拿 worker
// 数再整份读一次配置。
func scanWorkerCount(cfg Obj) int {
	workers := core.CfgInt(cfg, "scan_workers")
	if workers <= 0 {
		workers = 4
	}
	if workers > 8 {
		// 上限 8：机械盘阵列上再多只会增加随机寻道，不会更快。
		workers = 8
	}
	return workers
}

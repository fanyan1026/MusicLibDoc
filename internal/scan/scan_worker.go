package scan

// 扫描并发池里的 worker 与它的启动逻辑。单独成文件，让 runPool 只留调度与收结果。

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// scanWorker 是一个解析 worker：从 jobsCh 取曲目、按令牌桶定节拍、解析、投回结果。
// 节拍由整次扫描共享的 paceGovernor 控制：拿到令牌才处理下一首，同时在跑的
// 曲目数自然被压住，CPU 峰值跟着下来。用户点停止时 ctx 立刻取消，这里直接
// 退出，不用等满一个节拍。
func (c *scanCtx) scanWorker(jobsCh <-chan scanJob, results chan<- scanJob, pace *paceGovernor, ctx context.Context) {
	for j := range jobsCh {
		// 已取消时不能直接 return：喂任务那边是阻塞式发送，worker 全退了
		// 它就会永久堵在 jobsCh 上，连带 audio 切片一起泄漏。继续把队列吃空
		// 但不再处理，喂任务看到 shouldStop 会自己 break 并关队列。
		if ctx.Err() != nil {
			continue
		}
		// 复用快路径（签名未变，只克隆旧记录）不吃令牌：节流要压的是读标签、
		// 封面这类真解析开销，不是几乎零成本的沿用判定；否则增量扫描会被
		// 令牌桶按曲目总数卡成和强制全量同一节拍。
		if rec, aliasFrom, ok := c.fastReuse(j); ok {
			j.rec, j.aliasFrom = rec, aliasFrom
			results <- j
			continue
		}
		if err := pace.wait(ctx); err != nil {
			continue
		}
		j.rec, j.aliasFrom = c.process(j)
		results <- j
	}
}

// startPoolGoroutines 起 workers 个解析 worker、一个汇总关流的 goroutine 和一个
// 喂料 goroutine。三处都带 panic 兜底：单首曲目解析出异常只该废掉那一首，
// 不能让整个进程退出；喂料崩了也必须关掉 jobsCh，否则 worker 会一直等下一个任务。
func (c *scanCtx) startPoolGoroutines(jobsCh chan scanJob, results chan scanJob, pending []string, shouldStop func() bool, workers int, pace *paceGovernor, paceCtx context.Context) {
	var wg sync.WaitGroup
	wg.Add(workers)
	// workersGone 在所有 worker 都退出后关闭。喂料是阻塞式发送，worker 全崩之后
	// 它会永久堵在 jobsCh 上、连着整个 audio 切片泄漏，必须有个信号能打断它。
	// 「全都退出」= wg.Wait() 返回，不需要自己数人头（也就不必把 workers 转 int32）。
	workersGone := make(chan struct{})
	for w := 0; w < workers; w++ {
		go c.guardWorker("扫描工作线程", &wg, func() {
			c.scanWorker(jobsCh, results, pace, paceCtx)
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
		// feedScanJobs 正常退出时会自己关 jobsCh；只有它 panic 提前收场时才需要这里补关，
		// 否则 worker 会一直等下一个任务。不能无条件 defer close（那就是关两次）。
		// 同时记一次残缺：喂料崩掉意味着有文件根本没被扫描。
		defer store.RecoverLog("扫描喂料", func() {
			atomic.AddInt32(&c.poolPanics, 1)
			close(jobsCh)
		})
		feedScanJobs(jobsCh, pending, workersGone, shouldStop, c.budget)
	}()
}

// guardWorker 跑一个 worker 并兜住 panic，同时记一笔「本次结果残缺」。
//
// 只记日志不够：worker 在 process 里崩掉后那首曲目不会投结果，合并时会被
// 当成「扫描时已经不存在」而从曲库删掉。poolPanics > 0 时 runPool 把本次
// 扫描标成 Stopped，任务层随即放弃提交，半份结果不会覆盖整库。
func (c *scanCtx) guardWorker(what string, wg *sync.WaitGroup, fn func()) {
	defer wg.Done()
	defer func() {
		if r := recover(); r != nil {
			atomic.AddInt32(&c.poolPanics, 1)
			store.Logf("ERROR", what+"异常退出："+fmt.Sprint(r))
		}
	}()
	fn()
}

// poolIncomplete 报告本次扫描有没有 worker/喂料崩过。
func (c *scanCtx) poolIncomplete() bool {
	return atomic.LoadInt32(&c.poolPanics) > 0
}

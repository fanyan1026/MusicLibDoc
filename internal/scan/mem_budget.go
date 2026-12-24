package scan

import (
	"sync"
)

// scanMemoryBudgetBytes 是单次扫描所有 worker 在音频读取上允许占用的
// 估算内存总和。M4A 的 ReadM4A、WAV/APE 依赖的库仍可能整文件读入，
// 只限制 worker 数量无法防住“4 × 500MB”的峰值；按文件大小加权申请，
// 大文件会自然串行，小文件仍能并行。
const scanMemoryBudgetBytes int64 = 256 << 20

// 单首低于该值时按该值计，避免大量小文件把并发抬得过高；高于预算的文件
// 按预算上限计，等价于独占执行。
const minScanJobBytes int64 = 8 << 20

type memBudget struct {
	mu     sync.Mutex
	cond   *sync.Cond
	limit  int64
	used   int64
	closed bool
}

func newMemBudget(limit int64) *memBudget {
	if limit <= 0 {
		limit = scanMemoryBudgetBytes
	}
	b := &memBudget{limit: limit}
	b.cond = sync.NewCond(&b.mu)
	return b
}

// acquire 申请 n 字节预算。n 会被夹在 [minScanJobBytes, limit] 之间：
// 单个超大文件降级为独占，不会因为永远凑不够预算而卡死。
// 返回 0 表示预算已关闭（扫描被取消），调用方应直接放弃这个任务；
// 因为 n 至少是 minScanJobBytes，0 不会与正常申请混淆。
func (b *memBudget) acquire(n int64) int64 {
	if n < minScanJobBytes {
		n = minScanJobBytes
	}
	if n > b.limit {
		n = b.limit
	}
	b.mu.Lock()
	// 已关闭（扫描被取消）时无条件返回 0：哪怕预算还够，也不该再开始
	// 一次整文件读取，取消要立刻生效。
	if b.closed {
		b.mu.Unlock()
		return 0
	}
	for b.used+n > b.limit {
		if b.closed {
			b.mu.Unlock()
			return 0
		}
		b.cond.Wait()
	}
	if b.closed {
		b.mu.Unlock()
		return 0
	}
	b.used += n
	b.mu.Unlock()
	return n
}

func (b *memBudget) release(n int64) {
	b.mu.Lock()
	b.used -= n
	if b.used < 0 {
		b.used = 0
	}
	b.mu.Unlock()
	b.cond.Broadcast()
}

// Close 关闭预算：所有正在条件变量上等待的 worker 立刻拿到 0 返回，
// 不必等当前那个大文件读完才退出。关闭后可重复调用。
func (b *memBudget) Close() {
	b.mu.Lock()
	b.closed = true
	b.cond.Broadcast()
	b.mu.Unlock()
}

// estimatedReadBytes 估算一次 InspectTrack 的读取峰值。整文件读取的格式按
// 2 倍计（输入字节 + 解析/副本），流式读取的格式也按同一口径保守估计。
func estimatedReadBytes(path string, memo *statMemo) int64 {
	st, err := statWithMemo(path, memo)
	if err != nil || st == nil || st.Size() <= 0 {
		return minScanJobBytes
	}
	size := st.Size()
	if size > (1<<62)/2 {
		return 1 << 62
	}
	return size * 2
}

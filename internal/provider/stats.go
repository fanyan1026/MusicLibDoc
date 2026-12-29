package provider

// 一次任务里各平台的「请求成绩单」。
//
// 为什么挂在 ctx 上：平台请求从 provider 运行时派生上下文（Runtime.Context()），任务一取消整批请求就退出。
// 统计跟着同一条 ctx 走，就能覆盖这次任务里所有子流程（检索、取正文、专辑、封面），
// 又不用往曲库或包级变量里塞全局状态——两个任务并行时各算各的。
//
// 这里只存数字，不存文案：中文在 jobs 汇总时拼，避免 provider 层出现面向用户的句子。

import (
	"context"
	"sync"
)

// SourceStat 是单个平台在一次任务里的计数。
type SourceStat struct {
	Search      int // 检索请求次数（按检索变体算，一个变体发一次请求就记一次）
	SearchEmpty int // 检索成功但该变体一条候选都没有（多为版权/曲库没有）
	LyricFail   int // 取正文报错（网络、风控、解析）
	LyricEmpty  int // 取正文成功但正文为空（多为版权限制，账号状态看不出来）
}

// RunStats 是一次任务的汇总。写入只发生在包内，外部读 Snapshot。
type RunStats struct {
	mu           sync.Mutex
	sources      map[string]*SourceStat
	redirect     int // 3xx（跳登录页/风控页）
	rateLimit    int // 429
	noCookieUsed int // 带 Cookie 失败后改用空 Cookie 并成功的次数
}

type runStatsKey struct{}

// NewRunStats 造一份空统计，交给 WithRunStats 挂到任务 ctx 上。
func NewRunStats() *RunStats {
	return &RunStats{sources: map[string]*SourceStat{}}
}

// WithRunStats 在任务 ctx 上挂一份统计；返回的 ctx 供 cfg 使用。
func WithRunStats(ctx context.Context) context.Context {
	if statsOf(ctx) != nil {
		return ctx
	}
	return context.WithValue(ctx, runStatsKey{}, NewRunStats())
}

func statsOf(ctx context.Context) *RunStats {
	if ctx == nil {
		return nil
	}
	if v, ok := ctx.Value(runStatsKey{}).(*RunStats); ok {
		return v
	}
	return nil
}

// RunStatsFrom 是给 jobs 收尾用的读入口：取挂在任务 ctx 上的统计，没有则 nil。
func RunStatsFrom(ctx context.Context) *RunStats { return statsOf(ctx) }

// touch 在锁内取出/创建该平台的计数槽，回调里改字段。
// 对 nil 安全：没挂统计的调用路径（测试、一次性探测）什么都不记。
func (r *RunStats) touch(name string, f func(*SourceStat)) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.sources[name]
	if s == nil {
		s = &SourceStat{}
		r.sources[name] = s
	}
	if f != nil {
		f(s)
	}
}

// count 累加全局计数（3xx / 429 / 空 Cookie 重试成功）。
func (r *RunStats) count(kind string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	switch kind {
	case "redirect":
		r.redirect++
	case "rate":
		r.rateLimit++
	case "nocookie":
		r.noCookieUsed++
	}
}

// countSearch 记一次检索请求。调用点要对「每个检索变体」各调一次，
// 而不是按源调一次：一个源常按「短名 + 文件名完整名」发两次请求，
// 只记一次会让成绩单里的检索次数偏小。
func countSearch(ctx context.Context, name string) {
	statsOf(ctx).touch(name, func(s *SourceStat) {
		s.Search++
	})
}

// countSearchEmpty 记这次检索一条候选都没有（该变体为空）。
func countSearchEmpty(ctx context.Context, name string) {
	statsOf(ctx).touch(name, func(s *SourceStat) {
		s.SearchEmpty++
	})
}

// 取正文有三种结局，只有两种要计数：
//   - 报错 → countLyricFail
//   - 成功但正文为空 → countLyricEmpty
//   - 成功且拿到正文 → 不计数（正常取到不该出现在「失败」里）
//
// 拆成两个函数而不是一个 (empty bool) 参数，就是为了让调用点必须显式表态，
// 不能出现「非空也算失败」这种把成功记进失败的口子。
func countLyricFail(ctx context.Context, name string) {
	statsOf(ctx).touch(name, func(s *SourceStat) {
		s.LyricFail++
	})
}

func countLyricEmpty(ctx context.Context, name string) {
	statsOf(ctx).touch(name, func(s *SourceStat) {
		s.LyricEmpty++
	})
}

func countHTTP(ctx context.Context, kind string) {
	statsOf(ctx).count(kind)
}

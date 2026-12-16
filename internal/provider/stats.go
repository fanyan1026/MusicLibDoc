package provider

// 一次任务里各平台的「请求成绩单」。
//
// 为什么挂在 ctx 上：平台请求都是从 cfg 里取 ctx（ctxOf(cfg)），任务一取消整批请求就退出。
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
	Search      int // 检索请求次数（有候选返回也算一次）
	SearchEmpty int // 检索成功但一条候选都没有（多为版权/曲库没有）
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

func countSearch(ctx context.Context, name string, got int) {
	statsOf(ctx).touch(name, func(s *SourceStat) {
		s.Search++
		if got == 0 {
			s.SearchEmpty++
		}
	})
}

// countLyric 记一次取正文的结果：ok=false 表示请求失败，ok=true 且正文为空表示平台给了空正文。
func countLyric(ctx context.Context, name string, empty bool) {
	statsOf(ctx).touch(name, func(s *SourceStat) {
		if empty {
			s.LyricEmpty++
		} else {
			s.LyricFail++
		}
	})
}

func countHTTP(ctx context.Context, kind string) {
	statsOf(ctx).count(kind)
}

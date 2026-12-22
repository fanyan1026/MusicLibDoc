package provider

// Snapshot 与 Total 是给任务收尾用的只读出口：
// jobs 在任务结束时取一次快照写进 Summary，不再需要碰 RunStats 内部状态。

// RunStatsSourceSnapshot 是单个平台在一次任务里的请求计数，JSON 字段保持旧协议。
type RunStatsSourceSnapshot struct {
	Search      int `json:"search"`
	SearchEmpty int `json:"search_empty"`
	LyricFail   int `json:"lyric_fail"`
	LyricEmpty  int `json:"lyric_empty"`
}

// RunStatsSnapshot 是一次任务里平台请求统计的只读快照。
type RunStatsSnapshot struct {
	Sources      map[string]RunStatsSourceSnapshot `json:"sources"`
	Redirect     int                               `json:"redirect"`
	RateLimit    int                               `json:"rate_limit"`
	NoCookieUsed int                               `json:"no_cookie_used"`
}

// Total 返回这份统计里的总事件数；0 表示这一趟根本没发过平台请求。
func (r *RunStats) Total() int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	n := r.redirect + r.rateLimit + r.noCookieUsed
	for _, s := range r.sources {
		n += s.Search + s.SearchEmpty + s.LyricFail + s.LyricEmpty
	}
	return n
}

// Snapshot 把统计拍成可直接塞进 JSON 的结构；空统计返回 nil。
func (r *RunStats) Snapshot() *RunStatsSnapshot {
	if r.Total() == 0 {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	src := make(map[string]RunStatsSourceSnapshot, len(r.sources))
	for name, s := range r.sources {
		if s.Search == 0 && s.SearchEmpty == 0 && s.LyricFail == 0 && s.LyricEmpty == 0 {
			continue
		}
		src[name] = RunStatsSourceSnapshot{
			Search:      s.Search,
			SearchEmpty: s.SearchEmpty,
			LyricFail:   s.LyricFail,
			LyricEmpty:  s.LyricEmpty,
		}
	}
	return &RunStatsSnapshot{
		Sources:      src,
		Redirect:     r.redirect,
		RateLimit:    r.rateLimit,
		NoCookieUsed: r.noCookieUsed,
	}
}

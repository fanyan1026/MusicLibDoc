package provider

// Snapshot 与 Total 是给任务收尾用的只读出口：
// jobs 在任务结束时取一次快照写进 Summary，不再需要碰 RunStats 内部状态。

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

// Snapshot 把统计拍成可直接塞进 JSON 的 map；空统计返回 nil。
func (r *RunStats) Snapshot() Obj {
	if r.Total() == 0 {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	src := Obj{}
	for name, s := range r.sources {
		if s.Search == 0 && s.SearchEmpty == 0 && s.LyricFail == 0 && s.LyricEmpty == 0 {
			continue
		}
		src[name] = Obj{
			"search":       s.Search,
			"search_empty": s.SearchEmpty,
			"lyric_fail":   s.LyricFail,
			"lyric_empty":  s.LyricEmpty,
		}
	}
	out := Obj{
		"sources":        src,
		"redirect":       r.redirect,
		"rate_limit":     r.rateLimit,
		"no_cookie_used": r.noCookieUsed,
	}
	return out
}

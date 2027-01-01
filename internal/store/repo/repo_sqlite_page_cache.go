package repo

import (
	"strconv"
	"strings"
	"sync"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

const pageCacheMax = 16

// pageResultCache 缓存分页 total 与无损结论分布。两者都只取决于曲库版本 +
// 目录/关键词/筛选条件，翻页或切换无损筛选时不必每页重新扫一遍全库。
type pageResultCache struct {
	mu       sync.Mutex
	version  string
	totals   map[string]int
	lossless map[string]LosslessCounts
}

func (c *pageResultCache) reset() {
	c.mu.Lock()
	c.version = ""
	c.totals = nil
	c.lossless = nil
	c.mu.Unlock()
}

func (c *pageResultCache) ensure(version string) {
	if c.version == version {
		return
	}
	c.version = version
	c.totals = map[string]int{}
	c.lossless = map[string]LosslessCounts{}
}

func (c *pageResultCache) getTotal(version, key string) (int, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensure(version)
	n, ok := c.totals[key]
	return n, ok
}

func (c *pageResultCache) putTotal(version, key string, n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensure(version)
	if len(c.totals) >= pageCacheMax {
		c.totals = map[string]int{}
	}
	c.totals[key] = n
}

func (c *pageResultCache) getLossless(version, key string) (LosslessCounts, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensure(version)
	v, ok := c.lossless[key]
	return v, ok
}

func (c *pageResultCache) putLossless(version, key string, v LosslessCounts) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensure(version)
	if len(c.lossless) >= pageCacheMax {
		c.lossless = map[string]LosslessCounts{}
	}
	c.lossless[key] = v
}

func (r *sqliteRepo) pageCacheVersion() string {
	return strconv.FormatUint(DataVersion(), 10) + "." + strconv.FormatUint(r.writeRev.Load(), 10)
}

func pageCacheKey(q TrackPageQuery) string {
	needle := strings.ToLower(core.FoldWidth(strings.TrimSpace(q.Q)))
	scope := "admin"
	if q.PublicSearch {
		// 访客与管理员共用同一关键词/目录时过滤口径不同，缓存键必须隔开。
		scope = "public"
	}
	return scope + "\x00" + queryDir(q) + "\x00" + needle
}

// fillPageTotals 填充无损分布与 total：无损分布命中缓存时直接推导筛选后的
// total，不再每页重复 COUNT；非无损页也只按「版本 + 条件」查一次计数。
func (r *sqliteRepo) fillPageTotals(q TrackPageQuery, base, flt pageFilter, res *TrackPageResult) error {
	cacheVer := r.pageCacheVersion()
	cacheKey := pageCacheKey(q)
	if q.WithLossless {
		counts, ok := r.pageCache.getLossless(cacheVer, cacheKey)
		if !ok {
			got, err := r.queryLosslessCounts(base)
			if err != nil {
				return err
			}
			counts = *got
			r.pageCache.putLossless(cacheVer, cacheKey, counts)
		}
		res.LosslessCounts = &counts
		if total, ok := losslessFilterTotal(counts, q.Lossless); ok {
			res.Total = total
			return nil
		}
	}
	totalKey := cacheKey + "\x00" + strings.ToLower(strings.TrimSpace(q.Lossless))
	if total, ok := r.pageCache.getTotal(cacheVer, totalKey); ok {
		res.Total = total
		return nil
	}
	if err := r.db.QueryRow(`SELECT COUNT(*) FROM tracks`+flt.where, flt.args...).Scan(&res.Total); err != nil {
		return err
	}
	r.pageCache.putTotal(cacheVer, totalKey, res.Total)
	return nil
}

func losslessFilterTotal(c LosslessCounts, filter string) (int, bool) {
	switch strings.ToLower(strings.TrimSpace(filter)) {
	case "", "all":
		return c.Total, true
	case "real", "ok":
		return c.Real, true
	case "suspect":
		return c.Suspect, true
	case "fake":
		return c.Fake, true
	case "unchecked", "unknown":
		return c.Unchecked, true
	default:
		return 0, false
	}
}

package httpapi

// 曲库统计：随曲库版本号缓存，只有数据真的变了才重算。
// /api/status 高频轮询，统计结果放在这里而不是每次进 handler 算。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"sync"
	"time"
)

// statsCache 让 /api/status 这种高频轮询接口不必每次都在 dbRead 读锁里跑完整
// 遍历：统计结果随曲库版本号缓存，只有数据真的变了才重算。TrackHasInfo →
// scan.IssueList 每首都分配一次切片，万级曲库把这段压在读锁里会拖慢写者
// （保存标签、扫描）。
var statsCache struct {
	mu      sync.Mutex
	ready   bool
	version uint64
	stats   core.Obj
}

// StatsSnapshot 返回当前曲库统计。命中缓存时只做一次浅拷贝（统计对象只有
// 扁平标量），未命中时在 dbRead 里算一次并缓存。
func StatsSnapshot() core.Obj {
	ver := store.DataVersion()
	statsCache.mu.Lock()
	if statsCache.ready && statsCache.version == ver {
		st := statsCopy(statsCache.stats)
		statsCache.mu.Unlock()
		return st
	}
	// 重算放在锁内：并发轮询时只有一个请求遍历曲库，其余排队拿同一个结果，
	// 比 N 个轮询各自把读锁占满一遍更省。版本号只增不减，若这里读到的仍是
	// 旧版本，下次调用会发现版本不一致而重算，不会长期返回过期统计。
	var st core.Obj
	store.DbRead(func(db core.Obj) {
		st = ComputeStats(db)
	})
	statsCache.stats, statsCache.version, statsCache.ready = st, ver, true
	st = statsCopy(st)
	statsCache.mu.Unlock()
	return st
}

func statsCopy(in core.Obj) core.Obj {
	out := make(core.Obj, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// ComputeStats 遍历曲库统计各状态数量。调用方已持有 dbRead 读锁时不要再在这里
// 取读锁（RWMutex 读者递归会在写者等待时互等）；HTTP 侧统一走 StatsSnapshot。
func ComputeStats(db core.Obj) core.Obj {
	// 必须在调用方已持有的 dbRead 回调内只读传入的 db，不能在这里再调用
	// jobs.TrackList()/dbRead：Go RWMutex 不允许读者在写者等待时递归获取读锁，
	// 否则 /api/status 会和一笔 saveTrack/ReplaceDB 永久互等。
	tracks := store.DbTracks(db)
	st := core.Obj{"tracks": 0, "missing": 0, "bad": 0, "warn": 0, "info": 0, "ok": 0,
		"orphan_lrc": 0, "instrumental": 0}
	missing, bad, warn, info, ok, inst, trackCount := 0, 0, 0, 0, 0, 0, 0
	for _, tv := range tracks {
		t, isObj := tv.(core.Obj)
		if !isObj {
			continue
		}
		trackCount++
		hasLrc := core.Str(t["lrc_path"]) != ""
		isInst, _ := t["instrumental"].(bool)
		noLrc := !hasLrc && !isInst
		if noLrc {
			missing++
		}
		switch core.Str(t["status"]) {
		case "bad":
			bad++
		case "warn":
			warn++
		default:
			if TrackHasInfo(t) {
				info++
			} else if !noLrc {
				// 缺歌词的曲目已经计入 missing，不能再算 ok：否则前端把 ok 当
				// 「正常」，会出现「正常 + 缺歌词 > 总曲目数」。纯音乐没歌词是
				// 常态，仍算 ok。
				ok++
			}
		}
		if isInst {
			inst++
		}
	}
	st["tracks"] = trackCount
	st["missing"], st["bad"], st["warn"], st["info"], st["ok"], st["instrumental"] = missing, bad, warn, info, ok, inst
	if v, ok := db["orphans"]; ok {
		switch x := v.(type) {
		case []interface{}:
			st["orphan_lrc"] = len(x)
		case []string:
			st["orphan_lrc"] = len(x)
		}
	}
	if v, ok := db["updated"]; ok {
		st["updated"] = v
	}
	return st
}

// MergeSameTimeForPlay：把同一时间戳的连续两行并成一条多行文本（英文在上、中文在下）。
func MergeSameTimeForPlay(entries []core.Entry) []interface{} {
	var out []interface{}
	i := 0
	for i < len(entries) {
		e := entries[i]
		text := e.Text
		if i+1 < len(entries) && entries[i+1].Start == e.Start {
			text = e.Text + "\n" + entries[i+1].Text
			i += 2
		} else {
			i++
		}
		out = append(out, core.Obj{"t": e.Start, "text": text})
	}
	return out
}

var startedAt = time.Now()

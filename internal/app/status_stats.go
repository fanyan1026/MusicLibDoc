package app

// 曲库状态统计：随曲库版本号缓存，只有数据真的变了才重算。
// /api/status 高频轮询，统计结果放在这里而不是每次进 handler 算。

import (
	"sync"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"github.com/fanyan1026/MusicLibDoc/internal/trackissue"
)

// StatusStats 是 /api/status 的曲库统计对象。字段与旧 map 协议一一对应；
// Updated 只在曲库带更新时间时输出，保持 omitempty 旧行为。
type StatusStats struct {
	Tracks       int   `json:"tracks"`
	Missing      int   `json:"missing"`
	Bad          int   `json:"bad"`
	Warn         int   `json:"warn"`
	Info         int   `json:"info"`
	OK           int   `json:"ok"`
	OrphanLRC    int   `json:"orphan_lrc"`
	Instrumental int   `json:"instrumental"`
	Updated      int64 `json:"updated,omitempty"`
}

// statusStatsCache 让 /api/status 这种高频轮询接口不必每次都在 dbRead 读锁里跑完整
// 遍历：统计结果随曲库版本号缓存，只有数据真的变了才重算。TrackHasInfo →
// trackissue.List 每首都分配一次切片，万级曲库把这段压在读锁里会拖慢写者
// （保存标签、扫描）。
var statusStatsCache struct {
	mu      sync.Mutex
	ready   bool
	version uint64
	stats   StatusStats
}

// StatusStats 返回当前曲库统计。StatusStats 只含标量，按值返回天然是副本。
func (s *CatalogService) StatusStats() StatusStats {
	ver := store.DataVersion()
	statusStatsCache.mu.Lock()
	if statusStatsCache.ready && statusStatsCache.version == ver {
		st := statusStatsCache.stats
		statusStatsCache.mu.Unlock()
		return st
	}
	// 重算放在锁内：并发轮询时只有一个请求遍历曲库，其余排队拿同一个结果，
	// 比 N 个轮询各自把读锁占满一遍更省。版本号只增不减，若这里读到的仍是
	// 旧版本，下次调用会发现版本不一致而重算，不会长期返回过期统计。
	var st StatusStats
	store.DbRead(func(lib *model.Library) {
		st = computeStatusStats(lib)
	})
	statusStatsCache.stats, statusStatsCache.version, statusStatsCache.ready = st, ver, true
	statusStatsCache.mu.Unlock()
	return st
}

// computeStatusStats 遍历曲库统计各状态数量。调用方已持有 dbRead 读锁时不要再在这里
// 取读锁（RWMutex 读者递归会在写者等待时互等）；HTTP 侧统一走 StatusStats。
func computeStatusStats(lib *model.Library) StatusStats {
	// 必须在调用方已持有的 DbRead 回调内只读传入的 lib，不能在这里再调用
	// library.Tracks.ListTracks()/DbRead：Go RWMutex 不允许读者在写者等待时递归获取读锁，
	// 否则 /api/status 会和一笔 saveTrack/ReplaceDB 永久互等。
	var st StatusStats
	if lib != nil {
		for _, t := range lib.Tracks {
			st.Tracks++
			hasLrc := t.LrcPath != ""
			isInst := t.Instrumental
			noLrc := !hasLrc && !isInst
			if noLrc {
				st.Missing++
			}
			switch t.Status {
			case "bad":
				st.Bad++
			case "warn":
				st.Warn++
			default:
				if trackHasInfo(t) {
					st.Info++
				} else if !noLrc {
					// 缺歌词的曲目已经计入 missing，不能再算 ok：否则前端把 ok 当
					// 「正常」，会出现「正常 + 缺歌词 > 总曲目数」。纯音乐没歌词是
					// 常态，仍算 ok。
					st.OK++
				}
			}
			if isInst {
				st.Instrumental++
			}
		}
		if lib.Orphans != nil {
			st.OrphanLRC = len(lib.Orphans)
		}
		if lib.Updated != 0 {
			st.Updated = lib.Updated
		}
	}
	return st
}

func trackHasInfo(t model.Track) bool {
	for _, i := range trackissue.List(t) {
		if i.Level == "info" {
			return true
		}
	}
	return false
}

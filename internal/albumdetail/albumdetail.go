// Package albumdetail 提供跨平台的专辑详情解析与缓存。
//
// 平台网络请求仍在 internal/provider（网易云 / QQ 等各自实现）；这里负责：
//  1. 按注册表能力选择平台详情实现，未识别 source 兜底到主专辑源；
//  2. 详情缓存：成功 12 小时、失败 10 分钟，空曲目详情按失败处理并重试。
package albumdetail

import (
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
)

// DetailEntry 是主专辑源按专辑 id 缓存的条目。
type DetailEntry struct {
	Detail *core.AlbumDetail
	At     time.Time
}

// AlbumDetailHit 是按「source + albumID」缓存详情的条目。
type AlbumDetailHit struct {
	At  time.Time
	Det *core.AlbumDetail
}

var (
	DetailMu    sync.Mutex
	DetailCache = map[string]*DetailEntry{}
)

var (
	AlbumDetailCacheMu sync.Mutex
	AlbumDetailCache   = map[string]AlbumDetailHit{}
	// 访问顺序与在途请求表都由 AlbumDetailCacheMu 保护。有界 LRU 避免
	// 超过容量时整表清空导致全部热请求同时回源；singleflight 让同键并发只取一次。
	albumDetailSeq   = map[string]uint64{}
	albumDetailClock uint64
	albumDetailFlys  = map[string]*albumDetailFlight{}
)

const (
	albumDetailCacheMax = 200
)

type albumDetailFlight struct {
	done chan struct{}
	det  *core.AlbumDetail
}

func albumDetailTouchLocked(key string) {
	albumDetailClock++
	albumDetailSeq[key] = albumDetailClock
}

func albumDetailPutLocked(key string, hit AlbumDetailHit) {
	AlbumDetailCache[key] = hit
	albumDetailTouchLocked(key)
	for len(AlbumDetailCache) > albumDetailCacheMax {
		oldest := ""
		var oldestSeq uint64
		first := true
		for k := range AlbumDetailCache {
			s := albumDetailSeq[k]
			if first || s < oldestSeq {
				oldest, oldestSeq, first = k, s, false
			}
		}
		if oldest == "" {
			break
		}
		delete(AlbumDetailCache, oldest)
		delete(albumDetailSeq, oldest)
	}
}

const detailOKTTL = 12 * time.Hour
const detailBadTTL = 10 * time.Minute

// AlbumDetailFor 返回平台专辑详情，无详情或空 id 时返回 nil。
func AlbumDetailFor(cfg *provider.Runtime, source, albumID string) *core.AlbumDetail {
	albumID = strings.TrimSpace(albumID)
	if albumID == "" {
		return nil
	}
	if src := provider.SourceByAny(source); src != nil && src.AlbumDetail != nil && !src.PrimaryAlbum {
		return src.AlbumDetail(cfg, albumID)
	}
	// 主专辑平台走 DetailCache（按 albumID 缓存），未识别的 source 也兜底到主源。
	return AlbumDetailNetease(cfg, albumID)
}

// AlbumDetailNetease 取主专辑源（网易云）详情并按成功率缓存。
func AlbumDetailNetease(cfg *provider.Runtime, albumID string) *core.AlbumDetail {
	if albumID == "" {
		return nil
	}
	DetailMu.Lock()
	if e := DetailCache[albumID]; e != nil {
		ttl := detailOKTTL
		if e.Detail == nil {
			ttl = detailBadTTL
		}
		if time.Since(e.At) < ttl {
			d := e.Detail
			DetailMu.Unlock()
			return d
		}
	}
	DetailMu.Unlock()
	d := provider.NeteaseAlbumDetail(cfg, albumID)
	if d != nil || provider.ContextErr(cfg) == nil {
		DetailMu.Lock()
		DetailCache[albumID] = &DetailEntry{Detail: d, At: time.Now()}
		if len(DetailCache) > 2048 {
			for k, v := range DetailCache {
				ttl := detailOKTTL
				if v.Detail == nil {
					ttl = detailBadTTL
				}
				if time.Since(v.At) > ttl {
					delete(DetailCache, k)
				}
			}
		}
		DetailMu.Unlock()
	}
	return d
}

// DetailCached 返回按「source + albumID」缓存的详情；成功 12 小时、失败 10 分钟。
func DetailCached(cfg *provider.Runtime, source, albumID string) *core.AlbumDetail {
	ck := source + "\x00" + albumID
	AlbumDetailCacheMu.Lock()
	if hit, ok := AlbumDetailCache[ck]; ok {
		ttl := detailOKTTL
		if hit.Det == nil {
			ttl = detailBadTTL
		}
		if time.Since(hit.At) < ttl {
			albumDetailTouchLocked(ck)
			AlbumDetailCacheMu.Unlock()
			return hit.Det
		}
	}
	if fly, ok := albumDetailFlys[ck]; ok {
		AlbumDetailCacheMu.Unlock()
		<-fly.done
		return fly.det
	}
	fly := &albumDetailFlight{done: make(chan struct{})}
	albumDetailFlys[ck] = fly
	AlbumDetailCacheMu.Unlock()

	det := AlbumDetailFor(cfg, source, albumID)
	// 平台可能返回「成功但 0 曲目」（QQ 风控/专辑下架）：按成功缓存 12 小时会让
	// has_detail 长期为 false。这里降级成失败，10 分钟后自动重试。
	if det != nil && len(det.Songs) == 0 && len(det.SongsMeta) == 0 {
		det = nil
	}
	AlbumDetailCacheMu.Lock()
	if det != nil || provider.ContextErr(cfg) == nil {
		albumDetailPutLocked(ck, AlbumDetailHit{At: time.Now(), Det: det})
	}
	if albumDetailFlys[ck] == fly {
		delete(albumDetailFlys, ck)
	}
	fly.det = det
	close(fly.done)
	AlbumDetailCacheMu.Unlock()
	return det
}

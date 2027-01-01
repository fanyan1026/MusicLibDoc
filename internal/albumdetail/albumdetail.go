// Package albumdetail 提供跨平台的专辑详情解析与缓存。
//
// 平台网络请求仍在 internal/provider（网易云 / QQ 等各自实现）；这里负责：
//  1. 按注册表能力选择平台详情实现，未识别 source 兜底到主专辑源；
//  2. 只有一套详情缓存：按「规范 source + albumID」做 TTL（成功 12 小时、
//     失败 10 分钟）+ 有界 LRU + singleflight；空曲目详情按失败处理并重试。
package albumdetail

import (
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
)

// AlbumDetailHit 是按「source + albumID」缓存详情的条目。
type AlbumDetailHit struct {
	At  time.Time
	Det *core.AlbumDetail
}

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

// primaryAlbumSourceName 返回注册表里主专辑平台的内部代号（用于缓存键归一）。
func primaryAlbumSourceName() string {
	for _, s := range provider.Sources() {
		if s != nil && s.PrimaryAlbum {
			return s.Name
		}
	}
	return "netease"
}

// AlbumDetailFor 返回平台专辑详情，无详情或空 id 时返回 nil。
// 非主专辑平台直接走平台详情实现；主专辑平台与未识别 source 走主源缓存。
func AlbumDetailFor(cfg *provider.Runtime, source, albumID string) *core.AlbumDetail {
	albumID = strings.TrimSpace(albumID)
	if albumID == "" {
		return nil
	}
	if src := provider.SourceByAny(source); src != nil && src.AlbumDetail != nil && !src.PrimaryAlbum {
		return src.AlbumDetail(cfg, albumID)
	}
	return AlbumDetailNetease(cfg, albumID)
}

// AlbumDetailNetease 取主专辑源（网易云）详情；与其他平台共用同一套
// source+albumID 的 TTL + 有界 LRU + singleflight 缓存。
func AlbumDetailNetease(cfg *provider.Runtime, albumID string) *core.AlbumDetail {
	albumID = strings.TrimSpace(albumID)
	if albumID == "" {
		return nil
	}
	return detailCachedWithFetcher(cfg, primaryAlbumSourceName(), albumID, provider.NeteaseAlbumDetail)
}

// DetailCached 返回按「规范 source + albumID」缓存的详情；成功 12 小时、失败 10 分钟。
// 主专辑平台（含空/未知 source 的主源回落）归一成同一个缓存键，非主源按各自
// 平台代号分键，避免不同 source 的专辑 id 混用；同一键并发只回源一次。
func DetailCached(cfg *provider.Runtime, source, albumID string) *core.AlbumDetail {
	albumID = strings.TrimSpace(albumID)
	if albumID == "" {
		return nil
	}
	name, fetch := albumDetailSourceFetcher(source)
	return detailCachedWithFetcher(cfg, name, albumID, fetch)
}

// albumDetailSourceFetcher 把 source 归一为缓存键代号与对应拉取实现。
// 未识别/主专辑 source 统一落到主源，和 AlbumDetailFor 的分派保持一致。
func albumDetailSourceFetcher(source string) (string, func(*provider.Runtime, string) *core.AlbumDetail) {
	if src := provider.SourceByAny(source); src != nil && src.AlbumDetail != nil && !src.PrimaryAlbum {
		return src.Name, src.AlbumDetail
	}
	return primaryAlbumSourceName(), provider.NeteaseAlbumDetail
}

func detailCachedWithFetcher(cfg *provider.Runtime, source, albumID string, fetch func(*provider.Runtime, string) *core.AlbumDetail) *core.AlbumDetail {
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

	// fetch panic 时清理 in-flight 并唤醒等待者，否则同键等待者会永久阻塞、
	// flight 也不会被移除；异常继续向上传播，不把失败写进缓存。
	// recover 只包住 fetch：fetch 期间未持有缓存锁，清理时加锁不会自锁；
	// 收尾段自身若 panic 则跳过 recover，由 finishAlbumDetailFlight 的 defer
	// 释放锁后继续向上抛，避免在已持锁时再次 Lock 造成死锁。
	det := func() *core.AlbumDetail {
		defer func() {
			if r := recover(); r != nil {
				abortAlbumDetailFlight(ck, fly)
				panic(r)
			}
		}()
		return fetch(cfg, albumID)
	}()
	// 平台可能返回「成功但 0 曲目」（QQ 风控/专辑下架）：按成功缓存 12 小时会让
	// has_detail 长期为 false。这里降级成失败，10 分钟后自动重试。
	if det != nil && len(det.Songs) == 0 && len(det.SongsMeta) == 0 {
		det = nil
	}
	cacheable := det != nil || provider.ContextErr(cfg) == nil
	finishAlbumDetailFlight(ck, fly, det, cacheable)
	return det
}

func abortAlbumDetailFlight(ck string, fly *albumDetailFlight) {
	AlbumDetailCacheMu.Lock()
	defer AlbumDetailCacheMu.Unlock()
	dropAlbumDetailFlightLocked(ck, fly)
}

// dropAlbumDetailFlightLocked 放弃一条未完成的 flight；调用方必须已持有 AlbumDetailCacheMu。
func dropAlbumDetailFlightLocked(ck string, fly *albumDetailFlight) {
	if albumDetailFlys[ck] == fly {
		delete(albumDetailFlys, ck)
	}
	fly.det = nil
	closeAlbumDetailFlight(fly)
}

func finishAlbumDetailFlight(ck string, fly *albumDetailFlight, det *core.AlbumDetail, cacheable bool) {
	AlbumDetailCacheMu.Lock()
	finished := false
	defer func() {
		// 收尾段自身 panic 时仍要在已持有的锁内清掉 flight 并唤醒等待者，
		// 然后释放锁让异常继续向上抛；不能再调用会加同一把锁的 abort helper。
		if !finished {
			dropAlbumDetailFlightLocked(ck, fly)
		}
		AlbumDetailCacheMu.Unlock()
	}()
	if cacheable {
		albumDetailPutLocked(ck, AlbumDetailHit{At: time.Now(), Det: det})
	}
	if albumDetailFlys[ck] == fly {
		delete(albumDetailFlys, ck)
	}
	fly.det = det
	closeAlbumDetailFlight(fly)
	finished = true
}

func closeAlbumDetailFlight(fly *albumDetailFlight) {
	select {
	case <-fly.done:
	default:
		close(fly.done)
	}
}

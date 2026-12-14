package albummeta

// 专辑级的网络请求已经按「一平台一文件」搬到 provider 了：
//   - 网易云专辑检索 / 详情：provider_netease.go 的 NeteaseAlbumQuery / NeteaseAlbumDetail
//   - QQ 专辑详情 / 单曲详情 / 歌手专辑 / 专辑检索：provider_qq.go 的 QQ*
//
// 这里只留这层自己的两件事，它们都属于「跨平台统一策略」而不是某个平台的知识：
//  1. 查询词归一：CleanAlbumName + NumeralToDigits 生成最多 3 档候选词，逐档递减，
//     命中即停（老版 album_search 的口径）；
//  2. 缓存：专辑检索 10 分钟；专辑详情成功 12 小时、失败 10 分钟。缓存放在这层而不是
//     各平台文件里，是为了让所有平台共用同一套 TTL —— 点开同一张专辑不会反复打接口，
//     平台风控/抖动过去后又能自动重试，同时新增平台不用再复制一份缓存逻辑。

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

// AlbumSearch 等价 albummeta.album_search：网易云 type=10，查询词 3 档递进，结果缓存 10 分钟。
func AlbumSearch(cfg Obj, artist, albumHint string, limit int) []AlbumItem {
	if limit <= 0 {
		limit = 8
	}
	ck := fmt.Sprintf("%s\x00%s\x00%d", strings.TrimSpace(artist), strings.TrimSpace(albumHint), limit)
	AlbumSearchCacheMu.Lock()
	if hit, ok := AlbumSearchCache[ck]; ok && time.Since(hit.At) < albumSearchCacheTTL {
		AlbumSearchCacheMu.Unlock()
		return hit.Items
	}
	AlbumSearchCacheMu.Unlock()

	h := scan.CleanAlbumName(albumHint)
	var queries []string
	for _, q := range []string{
		strings.TrimSpace(h + " " + artist), strings.TrimSpace(h),
		strings.TrimSpace(scan.NumeralToDigits(h)), strings.TrimSpace(artist),
	} {
		if q == "" {
			continue
		}
		dup := false
		for _, x := range queries {
			if x == q {
				dup = true
				break
			}
		}
		if !dup {
			queries = append(queries, q)
		}
	}
	var out []AlbumItem
	if len(queries) > 3 {
		queries = queries[:3]
	}
	for _, q := range queries {
		items := provider.NeteaseAlbumQuery(cfg, q, limit)
		if len(items) > 0 {
			out = items
			break
		}
	}
	if len(out) > 0 || provider.ContextErr(cfg) == nil {
		AlbumSearchCacheMu.Lock()
		if len(AlbumSearchCache) > 300 {
			AlbumSearchCache = map[string]AlbumSearchHit{}
		}
		AlbumSearchCache[ck] = AlbumSearchHit{At: time.Now(), Items: out}
		AlbumSearchCacheMu.Unlock()
	}
	return out
}

func albumSearchArtist(cfg Obj, artist string, limit int) []AlbumItem {
	artist = strings.TrimSpace(artist)
	if artist == "" {
		return nil
	}
	return AlbumSearch(cfg, artist, "", limit)
}

// ---------- 详情缓存 ----------

// 专辑详情缓存：成功缓存 12 小时，失败缓存 10 分钟（平台风控/网络抖动过去后能自动重试，
// 曲库有 1400+ 张专辑时也不会每次点开都打一次平台接口）。
type cacheEntry struct {
	detail *AlbumDetail
	at     time.Time
}

var (
	DetailMu    sync.Mutex
	DetailCache = map[string]*cacheEntry{}
)

const detailOKTTL = 12 * time.Hour
const detailBadTTL = 10 * time.Minute

// 刮削网络请求的缓存与等待时间：搜索结果 10 分钟、QQ 歌手缓存 15 分钟；
// 单次平台请求的总预算在 provider.AlbumNetTimeout（按专辑封顶，不在这里）。
const (
	albumSearchCacheTTL = 10 * time.Minute
	qqArtistCacheTTL    = 15 * time.Minute
)

func AlbumDetailNetease(cfg Obj, albumID string) *AlbumDetail {
	if albumID == "" {
		return nil
	}
	DetailMu.Lock()
	if e := DetailCache[albumID]; e != nil {
		ttl := detailOKTTL
		if e.detail == nil {
			ttl = detailBadTTL
		}
		if time.Since(e.at) < ttl {
			d := e.detail
			DetailMu.Unlock()
			return d
		}
	}
	DetailMu.Unlock()
	d := provider.NeteaseAlbumDetail(cfg, albumID)
	if d != nil || provider.ContextErr(cfg) == nil {
		DetailMu.Lock()
		DetailCache[albumID] = &cacheEntry{detail: d, at: time.Now()}
		if len(DetailCache) > 2048 {
			for k, v := range DetailCache {
				ttl := detailOKTTL
				if v.detail == nil {
					ttl = detailBadTTL
				}
				if time.Since(v.at) > ttl {
					delete(DetailCache, k)
				}
			}
		}
		DetailMu.Unlock()
	}
	return d
}

// ---------- QQ 歌手专辑：缓存包装 ----------

// qqArtistAlbums 给 provider.QqArtistAlbums 套一层按歌手名的 15 分钟缓存：
// 抓取逻辑（smartbox 找歌 → 取歌手 mid → 分页取专辑）全在平台文件里，
// 这里只管「同一个歌手名 15 分钟内只打一次接口」。
func qqArtistAlbums(cfg Obj, artist string, limit int) []AlbumItem {
	artist = strings.TrimSpace(artist)
	if artist == "" {
		return nil
	}
	ck := strings.ToLower(artist)
	qqArtistCacheMu.Lock()
	if hit, ok := qqArtistCache[ck]; ok && time.Since(hit.at) < qqArtistCacheTTL {
		items := hit.items
		qqArtistCacheMu.Unlock()
		if limit > 0 && len(items) > limit {
			items = items[:limit]
		}
		return items
	}
	qqArtistCacheMu.Unlock()

	albums := provider.QqArtistAlbums(cfg, artist, limit)
	if len(albums) > 0 {
		qqArtistCacheMu.Lock()
		if len(qqArtistCache) > 100 {
			qqArtistCache = map[string]qqArtistHit{}
		}
		qqArtistCache[ck] = qqArtistHit{at: time.Now(), items: albums}
		qqArtistCacheMu.Unlock()
	}
	return albums
}

func DetailCached(cfg Obj, source, albumID string) *AlbumDetail {
	ck := source + "\x00" + albumID
	AlbumDetailCacheMu.Lock()
	if hit, ok := AlbumDetailCache[ck]; ok {
		// 与 DetailCache 的策略保持一致：成功 12 小时，失败 10 分钟。
		// 之前这里一律 10 分钟，和上面注释矛盾，大曲库会周期性重新打平台接口。
		ttl := detailOKTTL
		if hit.Det == nil {
			ttl = detailBadTTL
		}
		if time.Since(hit.At) < ttl {
			AlbumDetailCacheMu.Unlock()
			return hit.Det
		}
	}
	AlbumDetailCacheMu.Unlock()
	det := AlbumDetailFor(cfg, source, albumID)
	// 平台可能返回「成功但 0 曲目」（QQ 风控/专辑下架）：按成功缓存 12 小时会让
	// has_detail 长期为 false。这里降级成失败，10 分钟后自动重试。
	if det != nil && len(det.Songs) == 0 && len(det.SongsMeta) == 0 {
		det = nil
	}
	if det != nil || provider.ContextErr(cfg) == nil {
		AlbumDetailCacheMu.Lock()
		if len(AlbumDetailCache) > 200 {
			AlbumDetailCache = map[string]AlbumDetailHit{}
		}
		AlbumDetailCache[ck] = AlbumDetailHit{At: time.Now(), Det: det}
		AlbumDetailCacheMu.Unlock()
	}
	return det
}

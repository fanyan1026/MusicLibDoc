package albummeta

// 专辑级的网络请求已经按「一平台一文件」搬到 provider 了：
//   - 网易云专辑检索 / 详情：provider_netease.go 的 NeteaseAlbumSearch / NeteaseAlbumDetail
//   - QQ 专辑详情 / 单曲详情 / 歌手专辑 / 专辑检索：provider_qq.go 的 QQ*
//
// 这里只留这层自己的两件事，它们都属于「跨平台统一策略」而不是某个平台的知识：
//  1. 候选抓取：按注册表给的能力（AlbumSearch / ArtistAlbums）去抓，不认平台名；
//  2. 缓存：专辑检索 10 分钟；歌手专辑 15 分钟；专辑详情成功 12 小时、失败 10 分钟。
//     缓存放在这层而不是各平台文件里，是为了让所有平台共用同一套 TTL —— 点开同一张
//     专辑不会反复打接口，平台风控/抖动过去后又能自动重试，新增平台不用复制缓存逻辑。

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
)

// AlbumSearch 保持老的对外语义（主专辑平台的「歌手 + 线索」检索）。
func AlbumSearch(cfg *provider.Runtime, artist, albumHint string, limit int) []AlbumItem {
	return albumSearchCached(cfg, primaryAlbumSource(), artist, albumHint, limit)
}

func albumSearchArtist(cfg *provider.Runtime, artist string, limit int) []AlbumItem {
	if strings.TrimSpace(artist) == "" {
		return nil
	}
	return AlbumSearch(cfg, artist, "", limit)
}

// albumSearchCached 给任意平台的 AlbumSearch 套 10 分钟缓存并做空结果负缓存。
// 查询词归一在各平台自己的 AlbumSearch 里（比如网易云的 3 档递减），这里只管缓存。
func albumSearchCached(cfg *provider.Runtime, src *provider.Source, artist, albumHint string, limit int) []AlbumItem {
	if src == nil || src.AlbumSearch == nil {
		return nil
	}
	if limit <= 0 {
		limit = 8
	}
	ck := fmt.Sprintf("%s\x00%s\x00%s\x00%d", src.Label, strings.TrimSpace(artist), strings.TrimSpace(albumHint), limit)
	AlbumSearchCacheMu.Lock()
	if hit, ok := AlbumSearchCache[ck]; ok && time.Since(hit.At) < albumSearchCacheTTL {
		AlbumSearchCacheMu.Unlock()
		return hit.Items
	}
	AlbumSearchCacheMu.Unlock()

	out := src.AlbumSearch(cfg, artist, albumHint, limit)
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

// 刮削网络请求的缓存与等待时间：搜索结果 10 分钟、歌手专辑 15 分钟；
// 单次平台请求的总预算在 provider.AlbumNetTimeout（按专辑封顶，不在这里）。
const (
	albumSearchCacheTTL = 10 * time.Minute
	artistAlbumsTTL     = 15 * time.Minute
)

func AlbumDetailNetease(cfg *provider.Runtime, albumID string) *AlbumDetail {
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

// ---------- 歌手专辑：缓存包装 ----------

// artistAlbumsCached 给任意带 ArtistAlbums 能力的平台套一层「按歌手名 15 分钟」缓存：
// 抓取逻辑（smartbox 找歌 → 取歌手 mid → 分页取专辑）全在平台文件里，
// 这里只管同一个歌手名在窗口内只打一次接口。
func artistAlbumsCached(cfg *provider.Runtime, src *provider.Source, artist string, limit int) []AlbumItem {
	if src == nil || src.ArtistAlbums == nil {
		return nil
	}
	artist = strings.TrimSpace(artist)
	if artist == "" {
		return nil
	}
	ck := src.Label + "\x00" + strings.ToLower(artist)
	artistAlbumsMu.Lock()
	if hit, ok := artistAlbumsCache[ck]; ok && time.Since(hit.at) < artistAlbumsTTL {
		items := hit.items
		artistAlbumsMu.Unlock()
		if limit > 0 && len(items) > limit {
			items = items[:limit]
		}
		return items
	}
	artistAlbumsMu.Unlock()

	albums := src.ArtistAlbums(cfg, artist, limit)
	if len(albums) > 0 {
		artistAlbumsMu.Lock()
		if len(artistAlbumsCache) > 100 {
			artistAlbumsCache = map[string]artistAlbumsHit{}
		}
		artistAlbumsCache[ck] = artistAlbumsHit{at: time.Now(), items: albums}
		artistAlbumsMu.Unlock()
	}
	return albums
}

// ---------- 平台选择：只认注册表 ----------

// primaryAlbumSource 返回注册表里声明为「主专辑源」的平台（目前是网易云）。
func primaryAlbumSource() *provider.Source {
	return provider.SourceByLabel(provider.PrimaryAlbumLabel())
}

// albumSources 按注册表顺序返回本次参与候选抓取的平台：空 platforms 表示不限平台，
// 只保留声明了专辑能力（AlbumDetail）的平台，这样新增平台只要注册即可参与。
func albumSources(platforms []string) []*provider.Source {
	var out []*provider.Source
	for _, s := range provider.Sources() {
		if s.AlbumDetail == nil {
			continue
		}
		if len(platforms) == 0 || core.Contains(platforms, s.Label) {
			out = append(out, s)
		}
	}
	return out
}

func DetailCached(cfg *provider.Runtime, source, albumID string) *AlbumDetail {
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

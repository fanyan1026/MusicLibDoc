package albummeta

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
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
		items := neteaseAlbumQuery(cfg, q, limit)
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

func neteaseAlbumQuery(cfg Obj, q string, limit int) []AlbumItem {
	for _, path := range []string{"/api/search/get/web", "/api/cloudsearch/pc"} {
		v := url.Values{}
		v.Set("s", q)
		v.Set("type", "10")
		v.Set("offset", "0")
		v.Set("limit", strconv.Itoa(limit))
		v.Set("total", "true")
		body, err := provider.GetFirstOK(cfg, provider.NeteaseURLs(path+"?"+v.Encode()), provider.NeteaseHeaders(),
			provider.ProviderCookie(cfg, "netease"))
		if err != nil {
			continue
		}
		var res struct {
			Result struct {
				Albums []struct {
					ID          json.Number           `json:"id"`
					Name        string                `json:"name"`
					Size        int                   `json:"size"`
					PublishTime int64                 `json:"publishTime"`
					Artist      struct{ Name string } `json:"artist"`
				} `json:"albums"`
			} `json:"result"`
		}
		if json.Unmarshal(body, &res) != nil {
			continue
		}
		var items []AlbumItem
		for i, a := range res.Result.Albums {
			if i >= limit {
				break
			}
			year := 0
			if a.PublishTime > 0 {
				year = time.Unix(a.PublishTime/1000, 0).Year()
			}
			items = append(items, AlbumItem{Source: "网易云", ID: a.ID.String(),
				Name: strings.TrimSpace(a.Name), Artist: strings.TrimSpace(a.Artist.Name),
				Size: a.Size, Year: year})
		}
		if len(items) > 0 {
			return items
		}
	}
	return nil
}

func albumSearchArtist(cfg Obj, artist string, limit int) []AlbumItem {
	artist = strings.TrimSpace(artist)
	if artist == "" {
		return nil
	}
	return AlbumSearch(cfg, artist, "", limit)
}

// ---------- 详情 ----------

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

// 刮削网络请求的缓存与等待时间：搜索结果 10 分钟、QQ 歌手缓存 15 分钟，
// 单次平台请求最多等 20 秒。
const (
	albumSearchCacheTTL = 10 * time.Minute
	qqArtistCacheTTL    = 15 * time.Minute
	albumNetTimeout     = 20 * time.Second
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
	d := albumDetailNeteaseFetch(cfg, albumID)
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

func albumDetailNeteaseFetch(cfg Obj, albumID string) *AlbumDetail {
	var body []byte
	var err error
	found := false
	// 平台现在对 /api/album/{id} 做风控（返回 code=-462「请绑定手机」），
	// /api/v1/album/{id} 仍是同一份数据且匿名可用，所以按「三档路径 × 三个 CDN」依次试。
	urls := append(provider.NeteaseURLs("/api/album/"+albumID), provider.NeteaseURLs("/api/v1/album/"+albumID)...)
	urls = append(urls, provider.NeteaseURLs("/api/v2/album/"+albumID)...)
	// 9 个入口 × 每次最多 2 次重试 × 8 秒，最坏能拖十几分钟；给单张专辑一个总预算，
	// 到点立刻收手，剩下的入口交给下一次请求（失败缓存 10 分钟后再试）。
	ctx, cancel := context.WithTimeout(provider.Ctx(cfg), albumNetTimeout)
	defer cancel()
	for _, u := range urls {
		if ctx.Err() != nil {
			break
		}
		body, err = provider.HttpGetCtx(ctx, cfg, u, provider.NeteaseHeaders(), provider.ProviderCookie(cfg, "netease"))
		if err != nil {
			continue
		}
		var probe map[string]interface{}
		if json.Unmarshal(body, &probe) != nil {
			continue
		}
		if code := core.NumOr(probe["code"], 0); code != 0 && code != 200 {
			// 风控/需要登录等业务错误，换下一个入口
			continue
		}
		if songs, _ := probe["songs"].([]interface{}); len(songs) > 0 {
			found = true
			break
		}
		if al, _ := probe["album"].(map[string]interface{}); al != nil {
			if ss, _ := al["songs"].([]interface{}); len(ss) > 0 {
				found = true
				break
			}
		}
	}
	if !found {
		// 任务被取消不是「9 个入口都失败」，不打 WARN，也不走失败缓存。
		if ctx.Err() != nil {
			return nil
		}
		Logf("WARN", "Failed to fetch album details (NetEase id="+albumID+"); all endpoints tried")
		return nil
	}
	var raw map[string]interface{}
	if json.Unmarshal(body, &raw) != nil {
		return nil
	}
	al, _ := raw["album"].(map[string]interface{})
	songsRaw, _ := raw["songs"].([]interface{})
	if len(songsRaw) == 0 && al != nil {
		songsRaw, _ = al["songs"].([]interface{})
	}
	var songs []string
	var meta []SongMeta
	for _, s := range songsRaw {
		m, ok := s.(map[string]interface{})
		if !ok {
			continue
		}
		dur := core.NumOr(m["duration"], 0)
		if dur > 1000 {
			dur = dur / 1000.0
		}
		name := strings.TrimSpace(core.Str(m["name"]))
		songs = append(songs, name)
		meta = append(meta, SongMeta{ID: core.Str(m["id"]), Name: name, Duration: core.RoundN(dur, 2)})
	}
	name, artist, year := "", "", 0
	albSize := len(songs)
	if al != nil {
		name = strings.TrimSpace(core.Str(al["name"]))
		if a, ok := al["artist"].(map[string]interface{}); ok {
			artist = strings.TrimSpace(core.Str(a["name"]))
		}
		if pt := core.NumOr(al["publishTime"], 0); pt > 0 {
			year = time.Unix(int64(pt)/1000, 0).Year()
		}
		if n := int(core.NumOr(al["size"], 0)); n > 0 || albSize == 0 {
			albSize = n
		}
	}
	return &AlbumDetail{Name: name, Artist: artist, Year: year, Size: albSize,
		Songs: songs, SongsMeta: meta}
}

func qqAlbumDetail(cfg Obj, albumMid string) *AlbumDetail {
	if albumMid == "" {
		return nil
	}
	// 老接口与 musicu 各 2 次重试，单张最坏能拖到半分钟；给两条路径一个总预算，
	// 到点即收手，避免串行 8 张候选把一次核对拖成几分钟。
	ctx, cancel := context.WithTimeout(provider.Ctx(cfg), albumNetTimeout)
	defer cancel()
	q := url.Values{}
	q.Set("albummid", albumMid)
	q.Set("format", "json")
	q.Set("g_tk", "5381")
	q.Set("platform", "yqq")
	q.Set("needNewCode", "0")
	q.Set("uin", provider.QqLoginUin(cfg))
	q.Set("loginUin", provider.QqLoginUin(cfg))
	q.Set("hostUin", "0")
	q.Set("inCharset", "utf8")
	q.Set("outCharset", "utf-8")
	q.Set("notice", "0")
	if body, err := provider.HttpGetCtx(ctx, cfg, provider.QQAlbumInfoURL+"?"+q.Encode(),
		provider.QqHeaders(), provider.ProviderCookie(cfg, "qq")); err == nil {
		var raw map[string]interface{}
		if json.Unmarshal(body, &raw) == nil {
			d, _ := raw["data"].(map[string]interface{})
			var songs []string
			var meta []SongMeta
			discs := map[string]bool{}
			if d != nil {
				if list, ok := d["list"].([]interface{}); ok {
					for _, s := range list {
						m, ok := s.(map[string]interface{})
						if !ok {
							continue
						}
						name := strings.TrimSpace(core.Str(m["songname"]))
						if name == "" {
							name = strings.TrimSpace(core.Str(m["title"]))
						}
						if name == "" {
							name = strings.TrimSpace(core.Str(m["name"]))
						}
						if name == "" {
							continue
						}
						songs = append(songs, name)
						meta = append(meta, SongMeta{ID: core.Str(m["songmid"]), Name: name,
							Duration: core.RoundN(core.NumOr(m["interval"], 0), 2)})
						if cd := core.Str(m["belongCD"]); cd != "" {
							discs[cd] = true
						}
					}
				}
				name := strings.TrimSpace(core.Str(d["name"]))
				if name != "" || len(songs) > 0 {
					pub := core.Str(d["aDate"])
					if pub == "" {
						pub = core.Str(d["public_time"])
					}
					size := int(core.NumOr(d["total"], 0))
					if size == 0 {
						size = len(songs)
					}
					nd := len(discs)
					if nd == 0 {
						nd = 1
					}
					return &AlbumDetail{Name: name, Artist: strings.TrimSpace(core.Str(d["singername"])),
						Year: atoi4(pub), Size: size, Songs: songs, SongsMeta: meta, Discs: nd}
				}
			}
		}
	}
	payload := map[string]interface{}{
		"comm": map[string]interface{}{"ct": 24, "cv": 0, "uin": provider.QqLoginUin(cfg)},
		"req_0": map[string]interface{}{
			"module": "music.musichallAlbum.AlbumInfoServer",
			"method": "GetAlbumDetail",
			"param":  map[string]interface{}{"albumID": 0, "albumMid": albumMid},
		},
	}
	b, _ := json.Marshal(payload)
	body, err := provider.PostJSONCtx(ctx, cfg, provider.QQMusicu, b, provider.QqHeaders(), provider.ProviderCookie(cfg, "qq"))
	if err != nil {
		return nil
	}
	return ParseQQMusicuAlbumDetail(body)
}

func ParseQQMusicuAlbumDetail(body []byte) *AlbumDetail {
	var res struct {
		Req0 struct {
			Data struct {
				BasicInfo struct {
					AlbumName   string `json:"albumName"`
					PublishDate string `json:"publishDate"`
				} `json:"basicInfo"`
				SongList []struct {
					Name     string  `json:"name"`
					MID      string  `json:"mid"`
					Interval float64 `json:"interval"`
				} `json:"songList"`
			} `json:"data"`
		} `json:"req_0"`
	}
	if json.Unmarshal(body, &res) != nil {
		return nil
	}
	var songs []string
	var meta []SongMeta
	for _, s := range res.Req0.Data.SongList {
		name := strings.TrimSpace(s.Name)
		if name == "" {
			continue
		}
		songs = append(songs, name)
		meta = append(meta, SongMeta{ID: s.MID, Name: name, Duration: core.RoundN(s.Interval, 2)})
	}
	return &AlbumDetail{Name: strings.TrimSpace(res.Req0.Data.BasicInfo.AlbumName),
		Artist: "", Year: atoi4(res.Req0.Data.BasicInfo.PublishDate),
		Size: len(songs), Songs: songs, SongsMeta: meta, Discs: 1}
}

func qqSongDetail(cfg Obj, songmid string) map[string]interface{} {
	if songmid == "" {
		return nil
	}
	q := url.Values{}
	q.Set("songmid", songmid)
	q.Set("format", "json")
	q.Set("platform", "yqq")
	q.Set("needNewCode", "0")
	q.Set("g_tk", "5381")
	q.Set("uin", provider.QqLoginUin(cfg))
	q.Set("loginUin", provider.QqLoginUin(cfg))
	q.Set("hostUin", "0")
	q.Set("inCharset", "utf8")
	q.Set("outCharset", "utf-8")
	q.Set("notice", "0")
	h := provider.QqHeaders()
	h["Referer"] = provider.QQWebBase + "/n/ryqq/songDetail/" + songmid
	body, err := provider.HttpGet(cfg, provider.QQSingleSong+"?"+q.Encode(), h, provider.ProviderCookie(cfg, "qq"))
	if err != nil {
		return nil
	}
	var raw map[string]interface{}
	if json.Unmarshal(body, &raw) != nil {
		return nil
	}
	rows, ok := raw["data"].([]interface{})
	if !ok {
		if m, ok := raw["data"].(map[string]interface{}); ok {
			if l, ok := m["list"].([]interface{}); ok {
				rows = l
			} else if l, ok := m["track_list"].([]interface{}); ok {
				rows = l
			}
		}
	}
	if len(rows) == 0 {
		return nil
	}
	t, _ := rows[0].(map[string]interface{})
	album, _ := t["album"].(map[string]interface{})
	singer := map[string]interface{}{}
	if list, ok := t["singer"].([]interface{}); ok && len(list) > 0 {
		singer, _ = list[0].(map[string]interface{})
	}
	return map[string]interface{}{
		"album_mid": core.Str(album["mid"]), "album_name": core.Str(album["name"]),
		"singer_name": core.Str(singer["name"]), "singer_mid": core.Str(singer["mid"]),
		"duration": core.NumOr(t["interval"], 0),
	}
}

func qqAlbumListBySinger(cfg Obj, singerMid string, limit int) []AlbumItem {
	if singerMid == "" {
		return nil
	}
	var out []AlbumItem
	seen := map[string]bool{}
	begin := 0
	for page := 0; page < 3; page++ {
		num := limit
		if num < 100 {
			num = 100
		}
		payload := map[string]interface{}{
			"comm": map[string]interface{}{"ct": 24, "cv": 0, "uin": provider.QqLoginUin(cfg)},
			"req_0": map[string]interface{}{
				"module": "music.musichallAlbum.AlbumListServer",
				"method": "GetAlbumList",
				"param":  map[string]interface{}{"singerMid": singerMid, "begin": begin, "num": num},
			},
		}
		b, _ := json.Marshal(payload)
		body, err := provider.PostJSON(cfg, provider.QQMusicu, b, provider.QqHeaders(), provider.ProviderCookie(cfg, "qq"))
		if err != nil {
			break
		}
		var res struct {
			Req0 struct {
				Data struct {
					AlbumList []struct {
						AlbumMid    string `json:"albumMid"`
						MID         string `json:"mid"`
						AlbumName   string `json:"albumName"`
						Name        string `json:"name"`
						SingerName  string `json:"singerName"`
						TotalNum    int    `json:"totalNum"`
						PublishDate string `json:"publishDate"`
						PublicTime  string `json:"publicTime"`
					} `json:"albumList"`
					List  []json.RawMessage `json:"list"`
					Total int               `json:"total"`
				} `json:"data"`
			} `json:"req_0"`
		}
		if json.Unmarshal(body, &res) != nil {
			break
		}
		items := res.Req0.Data.AlbumList
		fresh := 0
		for _, a := range items {
			mid := a.AlbumMid
			if mid == "" {
				mid = a.MID
			}
			if mid == "" || seen[mid] {
				continue
			}
			seen[mid] = true
			fresh++
			pub := a.PublishDate
			if pub == "" {
				pub = a.PublicTime
			}
			name := strings.TrimSpace(a.AlbumName)
			if name == "" {
				name = strings.TrimSpace(a.Name)
			}
			out = append(out, AlbumItem{Source: "QQ音乐", ID: mid, Name: name,
				Artist: strings.TrimSpace(a.SingerName), Size: a.TotalNum, Year: atoi4(pub)})
		}
		total := res.Req0.Data.Total
		if fresh == 0 || len(out) >= limit || (total > 0 && len(out) >= total) {
			break
		}
		begin += len(items)
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func qqArtistAlbums(cfg Obj, artist string, limit int) []AlbumItem {
	if artist == "" {
		return nil
	}
	ck := strings.ToLower(strings.TrimSpace(artist))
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
	max := limit
	if max <= 0 {
		max = 120
	}
	if max < 120 {
		max = 120
	}
	for _, c := range provider.QqSmartboxItems(cfg, artist, 3) {
		// smartbox 是按歌名搜的，同名歌/翻唱会返回别的歌手；不核对歌手就把
		// 别人的专辑列表写进这个艺人的缓存，后续 15 分钟都会串。
		if strings.TrimSpace(c.Artist) != "" && core.PSim(artist, c.Artist) < 0.5 {
			continue
		}
		det := qqSongDetail(cfg, c.ID)
		if det == nil {
			continue
		}
		sm := core.Str(det["singer_mid"])
		if sm == "" {
			continue
		}
		albums := qqAlbumListBySinger(cfg, sm, max)
		if len(albums) > 0 {
			qqArtistCacheMu.Lock()
			if len(qqArtistCache) > 100 {
				qqArtistCache = map[string]qqArtistHit{}
			}
			qqArtistCache[ck] = qqArtistHit{at: time.Now(), items: albums}
			qqArtistCacheMu.Unlock()
			if limit > 0 && len(albums) > limit {
				albums = albums[:limit]
			}
			return albums
		}
	}
	return nil
}

func qqAlbumSearch(cfg Obj, key string, limit int) []AlbumItem {
	if limit <= 0 {
		limit = 8
	}
	var out []AlbumItem
	seen := map[string]bool{}
	body, err := provider.HttpGet(cfg, provider.QQSmartbox+"?"+provider.QqBaseQuery(cfg, key).Encode(), provider.QqHeaders(),
		provider.ProviderCookie(cfg, "qq"))
	if err == nil {
		var res struct {
			Data struct {
				Album struct {
					Itemlist []struct {
						Mid    string `json:"mid"`
						ID     string `json:"id"`
						Name   string `json:"name"`
						Singer string `json:"singer"`
					} `json:"itemlist"`
				} `json:"album"`
			} `json:"data"`
		}
		if json.Unmarshal(body, &res) == nil {
			for i, it := range res.Data.Album.Itemlist {
				if i >= limit {
					break
				}
				mid := it.Mid
				if mid == "" {
					mid = it.ID
				}
				if mid == "" || seen[mid] {
					continue
				}
				seen[mid] = true
				out = append(out, AlbumItem{Source: "QQ音乐", ID: mid, Name: it.Name,
					Artist: it.Singer})
			}
		}
	}
	if len(out) >= 3 {
		return out
	}
	n := limit
	if n > 6 {
		n = 6
	}
	if n < 3 {
		n = 3
	}
	for _, c := range provider.QqSmartboxItems(cfg, key, n) {
		det := qqSongDetail(cfg, c.ID)
		if det == nil {
			continue
		}
		mid := core.Str(det["album_mid"])
		if mid == "" || seen[mid] {
			continue
		}
		seen[mid] = true
		out = append(out, AlbumItem{Source: "QQ音乐", ID: mid, Name: core.Str(det["album_name"]),
			Artist: core.Str(det["singer_name"])})
		if len(out) >= limit {
			break
		}
	}
	return out
}

// ---------- 曲目表重合度 ----------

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

// ---------- QQ 歌手专辑列表 ----------

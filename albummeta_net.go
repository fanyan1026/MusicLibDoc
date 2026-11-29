package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// albumSearch 等价 albummeta.album_search：网易云 type=10，查询词 3 档递进，结果缓存 10 分钟。
func albumSearch(cfg Obj, artist, albumHint string, limit int) []AlbumItem {
	if limit <= 0 {
		limit = 8
	}
	ck := fmt.Sprintf("%s\x00%s\x00%d", strings.TrimSpace(artist), strings.TrimSpace(albumHint), limit)
	albumSearchCacheMu.Lock()
	if hit, ok := albumSearchCache[ck]; ok && time.Since(hit.at) < 10*time.Minute {
		albumSearchCacheMu.Unlock()
		return hit.items
	}
	albumSearchCacheMu.Unlock()

	h := cleanAlbumName(albumHint)
	var queries []string
	for _, q := range []string{
		strings.TrimSpace(h + " " + artist), strings.TrimSpace(h),
		strings.TrimSpace(numeralToDigits(h)), strings.TrimSpace(artist),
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
	albumSearchCacheMu.Lock()
	if len(albumSearchCache) > 300 {
		albumSearchCache = map[string]albumSearchHit{}
	}
	albumSearchCache[ck] = albumSearchHit{at: time.Now(), items: out}
	albumSearchCacheMu.Unlock()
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
		body, err := getFirstOK(cfg, neteaseURLs(path+"?"+v.Encode()), neteaseHeaders(),
			providerCookie(cfg, "netease"))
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
	return albumSearch(cfg, artist, "", limit)
}

// ---------- 详情 ----------

// 专辑详情缓存：成功缓存 12 小时，失败缓存 10 分钟（平台风控/网络抖动过去后能自动重试，
// 曲库有 1400+ 张专辑时也不会每次点开都打一次平台接口）。
type detailCacheEnt struct {
	detail *AlbumDetail
	at     time.Time
}

var (
	detailMu    sync.Mutex
	detailCache = map[string]*detailCacheEnt{}
)

const detailOKTTL = 12 * time.Hour
const detailBadTTL = 10 * time.Minute

func albumDetailNetease(cfg Obj, albumID string) *AlbumDetail {
	if albumID == "" {
		return nil
	}
	detailMu.Lock()
	if e := detailCache[albumID]; e != nil {
		ttl := detailOKTTL
		if e.detail == nil {
			ttl = detailBadTTL
		}
		if time.Since(e.at) < ttl {
			d := e.detail
			detailMu.Unlock()
			return d
		}
	}
	detailMu.Unlock()
	d := albumDetailNeteaseFetch(cfg, albumID)
	detailMu.Lock()
	detailCache[albumID] = &detailCacheEnt{detail: d, at: time.Now()}
	if len(detailCache) > 2048 {
		for k, v := range detailCache {
			ttl := detailOKTTL
			if v.detail == nil {
				ttl = detailBadTTL
			}
			if time.Since(v.at) > ttl {
				delete(detailCache, k)
			}
		}
	}
	detailMu.Unlock()
	return d
}

func albumDetailNeteaseFetch(cfg Obj, albumID string) *AlbumDetail {
	var body []byte
	var err error
	found := false
	// 平台现在对 /api/album/{id} 做风控（返回 code=-462「请绑定手机」），
	// /api/v1/album/{id} 仍是同一份数据且匿名可用，所以按「三档路径 × 三个 CDN」依次试。
	urls := append(neteaseURLs("/api/album/"+albumID), neteaseURLs("/api/v1/album/"+albumID)...)
	urls = append(urls, neteaseURLs("/api/v2/album/"+albumID)...)
	for _, u := range urls {
		body, err = httpGet(cfg, u, neteaseHeaders(), providerCookie(cfg, "netease"))
		if err != nil {
			continue
		}
		var probe map[string]interface{}
		if json.Unmarshal(body, &probe) != nil {
			continue
		}
		if code := numOr(probe["code"], 0); code != 0 && code != 200 {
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
		logf("WARN", "专辑详情抓取失败（网易云 id="+albumID+"）：已尝试全部入口")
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
		dur := numOr(m["duration"], 0)
		if dur > 1000 {
			dur = dur / 1000.0
		}
		name := strings.TrimSpace(str(m["name"]))
		songs = append(songs, name)
		meta = append(meta, SongMeta{ID: str(m["id"]), Name: name, Duration: roundN(dur, 2)})
	}
	name, artist, year := "", "", 0
	albSize := len(songs)
	if al != nil {
		name = strings.TrimSpace(str(al["name"]))
		if a, ok := al["artist"].(map[string]interface{}); ok {
			artist = strings.TrimSpace(str(a["name"]))
		}
		if pt := numOr(al["publishTime"], 0); pt > 0 {
			year = time.Unix(int64(pt)/1000, 0).Year()
		}
		if n := int(numOr(al["size"], 0)); n > 0 || albSize == 0 {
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
	q := url.Values{}
	q.Set("albummid", albumMid)
	q.Set("format", "json")
	q.Set("g_tk", "5381")
	q.Set("platform", "yqq")
	q.Set("needNewCode", "0")
	q.Set("uin", qqLoginUin(cfg))
	q.Set("loginUin", qqLoginUin(cfg))
	q.Set("hostUin", "0")
	q.Set("inCharset", "utf8")
	q.Set("outCharset", "utf-8")
	q.Set("notice", "0")
	if body, err := httpGet(cfg, "https://c.y.qq.com/v8/fcg-bin/fcg_v8_album_info_cp.fcg?"+q.Encode(),
		qqHeaders(), providerCookie(cfg, "qq")); err == nil {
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
						name := strings.TrimSpace(str(m["songname"]))
						if name == "" {
							name = strings.TrimSpace(str(m["title"]))
						}
						if name == "" {
							name = strings.TrimSpace(str(m["name"]))
						}
						if name == "" {
							continue
						}
						songs = append(songs, name)
						meta = append(meta, SongMeta{ID: str(m["songmid"]), Name: name,
							Duration: roundN(numOr(m["interval"], 0), 2)})
						if cd := str(m["belongCD"]); cd != "" {
							discs[cd] = true
						}
					}
				}
				name := strings.TrimSpace(str(d["name"]))
				if name != "" || len(songs) > 0 {
					pub := str(d["aDate"])
					if pub == "" {
						pub = str(d["public_time"])
					}
					size := int(numOr(d["total"], 0))
					if size == 0 {
						size = len(songs)
					}
					nd := len(discs)
					if nd == 0 {
						nd = 1
					}
					return &AlbumDetail{Name: name, Artist: strings.TrimSpace(str(d["singername"])),
						Year: atoi4(pub), Size: size, Songs: songs, SongsMeta: meta, Discs: nd}
				}
			}
		}
	}
	payload := map[string]interface{}{
		"comm": map[string]interface{}{"ct": 24, "cv": 0, "uin": qqLoginUin(cfg)},
		"req_0": map[string]interface{}{
			"module": "music.musichallAlbum.AlbumInfoServer",
			"method": "GetAlbumDetail",
			"param":  map[string]interface{}{"albumID": 0, "albumMid": albumMid},
		},
	}
	b, _ := json.Marshal(payload)
	body, err := postJSON(cfg, qqMusicu, b, qqHeaders(), providerCookie(cfg, "qq"))
	if err != nil {
		return nil
	}
	var res struct {
		Req0 struct {
			Data struct {
				BasicInfo struct {
					AlbumName   string `json:"albumName"`
					PublishDate string `json:"publishDate"`
				} `json:"basicInfo"`
				SongList []struct {
					Name string `json:"name"`
					MID  string `json:"mid"`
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
		meta = append(meta, SongMeta{ID: s.MID, Name: name})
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
	q.Set("uin", qqLoginUin(cfg))
	q.Set("loginUin", qqLoginUin(cfg))
	q.Set("hostUin", "0")
	q.Set("inCharset", "utf8")
	q.Set("outCharset", "utf-8")
	q.Set("notice", "0")
	h := qqHeaders()
	h["Referer"] = "https://y.qq.com/n/ryqq/songDetail/" + songmid
	body, err := httpGet(cfg, qqSingleSong+"?"+q.Encode(), h, providerCookie(cfg, "qq"))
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
		"album_mid": str(album["mid"]), "album_name": str(album["name"]),
		"singer_name": str(singer["name"]), "singer_mid": str(singer["mid"]),
		"duration": numOr(t["interval"], 0),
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
			"comm": map[string]interface{}{"ct": 24, "cv": 0, "uin": qqLoginUin(cfg)},
			"req_0": map[string]interface{}{
				"module": "music.musichallAlbum.AlbumListServer",
				"method": "GetAlbumList",
				"param":  map[string]interface{}{"singerMid": singerMid, "begin": begin, "num": num},
			},
		}
		b, _ := json.Marshal(payload)
		body, err := postJSON(cfg, qqMusicu, b, qqHeaders(), providerCookie(cfg, "qq"))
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
	if hit, ok := qqArtistCache[ck]; ok && time.Since(hit.at) < 15*time.Minute {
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
	for _, c := range qqSmartboxItems(cfg, artist, 3) {
		det := qqSongDetail(cfg, c.ID)
		if det == nil {
			continue
		}
		sm := str(det["singer_mid"])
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
	body, err := httpGet(cfg, qqSmartbox+"?"+qqBaseQuery(cfg, key).Encode(), qqHeaders(),
		providerCookie(cfg, "qq"))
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
	for _, c := range qqSmartboxItems(cfg, key, n) {
		det := qqSongDetail(cfg, c.ID)
		if det == nil {
			continue
		}
		mid := str(det["album_mid"])
		if mid == "" || seen[mid] {
			continue
		}
		seen[mid] = true
		out = append(out, AlbumItem{Source: "QQ音乐", ID: mid, Name: str(det["album_name"]),
			Artist: str(det["singer_name"])})
		if len(out) >= limit {
			break
		}
	}
	return out
}

// ---------- 曲目表重合度 ----------

func detailCached(cfg Obj, source, albumID string) *AlbumDetail {
	ck := source + "\x00" + albumID
	albumDetailCacheMu.Lock()
	if hit, ok := albumDetailCache[ck]; ok {
		// 与 detailCache 的策略保持一致：成功 12 小时，失败 10 分钟。
		// 之前这里一律 10 分钟，和上面注释矛盾，大曲库会周期性重新打平台接口。
		ttl := detailOKTTL
		if hit.det == nil {
			ttl = detailBadTTL
		}
		if time.Since(hit.at) < ttl {
			albumDetailCacheMu.Unlock()
			return hit.det
		}
	}
	albumDetailCacheMu.Unlock()
	det := albumDetailFor(cfg, source, albumID)
	albumDetailCacheMu.Lock()
	if len(albumDetailCache) > 200 {
		albumDetailCache = map[string]albumDetailHit{}
	}
	albumDetailCache[ck] = albumDetailHit{at: time.Now(), det: det}
	albumDetailCacheMu.Unlock()
	return det
}

// ---------- QQ 歌手专辑列表 ----------

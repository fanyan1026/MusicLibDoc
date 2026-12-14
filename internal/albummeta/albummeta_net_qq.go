package albummeta

// QQ 音乐专辑侧接口：详情解析、单曲详情、歌手专辑列表与搜索。
import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
)

func qqAlbumDetail(cfg Obj, albumMid string) *AlbumDetail {
	if albumMid == "" {
		return nil
	}
	// 老接口与 musicu 各 2 次重试，单张最坏能拖到半分钟；给两条路径一个总预算，
	// 到点即收手，避免串行 8 张候选把一次核对拖成几分钟。
	ctx, cancel := context.WithTimeout(provider.Ctx(cfg), provider.AlbumNetTimeout)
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

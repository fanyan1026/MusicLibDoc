package provider

// 网易云：检索、多入口、歌词与译文合并、Cookie 体检。
import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/naming"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func NeteaseHeaders() map[string]string {
	return map[string]string{
		"Referer": NeteaseWebBase + "/",
		"Origin":  NeteaseWebBase,
	}
}
func NeteaseURLs(path string) []string {
	var out []string
	for _, h := range NeteaseHosts {
		out = append(out, h+path)
	}
	return out
}

// parseNeteaseSongsCode 解析搜索响应并校验业务 code：HTTP 200 但 code=-460
// （风控/需要登录）绝不能折算成「平台没有结果」，否则批量补词会静默跳过。
func parseNeteaseSongsCode(body []byte) ([]map[string]interface{}, int, error) {
	var res struct {
		Code   int `json:"code"`
		Result struct {
			Songs []map[string]interface{} `json:"songs"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, 0, err
	}
	if res.Code != 0 && res.Code != 200 {
		return nil, res.Code, fmt.Errorf("网易云搜索返回 code=%d", res.Code)
	}
	return res.Result.Songs, res.Code, nil
}

// parseNeteaseSongs 保留兼容签名：解析失败或业务码非成功都返回 nil。
func parseNeteaseSongs(body []byte) []map[string]interface{} {
	songs, _, err := parseNeteaseSongsCode(body)
	if err != nil {
		return nil
	}
	return songs
}

func neteaseQuery(cfg Obj, q string, n int) []map[string]interface{} {
	v := url.Values{}
	v.Set("s", q)
	v.Set("type", "1")
	v.Set("offset", "0")
	v.Set("limit", strconv.Itoa(n))
	v.Set("total", "true")
	var lastErr error
	body, err := GetFirstOK(cfg, NeteaseURLs("/api/search/get/web?"+v.Encode()), NeteaseHeaders(),
		ProviderCookie(cfg, "netease"))
	if err == nil {
		songs, _, perr := parseNeteaseSongsCode(body)
		if perr == nil && len(songs) > 0 {
			return songs
		}
		lastErr = perr
	} else {
		lastErr = err
	}
	body2, err2 := GetFirstOK(cfg, NeteaseURLs("/api/cloudsearch/pc?"+v.Encode()), NeteaseHeaders(),
		ProviderCookie(cfg, "netease"))
	if err2 != nil {
		lastErr = err2
	} else {
		songs, _, perr := parseNeteaseSongsCode(body2)
		if perr == nil {
			return songs
		}
		lastErr = perr
	}
	if lastErr != nil {
		diagErr(cfg, "netease", lastErr)
	}
	return nil
}
func SearchNetease(cfg Obj, track Obj, limit int) []Candidate {
	if !ProviderOn(cfg, "netease") {
		return nil
	}
	n := limit
	if n < 8 {
		n = 8
	}
	var songs []map[string]interface{}
	seen := map[string]bool{}
	for i, tv := range core.TitleVariants(track) {
		if i > 0 {
			time.Sleep(150 * time.Millisecond)
		}
		q := strings.TrimSpace(tv + " " + core.Str(track["artist"]))
		for _, s := range neteaseQuery(cfg, q, n) {
			sid := core.Str(s["id"])
			if sid != "" && !seen[sid] {
				seen[sid] = true
				songs = append(songs, s)
			}
		}
		if len(songs) >= n {
			break
		}
	}
	var out []Candidate
	for i, s := range songs {
		if i >= n {
			break
		}
		dur := core.NumOr(s["duration"], 0)
		if dur == 0 {
			dur = core.NumOr(s["dt"], 0)
		}
		var artists []string
		if list, ok := s["artists"].([]interface{}); ok {
			for _, a := range list {
				if m, ok := a.(map[string]interface{}); ok {
					artists = append(artists, core.Str(m["name"]))
				}
			}
		} else if list, ok := s["ar"].([]interface{}); ok {
			for _, a := range list {
				if m, ok := a.(map[string]interface{}); ok {
					artists = append(artists, core.Str(m["name"]))
				}
			}
		}
		album := ""
		if m, ok := s["album"].(map[string]interface{}); ok {
			album = core.Str(m["name"])
		} else if m, ok := s["al"].(map[string]interface{}); ok {
			album = core.Str(m["name"])
		}
		out = append(out, Candidate{Source: LabelNetease, ID: core.Str(s["id"]), Title: core.Str(s["name"]),
			Artist: strings.Join(artists, "/"), Album: album, Duration: dur / 1000.0, HasSync: true})
	}
	return out
}

var tsPrefixRe = regexp.MustCompile(`^(?:\[\d+:\d+(?:\.\d+)?\])+`)
var tsAnyRe = regexp.MustCompile(`\[(\d+):(\d+(?:\.\d+)?)\]`)

// tsNormalKey 把 LRC 时间戳规范化为统一精度的 key，避免网易云/QQ 的毫秒精度不一致
// （[00:01] vs [00:01.00] vs [00:01.000]）导致翻译行与原歌词无法对位。
// 返回总秒数的 3 位小数表示，如 "1.000"。
func tsNormalKey(mins, secs string) string {
	m, errM := strconv.Atoi(mins)
	s, errS := strconv.ParseFloat(secs, 64)
	if errM != nil {
		m = 0
	}
	if errS != nil {
		s = 0
	}
	return fmt.Sprintf("%.3f", float64(m)*60.0+s)
}

// mergeTranslation 把翻译行按时间戳插到原歌词对应行之后。
// 原歌词和翻译歌词的时间戳精度可能不一致（QQ trans 常省略毫秒，网易云 tlyric 带两位小数），
// 现已统一规范化为总秒数 key，不再要求字符串完全相等。
func MergeTranslation(lyric, trans string) string {
	out, _ := MergeTranslationCount(lyric, trans)
	return out
}

// MergeTranslationCount 与 MergeTranslation 相同，但额外返回实际插入的译文行数。
// 上层只有在 inserted > 0 时才把曲目标记为 lrc_trans，不能仅看译文接口是否非空。
func MergeTranslationCount(lyric, trans string) (string, int) {
	if trans == "" || lyric == "" {
		return lyric, 0
	}
	idx := map[string]int{}
	lines := strings.Split(lyric, "\n")
	for i, ln := range lines {
		head := tsPrefixRe.FindString(strings.TrimSpace(ln))
		if head == "" {
			continue
		}
		for _, m := range tsAnyRe.FindAllStringSubmatch(head, -1) {
			key := tsNormalKey(m[1], m[2])
			if _, ok := idx[key]; !ok {
				// 同时间戳多行（原文+译文共用时间轴等）时，译文应插在第一行之后。
				idx[key] = i
			}
		}
	}
	inserts := map[int][]string{}
	inserted := 0
	for _, ln := range strings.Split(trans, "\n") {
		trimmed := strings.TrimSpace(ln)
		head := tsPrefixRe.FindString(trimmed)
		if head == "" {
			continue
		}
		body := strings.TrimSpace(trimmed[len(head):])
		if body == "" {
			continue
		}
		seenLine := map[int]bool{}
		for _, m := range tsAnyRe.FindAllStringSubmatch(head, -1) {
			i, ok := idx[tsNormalKey(m[1], m[2])]
			if !ok || seenLine[i] {
				continue
			}
			seenLine[i] = true
			inserts[i] = append(inserts[i], body)
			inserted++
		}
	}
	if inserted == 0 {
		return lyric, 0
	}
	out := make([]string, 0, len(lines)+inserted)
	for i, ln := range lines {
		out = append(out, ln)
		out = append(out, inserts[i]...)
	}
	return strings.Join(out, "\n"), inserted
}

// neteaseLyricEx 与 neteaseLyric 相同，但把「网络/风控失败」和「平台确实没有
// 歌词」分开：前者返回 error，调用方可以标成可重试的失败而不是当成无歌词。
func neteaseLyricEx(cfg Obj, songID string) (string, error) {
	text, _, err := neteaseLyricTransEx(cfg, songID)
	return text, err
}

// neteaseLyricTransEx 在返回正文的同时说明「这份正文有没有合入平台译文」：
// tlyric 命中就是官方双语歌词，比按字形猜语种可靠。
func neteaseLyricTransEx(cfg Obj, songID string) (string, bool, error) {
	var lastErr error
	for _, level := range []string{"1", "3"} {
		v := url.Values{}
		v.Set("id", songID)
		v.Set("lv", level)
		v.Set("kv", "0")
		v.Set("tv", "-1")
		body, err := GetFirstOK(cfg, NeteaseURLs("/api/song/lyric?"+v.Encode()), NeteaseHeaders(),
			ProviderCookie(cfg, "netease"))
		if err != nil {
			lastErr = err
			continue
		}
		var res struct {
			Code int `json:"code"`
			Lrc  struct {
				Lyric string `json:"lyric"`
			} `json:"lrc"`
			Tlyric struct {
				Lyric string `json:"lyric"`
			} `json:"tlyric"`
		}
		if json.Unmarshal(body, &res) != nil {
			lastErr = errors.New("网易云歌词响应解析失败")
			continue
		}
		if res.Code != 0 && res.Code != 200 {
			// HTTP 200 + code=-460（风控/需绑定手机）必须作为可重试错误，
			// 否则 lrc.lyric 为空会被上层当成「平台确实没有歌词」。
			lastErr = fmt.Errorf("网易云歌词返回 code=%d", res.Code)
			continue
		}
		lyric := strings.TrimSpace(res.Lrc.Lyric)
		if lyric != "" {
			merged, inserted := MergeTranslationCount(lyric, res.Tlyric.Lyric)
			return merged, inserted > 0, nil
		}
	}
	if lastErr != nil {
		diagErr(cfg, "netease", lastErr)
	}
	return "", false, lastErr
}

// 匿名访问 /api/nuser/account/get 也返回 code=200，但 account/profile 为 null；
// 只有带上有效 MUSIC_U 才会返回账号资料，因此用它区分「有效」和「失效」。
func NeteaseCookieHealth(cfg Obj, cookie string) CookieHealth {
	ck := strings.TrimSpace(cookie)
	if ck == "" {
		return CookieHealth{State: "unset", Code: "cookie_unset", Message: "尚未填写，填写后可检测登录态"}
	}
	body, err := GetFirstOK(cfg, NeteaseURLs("/api/nuser/account/get"), NeteaseHeaders(), ck)
	if err != nil {
		return CookieHealth{State: "warn", Code: "cookie_probe_failed", Params: Obj{"detail": err.Error()},
			Message: "检测请求失败：" + err.Error()}
	}
	var res struct {
		Code    int `json:"code"`
		Account *struct {
			ID json.Number `json:"id"`
		} `json:"account"`
		Profile *struct {
			Nickname string `json:"nickname"`
		} `json:"profile"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return CookieHealth{State: "warn", Code: "cookie_bad_response", Message: "平台返回格式无法识别"}
	}
	if res.Code != 200 {
		return CookieHealth{State: "warn", Code: "cookie_platform_code", Params: Obj{"code": res.Code},
			Message: fmt.Sprintf("平台返回 code=%d", res.Code)}
	}
	if res.Account == nil {
		return CookieHealth{State: "bad", Code: "cookie_invalid", Message: "Cookie 未登录或已失效"}
	}
	id := strings.TrimSpace(res.Account.ID.String())
	if id == "" || id == "0" {
		return CookieHealth{State: "bad", Code: "cookie_invalid", Message: "Cookie 未登录或已失效"}
	}
	if res.Profile != nil && strings.TrimSpace(res.Profile.Nickname) != "" {
		name := strings.TrimSpace(res.Profile.Nickname)
		return CookieHealth{State: "ok", Code: "cookie_ok_nick", Params: Obj{"name": name, "id": id},
			Message: "登录有效：" + name + "（ID " + id + "）"}
	}
	return CookieHealth{State: "ok", Code: "cookie_ok_id", Params: Obj{"id": id},
		Message: "登录有效（ID " + id + "）"}
}

// neteaseSource 保持网易云的检索与取正文能力：检索入口本身已按配置开关早退，
// 这里再声明一次开关，让 SearchAll 在平台关闭时连调用都不发生。
var neteaseSource = &Source{
	Name:         "netease",
	Label:        LabelNetease,
	Aliases:      []string{"网易云音乐", "music.163.com"},
	CookieKey:    "netease",
	CookieHint:   "MUSIC_U=...; __csrf=...; os=pc",
	Priority:     2,    // 歌词候选权重：LRCLIB 6 > 网易云 2 > QQ 1（与老版打分表一致）
	PrimaryAlbum: true, // 曲库专辑元数据以网易云为主源
	On:           func(cfg Obj) bool { return ProviderOn(cfg, "netease") },
	Search:       SearchNetease,
	Lyric:        neteaseLyricEx,
	LyricTrans:   neteaseLyricTransEx,
	Cover:        neteaseCoverURL,
	Health:       NeteaseCookieHealth,

	AlbumSearch: NeteaseAlbumSearch,
	AlbumDetail: NeteaseAlbumDetail,
	// ArtistAlbums 留空：网易云没有「按歌手 mid 取专辑列表」的专用接口，
	// 歌手专辑靠 AlbumSearch 的通用检索（albumSearchArtist）。
}

func neteaseCoverURL(cfg Obj, albumID string) string {
	for _, u := range NeteaseURLs("/api/v1/album/" + albumID) {
		body, err := HttpGet(cfg, u, NeteaseHeaders(), ProviderCookie(cfg, "netease"))
		if err != nil {
			continue
		}
		var raw map[string]interface{}
		if json.Unmarshal(body, &raw) != nil {
			continue
		}
		if al, _ := raw["album"].(map[string]interface{}); al != nil {
			if s := strings.TrimSpace(core.Str(al["picUrl"])); s != "" {
				return normalizeImgURL(s)
			}
		}
	}
	return ""
}

type neteaseArtist struct {
	ID        int      `json:"id"`
	Name      string   `json:"name"`
	Alias     []string `json:"alias"`
	Alia      []string `json:"alia"`
	AlbumSize int      `json:"albumSize"`
}

type neteaseArtistSearch struct {
	Result struct {
		Artists []neteaseArtist `json:"artists"`
	} `json:"result"`
}

// neteaseArtistLookup 必须由调用方透传 ctx（任务取消/请求超时），
// 这样「取消任务」能立刻中断在途的网易云请求。
func NeteaseArtistLookupCtx(ctx context.Context, cfg Obj, name string) (*neteaseArtist, error) {
	return neteaseArtistLookupCtx(ctx, cfg, name)
}

func neteaseArtistLookupCtx(ctx context.Context, cfg Obj, name string) (*neteaseArtist, error) {
	q := url.QueryEscape(name)
	href := NeteaseWebBase + "/api/search/get/web?csrf_token=&s=" + q + "&type=100&offset=0&total=true&limit=5"
	cookie := ""
	if c, ok := cfg["cookies"].(Obj); ok {
		cookie = core.Str(c["netease"])
	}
	body, err := HttpGetCtx(ctx, cfg, href, map[string]string{
		"Referer": NeteaseWebBase + "/",
		"Origin":  NeteaseWebBase,
	}, cookie)
	if err != nil {
		return nil, err
	}
	var res neteaseArtistSearch
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, err
	}
	target := ArtistNormKeySafe(name)
	best := -1
	bestScore := 99
	for i, a := range res.Result.Artists {
		score := 99
		if ArtistNormKeySafe(a.Name) == target {
			score = 0
		} else {
			for _, alias := range append(append([]string{}, a.Alias...), a.Alia...) {
				if ArtistNormKeySafe(alias) == target {
					score = 1
					break
				}
			}
		}
		if score < bestScore || (score == bestScore && best >= 0 && a.AlbumSize > res.Result.Artists[best].AlbumSize) {
			best, bestScore = i, score
		}
	}
	if best < 0 {
		return nil, nil
	}
	return &res.Result.Artists[best], nil
}

// ---------- 专辑级：检索与详情 ----------

// NeteaseAlbumSearch 是网易云的「按歌手 + 专辑线索」检索：查询词 3 档递减，
// 命中即停（老版 album_search 的口径）——专辑名剥年份/码率噪音后再拼歌手，
// 其次只用语料名、数字转阿拉伯形式、最后只用歌手名。缓存不在这里，由 albummeta
// 统一按「平台 + 歌手 + 线索 + limit」缓存 10 分钟。
func NeteaseAlbumSearch(cfg Obj, artist, albumHint string, limit int) []core.AlbumItem {
	if limit <= 0 {
		limit = 8
	}
	h := naming.CleanAlbumName(albumHint)
	var queries []string
	for _, q := range []string{
		strings.TrimSpace(h + " " + artist), strings.TrimSpace(h),
		strings.TrimSpace(naming.NumeralToDigits(h)), strings.TrimSpace(artist),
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
	if len(queries) > 3 {
		queries = queries[:3]
	}
	for _, q := range queries {
		if items := NeteaseAlbumQuery(cfg, q, limit); len(items) > 0 {
			return items
		}
	}
	return nil
}

// NeteaseAlbumQuery 按关键词搜专辑（type=10），两档接口依次试。调用方负责查询词
// 归一与结果缓存（albummeta 的 AlbumSearch 做这两件事），这里只发请求、解析。
func NeteaseAlbumQuery(cfg Obj, q string, limit int) []core.AlbumItem {
	for _, path := range []string{"/api/search/get/web", "/api/cloudsearch/pc"} {
		v := url.Values{}
		v.Set("s", q)
		v.Set("type", "10")
		v.Set("offset", "0")
		v.Set("limit", strconv.Itoa(limit))
		v.Set("total", "true")
		body, err := GetFirstOK(cfg, NeteaseURLs(path+"?"+v.Encode()), NeteaseHeaders(),
			ProviderCookie(cfg, "netease"))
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
		var items []core.AlbumItem
		for i, a := range res.Result.Albums {
			if i >= limit {
				break
			}
			year := 0
			if a.PublishTime > 0 {
				year = time.Unix(a.PublishTime/1000, 0).Year()
			}
			items = append(items, core.AlbumItem{Source: LabelNetease, ID: a.ID.String(),
				Name: strings.TrimSpace(a.Name), Artist: strings.TrimSpace(a.Artist.Name),
				Size: a.Size, Year: year})
		}
		if len(items) > 0 {
			return items
		}
	}
	return nil
}

// NeteaseAlbumDetail 按专辑 id 取详情，不带缓存（同一张专辑的 12 小时成功缓存 /
// 10 分钟失败缓存由 albummeta 统管，跨平台共用一套策略）。
// 只做两件事：拿到一份「至少有一首曲目」的响应体，然后解析。
func NeteaseAlbumDetail(cfg Obj, albumID string) *core.AlbumDetail {
	if strings.TrimSpace(albumID) == "" {
		return nil
	}
	body, ok := neteaseAlbumDetailBody(cfg, albumID)
	if !ok {
		return nil
	}
	return parseNeteaseAlbumDetail(body)
}

// neteaseAlbumDetailBody 依次试 9 个入口（三档路径 × 三个 CDN），返回第一个
// 「有曲目」的响应体；任务取消或全部失败返回 ok=false。
func neteaseAlbumDetailBody(cfg Obj, albumID string) ([]byte, bool) {
	// 平台现在对 /api/album/{id} 做风控（返回 code=-462「请绑定手机」），
	// /api/v1/album/{id} 仍是同一份数据且匿名可用，所以按「三档路径 × 三个 CDN」依次试。
	urls := append(NeteaseURLs("/api/album/"+albumID), NeteaseURLs("/api/v1/album/"+albumID)...)
	urls = append(urls, NeteaseURLs("/api/v2/album/"+albumID)...)
	// 9 个入口 × 每次最多 2 次重试 × 8 秒，最坏能拖十几分钟；给单张专辑一个总预算，
	// 到点立刻收手，剩下的入口交给下一次请求（失败缓存 10 分钟后再试）。
	ctx, cancel := context.WithTimeout(Ctx(cfg), AlbumNetTimeout)
	defer cancel()
	for _, u := range urls {
		if ctx.Err() != nil {
			break
		}
		body, err := HttpGetCtx(ctx, cfg, u, NeteaseHeaders(), ProviderCookie(cfg, "netease"))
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
			return body, true
		}
		if al, _ := probe["album"].(map[string]interface{}); al != nil {
			if ss, _ := al["songs"].([]interface{}); len(ss) > 0 {
				return body, true
			}
		}
	}
	// 任务被取消不是「9 个入口都失败」，不打 WARN，也不走失败缓存。
	if ctx.Err() == nil {
		store.Logf("WARN", "Failed to fetch album details (NetEase id="+albumID+"); all endpoints tried")
	}
	return nil, false
}

// parseNeteaseAlbumDetail 把详情响应解析成统一结构：曲目名列表 + 元信息，
// 时长超过 1000 视为毫秒，专辑曲目数以平台 size 为准（取不到才退回已解析条数）。
func parseNeteaseAlbumDetail(body []byte) *core.AlbumDetail {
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
	var meta []core.SongMeta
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
		meta = append(meta, core.SongMeta{ID: core.Str(m["id"]), Name: name, Duration: core.RoundN(dur, 2)})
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
	return &core.AlbumDetail{Name: name, Artist: artist, Year: year, Size: albSize,
		Songs: songs, SongsMeta: meta}
}

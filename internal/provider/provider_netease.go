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

	"github.com/fanyan1026/MusicLibDoc/internal/core"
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
func parseNeteaseSongs(body []byte) []map[string]interface{} {
	var res struct {
		Code   int `json:"code"`
		Result struct {
			Songs []map[string]interface{} `json:"songs"`
		} `json:"result"`
	}
	if json.Unmarshal(body, &res) != nil {
		return nil
	}
	return res.Result.Songs
}
func neteaseQuery(cfg Obj, q string, n int) []map[string]interface{} {
	v := url.Values{}
	v.Set("s", q)
	v.Set("type", "1")
	v.Set("offset", "0")
	v.Set("limit", strconv.Itoa(n))
	v.Set("total", "true")
	body, err := GetFirstOK(cfg, NeteaseURLs("/api/search/get/web?"+v.Encode()), NeteaseHeaders(),
		ProviderCookie(cfg, "netease"))
	if err == nil {
		if songs := parseNeteaseSongs(body); len(songs) > 0 {
			return songs
		}
	}
	body2, err2 := GetFirstOK(cfg, NeteaseURLs("/api/cloudsearch/pc?"+v.Encode()), NeteaseHeaders(),
		ProviderCookie(cfg, "netease"))
	if err2 != nil {
		diagErr(cfg, "netease", err2)
		return nil
	}
	return parseNeteaseSongs(body2)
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

var tsHeadRe = regexp.MustCompile(`^\[(\d+):(\d+(?:\.\d+)?)\]`)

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
	if trans == "" {
		return lyric
	}
	idx := map[string]int{}
	lines := strings.Split(lyric, "\n")
	for i, ln := range lines {
		if m := tsHeadRe.FindStringSubmatch(strings.TrimSpace(ln)); m != nil {
			idx[tsNormalKey(m[1], m[2])] = i
		}
	}
	for _, ln := range strings.Split(trans, "\n") {
		m := tsHeadRe.FindStringSubmatch(strings.TrimSpace(ln))
		if m == nil {
			continue
		}
		key := tsNormalKey(m[1], m[2])
		if i, ok := idx[key]; ok {
			body := strings.TrimSpace(ln)
			body = strings.TrimSpace(tsHeadRe.ReplaceAllString(body, ""))
			if body != "" {
				lines = append(lines[:i+1], append([]string{body}, lines[i+1:]...)...)
				for k, v := range idx {
					if v > i {
						idx[k] = v + 1
					}
				}
				idx[key] = i + 1
			}
		}
	}
	return strings.Join(lines, "\n")
}

// neteaseLyricEx 与 neteaseLyric 相同，但把「网络/风控失败」和「平台确实没有
// 歌词」分开：前者返回 error，调用方可以标成可重试的失败而不是当成无歌词。
func neteaseLyricEx(cfg Obj, songID string) (string, error) {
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
			Lrc struct {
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
		lyric := strings.TrimSpace(res.Lrc.Lyric)
		if lyric != "" {
			return MergeTranslation(lyric, res.Tlyric.Lyric), nil
		}
	}
	return "", lastErr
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
	Name:   "netease",
	Label:  LabelNetease,
	On:     func(cfg Obj) bool { return ProviderOn(cfg, "netease") },
	Search: SearchNetease,
	Lyric:  neteaseLyricEx,
	Cover:  neteaseCoverURL,
	Health: NeteaseCookieHealth,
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

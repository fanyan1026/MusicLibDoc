package provider

// QQ 音乐：检索（smartbox 优先、旧接口兜底）、歌词、Cookie 体检。
import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func QqHeaders() map[string]string {
	return map[string]string{"Referer": QQWebBase + "/"}
}
func QqLoginUinFromCookie(ck string) string {
	re := regexp.MustCompile(`(?:^|;\s*)(?:uin|p_uin)=([^;]+)`)
	m := re.FindStringSubmatch(ck)
	if len(m) < 2 {
		return "0"
	}
	v := strings.TrimSpace(m[1])
	if decoded, err := url.QueryUnescape(v); err == nil {
		v = decoded
	}
	v = strings.TrimPrefix(strings.TrimSpace(v), "o")
	if v != "" {
		if _, err := strconv.ParseUint(v, 10, 64); err == nil {
			return v
		}
	}
	return "0"
}
func QqLoginUin(cfg Obj) string {
	return QqLoginUinFromCookie(ProviderCookie(cfg, "qq"))
}

// qqMusicKeyCreatedAt 从 Cookie 里读 QQ 音乐登录密钥的创建时间（秒）。
func QqMusicKeyCreatedAt(ck string) int64 {
	m := regexp.MustCompile(`(?:^|;\s*)psrf_musickey_createtime=(\d+)`).FindStringSubmatch(ck)
	if len(m) < 2 {
		return 0
	}
	v, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0
	}
	return v
}

// qqCookieHealth 检查 QQ 音乐 Cookie 的登录态。
// QQ 音乐的 check_login / GetUserInfo 都不能稳定代表登录态：
// check_login 的 permit 是官方歌单权限，普通登录用户也会是 0；
// GetUserInfo 对部分有效 Web Cookie 会返回 500003。
// 网页 VIP 查询接口 SRFVipQuery_V2 只在带有效登录 Cookie 时返回 code=0，
// 匿名请求返回 code=1000，因此用它判断登录态。
func QqCookieHealth(cfg Obj, cookie string) CookieHealth {
	ck := strings.TrimSpace(cookie)
	if ck == "" {
		return CookieHealth{State: "unset", Code: "cookie_unset", Message: "尚未填写，填写后可检测登录态"}
	}
	uin := QqLoginUinFromCookie(ck)
	if uin == "0" {
		return CookieHealth{State: "warn", Code: "cookie_missing_uin", Message: "Cookie 缺少 uin / p_uin，无法验证登录态"}
	}
	payload, _ := json.Marshal(map[string]interface{}{
		"comm": map[string]interface{}{
			"ct": 24, "cv": 4747474, "format": "json", "inCharset": "utf-8",
			"outCharset": "utf-8", "platform": "yqq.json", "needNewCode": 1, "uin": uin,
		},
		"req_1": map[string]interface{}{
			"module": "userInfo.VipQueryServer",
			"method": "SRFVipQuery_V2",
			"param":  map[string]interface{}{"uin_list": []string{uin}},
		},
	})
	body, err := PostJSON(cfg, qqMusicu, payload, QqHeaders(), ck)
	if err != nil {
		return CookieHealth{State: "warn", Code: "cookie_probe_failed", Params: Obj{"detail": err.Error()},
			Message: "检测请求失败：" + err.Error()}
	}
	var res struct {
		Req struct {
			Code int `json:"code"`
			Data *struct {
				InfoMap map[string]json.RawMessage `json:"infoMap"`
			} `json:"data"`
		} `json:"req_1"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return CookieHealth{State: "warn", Code: "cookie_bad_response", Message: "平台返回格式无法识别"}
	}
	if res.Req.Code == 0 && res.Req.Data != nil && len(res.Req.Data.InfoMap) > 0 {
		return CookieHealth{State: "ok", Code: "cookie_ok_uin", Params: Obj{"uin": uin},
			Message: "登录有效（UIN " + uin + "）"}
	}
	if res.Req.Code == 1000 {
		return CookieHealth{State: "bad", Code: "cookie_invalid", Message: "Cookie 未登录或已失效"}
	}
	if res.Req.Code != 0 {
		return CookieHealth{State: "warn", Code: "cookie_platform_code", Params: Obj{"code": res.Req.Code},
			Message: fmt.Sprintf("平台返回 code=%d", res.Req.Code)}
	}
	return CookieHealth{State: "bad", Code: "cookie_invalid", Message: "Cookie 未登录或已失效"}
}
func QqBaseQuery(cfg Obj, key string) url.Values {
	q := url.Values{}
	q.Set("key", key)
	q.Set("format", "json")
	q.Set("g_tk", "5381")
	q.Set("inCharset", "utf8")
	q.Set("outCharset", "utf-8")
	q.Set("platform", "yqq")
	q.Set("needNewCode", "0")
	q.Set("loginUin", "0")
	q.Set("hostUin", "0")
	q.Set("notice", "0")
	return q
}
func QqSmartboxItems(cfg Obj, key string, limit int) []Candidate {
	if strings.TrimSpace(key) == "" {
		return nil
	}
	body, err := HttpGet(cfg, qqSmartbox+"?"+QqBaseQuery(cfg, key).Encode(), QqHeaders(),
		ProviderCookie(cfg, "qq"))
	if err != nil {
		diagErr(cfg, "qq", err)
		return nil
	}
	var res struct {
		Data struct {
			Song struct {
				Itemlist []struct {
					Mid    string      `json:"mid"`
					ID     json.Number `json:"id"`
					Name   string      `json:"name"`
					Singer string      `json:"singer"`
				} `json:"itemlist"`
			} `json:"song"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &res) != nil {
		return nil
	}
	var out []Candidate
	for i, it := range res.Data.Song.Itemlist {
		if i >= limit {
			break
		}
		id := it.Mid
		if id == "" {
			id = it.ID.String()
		}
		out = append(out, Candidate{Source: LabelQQ, ID: id, Title: it.Name,
			Artist: it.Singer, HasSync: true})
	}
	return out
}
func qqLegacySearch(cfg Obj, track Obj, limit int) []Candidate {
	q := url.Values{}
	q.Set("ct", "24")
	q.Set("qqmusic_ver", "1298")
	q.Set("new_json", "1")
	q.Set("remoteplace", "txt.yqq.song")
	q.Set("t", "0")
	q.Set("aggr", "1")
	q.Set("cr", "1")
	q.Set("catZhida", "1")
	q.Set("lossless", "0")
	q.Set("flag_qc", "0")
	q.Set("p", "1")
	q.Set("n", strconv.Itoa(limit))
	q.Set("w", strings.TrimSpace(core.Str(track["title"])+" "+core.Str(track["artist"])))
	q.Set("format", "json")
	q.Set("g_tk", "5381")
	q.Set("platform", "yqq")
	q.Set("needNewCode", "0")
	q.Set("loginUin", "0")
	q.Set("hostUin", "0")
	q.Set("inCharset", "utf8")
	q.Set("outCharset", "utf-8")
	q.Set("notice", "0")
	body, err := HttpGet(cfg, qqLegacySoso+"?"+q.Encode(), QqHeaders(), ProviderCookie(cfg, "qq"))
	if err != nil {
		diagErr(cfg, "qq", err)
		return nil
	}
	var res struct {
		Data struct {
			Song struct {
				List []struct {
					SongMid   string      `json:"songmid"`
					SongID    json.Number `json:"songid"`
					SongName  string      `json:"songname"`
					AlbumName string      `json:"albumname"`
					Interval  float64     `json:"interval"`
					Singer    []struct {
						Name string `json:"name"`
					} `json:"singer"`
				} `json:"list"`
			} `json:"song"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &res) != nil {
		return nil
	}
	var out []Candidate
	for i, s := range res.Data.Song.List {
		if i >= limit {
			break
		}
		id := s.SongMid
		if id == "" {
			id = s.SongID.String()
		}
		var names []string
		for _, x := range s.Singer {
			names = append(names, x.Name)
		}
		out = append(out, Candidate{Source: LabelQQ, ID: id, Title: s.SongName,
			Artist: strings.Join(names, "/"), Album: s.AlbumName, Duration: s.Interval, HasSync: true})
	}
	return out
}
func SearchQQ(cfg Obj, track Obj, limit int) []Candidate {
	if !ProviderOn(cfg, "qq") {
		return nil
	}
	var queries []string
	if b := strings.TrimSpace(core.Str(track["title"]) + " " + core.Str(track["artist"])); b != "" {
		queries = append(queries, b)
	}
	if t := core.Str(track["title"]); t != "" {
		queries = append(queries, t)
	}
	if a, ar := core.Str(track["album"]), core.Str(track["artist"]); a != "" && ar != "" {
		queries = append(queries, strings.TrimSpace(a+" "+ar))
	}
	for _, key := range queries {
		if out := QqSmartboxItems(cfg, key, limit); len(out) > 0 {
			return out
		}
	}
	if out := qqLegacySearch(cfg, track, limit); len(out) > 0 {
		return out
	}
	return nil
}

// 这些入口是可替换变量而不是常量：单测需要把它们指到本地测试服务器，
// 以便在不联网的前提下覆盖平台解析分支（与 neteaseHosts 的做法一致）。
var (
	qqSmartbox   = "https://c.y.qq.com/splcloud/fcgi-bin/smartbox_new.fcg"
	qqLegacySoso = "https://c.y.qq.com/soso/fcgi-bin/client_search_cp"
	qqLegacyLyr  = "https://c.y.qq.com/lyric/fcgi-bin/fcg_query_lyric_new.fcg"
	qqSingleSong = "https://c.y.qq.com/v8/fcg-bin/fcg_play_single_song.fcg"
	qqMusicu     = "https://u.y.qq.com/cgi-bin/musicu.fcg"
)

func QqLyric(cfg Obj, songmid string) string {
	text, _ := QqLyricEx(cfg, songmid)
	return text
}

// QqLyricEx 把网络/解析失败与「平台没有歌词」分开返回，供自动下载区分
// 「可重试的失败」与「确实无歌词」。
func QqLyricEx(cfg Obj, songmid string) (string, error) {
	if songmid == "" {
		return "", nil
	}
	payload := map[string]interface{}{
		"comm": map[string]interface{}{"ct": 24, "cv": 0, "uin": "0"},
		"req_0": map[string]interface{}{
			"module": "music.musichallSong.PlayLyricInfo",
			"method": "GetPlayLyricInfo",
			"param":  map[string]interface{}{"songMID": songmid, "songID": 0, "lrc_t": 0, "qrc_t": 0, "trans_t": 0, "format": "lrc", "type": 1},
		},
	}
	b, _ := json.Marshal(payload)
	body, err := PostJSON(cfg, qqMusicu, b, QqHeaders(), ProviderCookie(cfg, "qq"))
	if err == nil {
		var res struct {
			Req0 struct {
				Data struct {
					Lyric string `json:"lyric"`
					Trans string `json:"trans"`
				} `json:"data"`
			} `json:"req_0"`
		}
		if json.Unmarshal(body, &res) == nil {
			lyric, trans := res.Req0.Data.Lyric, res.Req0.Data.Trans
			lyric = DecodeMaybeBase64(lyric)
			trans = DecodeMaybeBase64(trans)
			if merged := MergeTranslation(lyric, trans); merged != "" {
				return merged, nil
			}
		} else {
			err = errors.New("QQ 音乐歌词响应解析失败")
		}
	}
	q := QqBaseQuery(cfg, "")
	q.Del("key")
	q.Set("songmid", songmid)
	q.Set("nobase64", "1")
	h := QqHeaders()
	h["Referer"] = QQWebBase + "/n/ryqq/songDetail/" + songmid
	body2, err2 := HttpGet(cfg, qqLegacyLyr+"?"+q.Encode(), h, ProviderCookie(cfg, "qq"))
	if err2 != nil {
		if err != nil {
			return "", err
		}
		return "", err2
	}
	s := strings.TrimSpace(string(body2))
	s = strings.TrimPrefix(s, "MusicJsonCallback(")
	s = strings.TrimSuffix(s, ")")
	var res2 struct {
		Lyric string `json:"lyric"`
	}
	if json.Unmarshal([]byte(s), &res2) != nil {
		return "", errors.New("QQ 音乐旧接口歌词响应解析失败")
	}
	return DecodeMaybeBase64(res2.Lyric), nil
}
func DecodeMaybeBase64(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasPrefix(s, "[") {
		return s
	}
	if out, err := base64.StdEncoding.DecodeString(s); err == nil {
		return string(out)
	}
	// 不是 base64 就按纯文本返回。以前解码失败返回空串，QQ 的无时间轴歌词 /
	// 译文会被静默丢掉，看起来就是“接口有返回但歌词没了”。
	return s
}

var htmlTagRe = regexp.MustCompile(`<[^>]+>`)

// qqSource 挂上 QQ 音乐的检索与取正文。QQ 的歌词常带 HTML 实体残留，
// 统一在取正文的回调里剥掉标签，保证上层拿到的仍是纯 LRC。
var qqSource = &Source{
	Name:   "qq",
	Label:  LabelQQ,
	On:     func(cfg Obj) bool { return ProviderOn(cfg, "qq") },
	Search: SearchQQ,
	Lyric: func(cfg Obj, id string) (string, error) {
		text, err := QqLyricEx(cfg, id)
		return htmlTagRe.ReplaceAllString(text, ""), err
	},
	Cover:  qqCoverURL,
	Health: QqCookieHealth,
}

func qqCoverURL(cfg Obj, albumMid string) string {
	q := url.Values{}
	q.Set("albummid", albumMid)
	q.Set("format", "json")
	q.Set("platform", "yqq")
	q.Set("g_tk", "5381")
	q.Set("uin", QqLoginUin(cfg))
	q.Set("loginUin", QqLoginUin(cfg))
	q.Set("hostUin", "0")
	q.Set("inCharset", "utf8")
	q.Set("outCharset", "utf-8")
	body, err := HttpGet(cfg, QQAlbumInfoURL+"?"+q.Encode(),
		QqHeaders(), ProviderCookie(cfg, "qq"))
	if err != nil {
		return ""
	}
	var raw map[string]interface{}
	if json.Unmarshal(body, &raw) != nil {
		return ""
	}
	d, _ := raw["data"].(map[string]interface{})
	if d == nil {
		return ""
	}
	for _, k := range []string{"photo", "front_pic", "frontPic", "cover", "pic"} {
		if s := strings.TrimSpace(core.Str(d[k])); s != "" {
			return normalizeImgURL(s)
		}
	}
	return ""
}

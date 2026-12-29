package provider

// QQ 音乐：Cookie 体检、入口配置与封面地址。
import (
	"encoding/json"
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
func QqLoginUin(cfg *Runtime) string {
	return QqLoginUinFromCookie(ProviderCookie(cfg, "qq"))
}

// qqCookieHealth 检查 QQ 音乐 Cookie 的登录态。
// QQ 音乐的 check_login / GetUserInfo 都不能稳定代表登录态：
// check_login 的 permit 是官方歌单权限，普通登录用户也会是 0；
// GetUserInfo 对部分有效 Web Cookie 会返回 500003。
// 网页 VIP 查询接口 SRFVipQuery_V2 只在带有效登录 Cookie 时返回 code=0，
// 匿名请求返回 code=1000，因此用它判断登录态。
func QqCookieHealth(cfg *Runtime, cookie string) CookieHealth {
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
	body, err := NewClient(cfg).PostJSON(QQMusicu, payload, QqHeaders(), ck)
	if err != nil {
		return CookieHealth{State: "warn", Code: "cookie_probe_failed", Params: map[string]any{"detail": err.Error()},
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
		return CookieHealth{State: "ok", Code: "cookie_ok_uin", Params: map[string]any{"uin": uin},
			Message: "登录有效（UIN " + uin + "）"}
	}
	if res.Req.Code == 1000 {
		return CookieHealth{State: "bad", Code: "cookie_invalid", Message: "Cookie 未登录或已失效"}
	}
	if res.Req.Code != 0 {
		return CookieHealth{State: "warn", Code: "cookie_platform_code", Params: map[string]any{"code": res.Req.Code},
			Message: fmt.Sprintf("平台返回 code=%d", res.Req.Code)}
	}
	return CookieHealth{State: "bad", Code: "cookie_invalid", Message: "Cookie 未登录或已失效"}
}
func QqBaseQuery(cfg *Runtime, key string) url.Values {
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

var (
	QQSmartbox   = "https://c.y.qq.com/splcloud/fcgi-bin/smartbox_new.fcg"
	qqLegacySoso = "https://c.y.qq.com/soso/fcgi-bin/client_search_cp"
	qqLegacyLyr  = "https://c.y.qq.com/lyric/fcgi-bin/fcg_query_lyric_new.fcg"
	QQSingleSong = "https://c.y.qq.com/v8/fcg-bin/fcg_play_single_song.fcg"
	QQMusicu     = "https://u.y.qq.com/cgi-bin/musicu.fcg"
)

var htmlTagRe = regexp.MustCompile(`<[^>]+>`)

// qqSource 挂上 QQ 音乐的检索与取正文。QQ 的歌词常带 HTML 实体残留，
// 统一在取正文的回调里剥掉标签，保证上层拿到的仍是纯 LRC。
var qqSource = &Source{
	Name:       "qq",
	Label:      LabelQQ,
	Aliases:    []string{"qq音乐", "qqmusic", "qq music", "QQ"},
	CookieKey:  "qq",
	CookieHint: "uin=...; qm_keyst=...; qqmusic_key=...",
	Priority:   1,
	On:         func(cfg *Runtime) bool { return ProviderOn(cfg, "qq") },
	Search:     SearchQQ,
	Lyric: func(cfg *Runtime, id string) (string, error) {
		text, err := QqLyricEx(cfg, id)
		return htmlTagRe.ReplaceAllString(text, ""), err
	},
	LyricTrans: func(cfg *Runtime, id string) (string, bool, error) {
		text, trans, err := QqLyricTransEx(cfg, id)
		return htmlTagRe.ReplaceAllString(text, ""), trans, err
	},
	Cover:  qqCoverURL,
	Health: QqCookieHealth,

	AlbumSearch: func(cfg *Runtime, artist, hint string, limit int) []core.AlbumItem {
		// QQ 的 smartbox 只接受一个查询串：有专辑线索就「线索 歌手」，否则只用歌手。
		return QqAlbumSearch(cfg, strings.TrimSpace(hint+" "+artist), limit)
	},
	AlbumDetail:  QqAlbumDetail,
	ArtistAlbums: QqArtistAlbums,
}

func qqCoverURL(cfg *Runtime, albumMid string) string {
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
	body, err := NewClient(cfg).Get(QQAlbumInfoURL+"?"+q.Encode(),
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

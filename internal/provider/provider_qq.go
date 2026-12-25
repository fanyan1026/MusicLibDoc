package provider

// QQ 音乐：检索（smartbox 优先、旧接口兜底）、歌词、Cookie 体检、专辑级接口。
import (
	"context"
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
	body, err := PostJSON(cfg, QQMusicu, payload, QqHeaders(), ck)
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
	body, err := HttpGet(cfg, QQSmartbox+"?"+QqBaseQuery(cfg, key).Encode(), QqHeaders(),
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
		diagDetail(cfg, "qq", "搜索接口返回的 JSON 无法解析")
		return nil
	}
	var out []Candidate
	seen := map[string]bool{}
	for _, it := range res.Data.Song.Itemlist {
		// 按已保留的条数截断，而不是原始下标：前面有空 id 或重复项时
		// 后面的有效候选仍要补进来，最终条数才能达到 limit。
		if len(out) >= limit {
			break
		}
		id := it.Mid
		if id == "" {
			id = it.ID.String()
		}
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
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
		diagDetail(cfg, "qq", "备用搜索接口返回的 JSON 无法解析")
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
	QQSmartbox   = "https://c.y.qq.com/splcloud/fcgi-bin/smartbox_new.fcg"
	qqLegacySoso = "https://c.y.qq.com/soso/fcgi-bin/client_search_cp"
	qqLegacyLyr  = "https://c.y.qq.com/lyric/fcgi-bin/fcg_query_lyric_new.fcg"
	QQSingleSong = "https://c.y.qq.com/v8/fcg-bin/fcg_play_single_song.fcg"
	QQMusicu     = "https://u.y.qq.com/cgi-bin/musicu.fcg"
)

// QqLyricEx 把网络/解析失败与「平台没有歌词」分开返回，供自动下载区分
// 「可重试的失败」与「确实无歌词」。
func QqLyricEx(cfg Obj, songmid string) (string, error) {
	text, _, err := QqLyricTransEx(cfg, songmid)
	return text, err
}

// QqLyricTransEx 额外回传「是否合入了官方翻译（trans 字段）」，供上层记来源。
func QqLyricTransEx(cfg Obj, songmid string) (string, bool, error) {
	if songmid == "" {
		return "", false, nil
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
	body, err := PostJSON(cfg, QQMusicu, b, QqHeaders(), ProviderCookie(cfg, "qq"))
	if err == nil {
		var res struct {
			Code int `json:"code"`
			Req0 struct {
				Code int `json:"code"`
				Data struct {
					Lyric string `json:"lyric"`
					Trans string `json:"trans"`
				} `json:"data"`
			} `json:"req_0"`
		}
		if json.Unmarshal(body, &res) == nil {
			if res.Code != 0 || res.Req0.Code != 0 {
				code := res.Code
				if code == 0 {
					code = res.Req0.Code
				}
				err = fmt.Errorf("QQ 音乐歌词接口返回 code=%d", code)
			} else {
				lyric, trans := res.Req0.Data.Lyric, res.Req0.Data.Trans
				lyric = DecodeMaybeBase64(lyric)
				trans = DecodeMaybeBase64(trans)
				merged, inserted := MergeTranslationCount(lyric, trans)
				if merged != "" {
					return merged, inserted > 0, nil
				}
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
			return "", false, err
		}
		return "", false, err2
	}
	s := strings.TrimSpace(string(body2))
	s = strings.TrimPrefix(s, "MusicJsonCallback(")
	s = strings.TrimSuffix(s, ")")
	var res2 struct {
		Code  *int   `json:"code"`
		Lyric string `json:"lyric"`
	}
	if json.Unmarshal([]byte(s), &res2) != nil {
		return "", false, errors.New("QQ 音乐旧接口歌词响应解析失败")
	}
	if res2.Code != nil && *res2.Code != 0 {
		err2 = fmt.Errorf("QQ 音乐旧歌词接口返回 code=%d", *res2.Code)
		if err != nil {
			return "", false, err
		}
		return "", false, err2
	}
	return DecodeMaybeBase64(res2.Lyric), false, nil
}
func DecodeMaybeBase64(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasPrefix(s, "[") {
		return s
	}
	if out, err := base64.StdEncoding.DecodeString(s); err == nil && isPlainLyricText(out) {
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
	Name:       "qq",
	Label:      LabelQQ,
	Aliases:    []string{"qq音乐", "qqmusic", "qq music", "QQ"},
	CookieKey:  "qq",
	CookieHint: "uin=...; qm_keyst=...; qqmusic_key=...",
	Priority:   1,
	On:         func(cfg Obj) bool { return ProviderOn(cfg, "qq") },
	Search:     SearchQQ,
	Lyric: func(cfg Obj, id string) (string, error) {
		text, err := QqLyricEx(cfg, id)
		return htmlTagRe.ReplaceAllString(text, ""), err
	},
	LyricTrans: func(cfg Obj, id string) (string, bool, error) {
		text, trans, err := QqLyricTransEx(cfg, id)
		return htmlTagRe.ReplaceAllString(text, ""), trans, err
	},
	Cover:  qqCoverURL,
	Health: QqCookieHealth,

	AlbumSearch: func(cfg Obj, artist, hint string, limit int) []core.AlbumItem {
		// QQ 的 smartbox 只接受一个查询串：有专辑线索就「线索 歌手」，否则只用歌手。
		return QqAlbumSearch(cfg, strings.TrimSpace(hint+" "+artist), limit)
	},
	AlbumDetail:  QqAlbumDetail,
	ArtistAlbums: QqArtistAlbums,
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

// ---------- 专辑级：详情 / 单曲 / 歌手专辑 / 检索 ----------

// QqAlbumDetail 按专辑 mid 取详情：先试老接口 fcg_v8_album_info_cp，拿不到再退
// musicu 的 GetAlbumDetail。不带缓存（缓存由 albummeta 统管，跨平台一套 TTL）。
func QqAlbumDetail(cfg Obj, albumMid string) *core.AlbumDetail {
	if albumMid == "" {
		return nil
	}
	// 老接口与 musicu 各 2 次重试，单张最坏能拖到半分钟；给两条路径一个总预算，
	// 到点即收手，避免串行 8 张候选把一次核对拖成几分钟。
	ctx, cancel := context.WithTimeout(Ctx(cfg), AlbumNetTimeout)
	defer cancel()
	var legacyErr error
	legacyParseFailed := false
	if body, err := HttpGetCtx(ctx, cfg, QQAlbumInfoURL+"?"+qqAlbumInfoQuery(cfg, albumMid).Encode(),
		QqHeaders(), ProviderCookie(cfg, "qq")); err == nil {
		if d := parseQQAlbumInfo(body); d != nil {
			return d
		}
		legacyParseFailed = true
	} else {
		legacyErr = err
	}
	payload := map[string]interface{}{
		"comm": map[string]interface{}{"ct": 24, "cv": 0, "uin": QqLoginUin(cfg)},
		"req_0": map[string]interface{}{
			"module": "music.musichallAlbum.AlbumInfoServer",
			"method": "GetAlbumDetail",
			"param":  map[string]interface{}{"albumID": 0, "albumMid": albumMid},
		},
	}
	b, _ := json.Marshal(payload)
	body, err := PostJSONCtx(ctx, cfg, QQMusicu, b, QqHeaders(), ProviderCookie(cfg, "qq"))
	// 老接口失败不立刻记诊断：musicu 兜底成功时这是正常降级，只有两条路都拿
	// 不到结果才把两边的具体原因一起记下来，避免成功请求被误报为源异常。
	recordLegacyFailure := func() {
		if legacyErr != nil {
			diagErr(cfg, "qq", legacyErr)
		} else if legacyParseFailed {
			diagDetail(cfg, "qq", "专辑详情旧接口返回无法解析或为空")
		}
	}
	if err != nil {
		recordLegacyFailure()
		diagErr(cfg, "qq", err)
		return nil
	}
	d, reason := parseQQMusicuAlbumDetailWithReason(body)
	if d != nil {
		return d
	}
	recordLegacyFailure()
	diagDetail(cfg, "qq", "专辑详情 musicu 接口"+reason)
	return nil
}

// qqAlbumInfoQuery 是老接口的固定参数（uin 走登录态，其余是常量）。
func qqAlbumInfoQuery(cfg Obj, albumMid string) url.Values {
	q := url.Values{}
	q.Set("albummid", albumMid)
	q.Set("format", "json")
	q.Set("g_tk", "5381")
	q.Set("platform", "yqq")
	q.Set("needNewCode", "0")
	q.Set("uin", QqLoginUin(cfg))
	q.Set("loginUin", QqLoginUin(cfg))
	q.Set("hostUin", "0")
	q.Set("inCharset", "utf8")
	q.Set("outCharset", "utf-8")
	q.Set("notice", "0")
	return q
}

// parseQQAlbumInfo 解析老接口的 data：曲目名取 songname/title/name 三选一，
// 碟数按 belongCD 去重计数（没有就记 1 碟）。
func parseQQAlbumInfo(body []byte) *core.AlbumDetail {
	var raw map[string]interface{}
	if json.Unmarshal(body, &raw) != nil {
		return nil
	}
	d, _ := raw["data"].(map[string]interface{})
	if d == nil {
		return nil
	}
	var songs []string
	var meta []core.SongMeta
	discs := map[string]bool{}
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
			meta = append(meta, core.SongMeta{ID: core.Str(m["songmid"]), Name: name,
				Duration: core.RoundN(core.NumOr(m["interval"], 0), 2)})
			if cd := core.Str(m["belongCD"]); cd != "" {
				discs[cd] = true
			}
		}
	}
	name := strings.TrimSpace(core.Str(d["name"]))
	if name == "" && len(songs) == 0 {
		return nil
	}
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
	return &core.AlbumDetail{Name: name, Artist: strings.TrimSpace(core.Str(d["singername"])),
		Year: atoi4(pub), Size: size, Songs: songs, SongsMeta: meta, Discs: nd}
}

// ParseQQMusicuAlbumDetail 解析 musicu GetAlbumDetail 的返回体。
func ParseQQMusicuAlbumDetail(body []byte) *core.AlbumDetail {
	d, _ := parseQQMusicuAlbumDetailWithReason(body)
	return d
}

func parseQQMusicuAlbumDetailWithReason(body []byte) (*core.AlbumDetail, string) {
	var res struct {
		Req0 struct {
			// code 必须校验：平台报错时也返回 200 和空 data，旧实现当成
			// 「专辑存在但 0 首」，把失败写进专辑版本/槽位/缓存。
			Code int `json:"code"`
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
		return nil, "返回的 JSON 无法解析"
	}
	if res.Req0.Code != 0 {
		return nil, fmt.Sprintf("返回业务错误 code=%d", res.Req0.Code)
	}
	var songs []string
	var meta []core.SongMeta
	for _, s := range res.Req0.Data.SongList {
		name := strings.TrimSpace(s.Name)
		if name == "" {
			continue
		}
		songs = append(songs, name)
		meta = append(meta, core.SongMeta{ID: s.MID, Name: name, Duration: core.RoundN(s.Interval, 2)})
	}
	name := strings.TrimSpace(res.Req0.Data.BasicInfo.AlbumName)
	if name == "" && len(songs) == 0 {
		// 既没专辑名也没歌：按失败处理，别让调用方缓存一个空专辑。
		return nil, "返回的专辑名与曲目均为空"
	}
	return &core.AlbumDetail{Name: name,
		Artist: "", Year: atoi4(res.Req0.Data.BasicInfo.PublishDate),
		Size: len(songs), Songs: songs, SongsMeta: meta, Discs: 1}, ""
}

// QqSongDetail 取单曲的专辑/歌手信息（歌手 mid 是「按歌手抓专辑列表」的入口）。
func QqSongDetail(cfg Obj, songmid string) map[string]interface{} {
	if songmid == "" {
		return nil
	}
	q := url.Values{}
	q.Set("songmid", songmid)
	q.Set("format", "json")
	q.Set("platform", "yqq")
	q.Set("needNewCode", "0")
	q.Set("g_tk", "5381")
	q.Set("uin", QqLoginUin(cfg))
	q.Set("loginUin", QqLoginUin(cfg))
	q.Set("hostUin", "0")
	q.Set("inCharset", "utf8")
	q.Set("outCharset", "utf-8")
	q.Set("notice", "0")
	h := QqHeaders()
	h["Referer"] = QQWebBase + "/n/ryqq/songDetail/" + songmid
	body, err := HttpGet(cfg, QQSingleSong+"?"+q.Encode(), h, ProviderCookie(cfg, "qq"))
	if err != nil {
		diagErr(cfg, "qq", err)
		return nil
	}
	var raw map[string]interface{}
	if json.Unmarshal(body, &raw) != nil {
		diagDetail(cfg, "qq", "单曲详情接口返回的 JSON 无法解析")
		return nil
	}
	rows := qqSongRows(raw)
	if len(rows) == 0 {
		diagDetail(cfg, "qq", "单曲详情接口未返回曲目")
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

// qqSongRows 兼容三种返回形状：data 直接是数组、data.list、data.track_list。
func qqSongRows(raw map[string]interface{}) []interface{} {
	if rows, ok := raw["data"].([]interface{}); ok {
		return rows
	}
	m, ok := raw["data"].(map[string]interface{})
	if !ok {
		return nil
	}
	if l, ok := m["list"].([]interface{}); ok {
		return l
	}
	if l, ok := m["track_list"].([]interface{}); ok {
		return l
	}
	return nil
}

// QqAlbumListBySinger 按歌手 mid 分页取专辑列表（每页至少 100 条，最多翻 3 页）。
func QqAlbumListBySinger(cfg Obj, singerMid string, limit int) []core.AlbumItem {
	if singerMid == "" {
		return nil
	}
	var out []core.AlbumItem
	seen := map[string]bool{}
	begin := 0
	for page := 0; page < 3; page++ {
		num := limit
		if num < 100 {
			num = 100
		}
		items, total, err := qqAlbumListPage(cfg, singerMid, begin, num)
		if err != nil {
			break
		}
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
			out = append(out, core.AlbumItem{Source: LabelQQ, ID: mid, Name: name,
				Artist: strings.TrimSpace(a.SingerName), Size: a.TotalNum, Year: atoi4(pub)})
		}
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

// qqAlbumItemRow 是 musicu AlbumListServer 的一行。
type qqAlbumItemRow struct {
	AlbumMid    string `json:"albumMid"`
	MID         string `json:"mid"`
	AlbumName   string `json:"albumName"`
	Name        string `json:"name"`
	SingerName  string `json:"singerName"`
	TotalNum    int    `json:"totalNum"`
	PublishDate string `json:"publishDate"`
	PublicTime  string `json:"publicTime"`
}

// qqAlbumListPage 取一页歌手专辑；total 用于判断是否已经翻到底。
func qqAlbumListPage(cfg Obj, singerMid string, begin, num int) ([]qqAlbumItemRow, int, error) {
	payload := map[string]interface{}{
		"comm": map[string]interface{}{"ct": 24, "cv": 0, "uin": QqLoginUin(cfg)},
		"req_0": map[string]interface{}{
			"module": "music.musichallAlbum.AlbumListServer",
			"method": "GetAlbumList",
			"param":  map[string]interface{}{"singerMid": singerMid, "begin": begin, "num": num},
		},
	}
	b, _ := json.Marshal(payload)
	body, err := PostJSON(cfg, QQMusicu, b, QqHeaders(), ProviderCookie(cfg, "qq"))
	if err != nil {
		diagErr(cfg, "qq", err)
		return nil, 0, err
	}
	var res struct {
		Code int `json:"code"`
		Req0 struct {
			Code int `json:"code"`
			Data struct {
				AlbumList []qqAlbumItemRow  `json:"albumList"`
				List      []json.RawMessage `json:"list"`
				Total     int               `json:"total"`
			} `json:"data"`
		} `json:"req_0"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		diagDetail(cfg, "qq", "专辑列表接口返回的 JSON 无法解析")
		return nil, 0, err
	}
	if res.Req0.Code != 0 {
		err := fmt.Errorf("QQ 音乐专辑列表返回 code=%d", res.Req0.Code)
		diagErr(cfg, "qq", err)
		return nil, 0, err
	}
	if res.Code != 0 && res.Code != 200 {
		err := fmt.Errorf("QQ 音乐专辑列表顶层返回 code=%d", res.Code)
		diagErr(cfg, "qq", err)
		return nil, 0, err
	}
	return res.Req0.Data.AlbumList, res.Req0.Data.Total, nil
}

// QqArtistAlbums 按歌手名取专辑列表：先用 smartbox 找到歌，从歌里取歌手 mid，
// 再抓该歌手的专辑列表。不带缓存（albummeta 侧按歌手名缓存 15 分钟）。
func QqArtistAlbums(cfg Obj, artist string, limit int) []core.AlbumItem {
	if artist == "" {
		return nil
	}
	max := limit
	if max <= 0 {
		max = 120
	}
	if max < 120 {
		max = 120
	}
	for _, c := range QqSmartboxItems(cfg, artist, 3) {
		// smartbox 是按歌名搜的，同名歌/翻唱会返回别的歌手，不核对歌手就会把
		// 别人的专辑写进这个艺人的缓存，后续 15 分钟都串。空歌手同样要拦：
		// 那不是「没法核对」而是「没核对」，放行等于谁来都能顶替。
		if strings.TrimSpace(c.Artist) == "" || core.PSim(artist, c.Artist) < 0.5 {
			continue
		}
		det := QqSongDetail(cfg, c.ID)
		if det == nil {
			continue
		}
		sm := core.Str(det["singer_mid"])
		if sm == "" {
			continue
		}
		if albums := QqAlbumListBySinger(cfg, sm, max); len(albums) > 0 {
			if limit > 0 && len(albums) > limit {
				albums = albums[:limit]
			}
			return albums
		}
	}
	return nil
}

// QqAlbumSearch 搜专辑：先读 smartbox 的 album.itemlist，条数不够再用「歌 → 专辑」
// 补几条（同一条目按 mid 去重）。
func QqAlbumSearch(cfg Obj, key string, limit int) []core.AlbumItem {
	if limit <= 0 {
		limit = 8
	}
	var out []core.AlbumItem
	seen := map[string]bool{}
	if items := qqSmartboxAlbums(cfg, key, limit, seen); len(items) > 0 {
		out = items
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
	for _, c := range QqSmartboxItems(cfg, key, n) {
		det := QqSongDetail(cfg, c.ID)
		if det == nil {
			continue
		}
		mid := core.Str(det["album_mid"])
		if mid == "" || seen[mid] {
			continue
		}
		seen[mid] = true
		out = append(out, core.AlbumItem{Source: LabelQQ, ID: mid, Name: core.Str(det["album_name"]),
			Artist: core.Str(det["singer_name"])})
		if len(out) >= limit {
			break
		}
	}
	return out
}

// qqSmartboxAlbums 读 smartbox 里的专辑列表；seen 用于后续「歌 → 专辑」补位去重。
func qqSmartboxAlbums(cfg Obj, key string, limit int, seen map[string]bool) []core.AlbumItem {
	body, err := HttpGet(cfg, QQSmartbox+"?"+QqBaseQuery(cfg, key).Encode(), QqHeaders(),
		ProviderCookie(cfg, "qq"))
	if err != nil {
		diagErr(cfg, "qq", err)
		return nil
	}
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
	if json.Unmarshal(body, &res) != nil {
		diagDetail(cfg, "qq", "专辑搜索接口返回的 JSON 无法解析")
		return nil
	}
	var out []core.AlbumItem
	for _, it := range res.Data.Album.Itemlist {
		// 同上：limit 只统计通过空 id/去重过滤后的条目。
		if len(out) >= limit {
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
		out = append(out, core.AlbumItem{Source: LabelQQ, ID: mid, Name: it.Name, Artist: it.Singer})
	}
	return out
}

// atoi4 取字符串里的前四位年份；不足四位或不是数字按 0（表示「没有年份」）。
func atoi4(s string) int {
	s = strings.TrimSpace(s)
	if len(s) < 4 {
		return 0
	}
	n, err := strconv.Atoi(s[:4])
	if err != nil {
		return 0
	}
	return n
}

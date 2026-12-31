package provider

// QQ 音乐专辑级接口：详情、单曲、歌手专辑与专辑检索。
import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// ---------- 专辑级：详情 / 单曲 / 歌手专辑 / 检索 ----------

// QqAlbumDetail 按专辑 mid 取详情：先试老接口 fcg_v8_album_info_cp，拿不到再退
// musicu 的 GetAlbumDetail。不带缓存（缓存由 albummeta 统管，跨平台一套 TTL）。
func QqAlbumDetail(cfg *Runtime, albumMid string) *core.AlbumDetail {
	if albumMid == "" {
		return nil
	}
	// 老接口与 musicu 各 2 次重试，单张最坏能拖到半分钟；给两条路径一个总预算，
	// 到点即收手，避免串行 8 张候选把一次核对拖成几分钟。
	ctx, cancel := context.WithTimeout(Ctx(cfg), AlbumNetTimeout)
	defer cancel()
	var legacyErr error
	legacyParseFailed := false
	if body, err := NewClient(cfg).GetCtx(ctx, QQAlbumInfoURL+"?"+qqAlbumInfoQuery(cfg, albumMid).Encode(),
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
	body, err := NewClient(cfg).PostJSONCtx(ctx, QQMusicu, b, QqHeaders(), ProviderCookie(cfg, "qq"))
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
func qqAlbumInfoQuery(cfg *Runtime, albumMid string) url.Values {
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
func QqSongDetail(cfg *Runtime, songmid string) map[string]interface{} {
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
	body, err := NewClient(cfg).Get(QQSingleSong+"?"+q.Encode(), h, ProviderCookie(cfg, "qq"))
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
func QqAlbumListBySinger(cfg *Runtime, singerMid string, limit int) []core.AlbumItem {
	if singerMid == "" {
		return nil
	}
	if limit <= 0 {
		// limit<=0 表示平台默认：取满最多 3 页（每页 100），不能因为
		// len(out)>=limit 恒真在第一页后就截成空列表。
		limit = 300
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
func qqAlbumListPage(cfg *Runtime, singerMid string, begin, num int) ([]qqAlbumItemRow, int, error) {
	payload := map[string]interface{}{
		"comm": map[string]interface{}{"ct": 24, "cv": 0, "uin": QqLoginUin(cfg)},
		"req_0": map[string]interface{}{
			"module": "music.musichallAlbum.AlbumListServer",
			"method": "GetAlbumList",
			"param":  map[string]interface{}{"singerMid": singerMid, "begin": begin, "num": num},
		},
	}
	b, _ := json.Marshal(payload)
	body, err := NewClient(cfg).PostJSON(QQMusicu, b, QqHeaders(), ProviderCookie(cfg, "qq"))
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
func QqArtistAlbums(cfg *Runtime, artist string, limit int) []core.AlbumItem {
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
func QqAlbumSearch(cfg *Runtime, key string, limit int) []core.AlbumItem {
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
func qqSmartboxAlbums(cfg *Runtime, key string, limit int, seen map[string]bool) []core.AlbumItem {
	body, err := NewClient(cfg).Get(QQSmartbox+"?"+QqBaseQuery(cfg, key).Encode(), QqHeaders(),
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

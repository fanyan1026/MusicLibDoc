package provider

// 酷我音乐：只做检索与取歌词，没有 Cookie、没有专辑详情接口。
//
// 两条接口都是实测可用的公开入口（2026-12 验证）：
//   - 检索：search.kuwo.cn/r.s 的 mobi 协议，返回 abslist（SONGNAME/ARTIST/ALBUM/
//     DURATION/MUSICRID），无需 Cookie，也无签名；
//   - 歌词：m.kuwo.cn/newh5/singles/songinfoandlrc?musicId=<rid>，返回 lrclist
//     （time 秒 + lineLyric），拼成标准 LRC。版权/VIP 曲目会返回 status 301：
//     和风控/坏响应一样返回 error 并记入诊断，不当作「平台确实没有歌词」
//     （只有 status 200 但无歌词行时才返回空文本 + nil）。
//
// 加这个平台只动了这一个文件 + 注册表一行：albummeta、前端、配置默认值都会
// 按注册表自动跟着走。

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// 导出为变量，单测可以把它们指到本地测试服务器。
var (
	KuwoSearchURL = "https://search.kuwo.cn/r.s"
	KuwoLyricURL  = "https://m.kuwo.cn/newh5/singles/songinfoandlrc"
)

// kuwoHeaders 是酷我移动端网页的固定请求头：Referer 必须带，否则歌词接口会 403。
func kuwoHeaders() map[string]string {
	return map[string]string{
		"User-Agent": "Mozilla/5.0 (iPhone; CPU iPhone OS 15_0 like Mac OS X) AppleWebKit/605.1.15 " +
			"(KHTML, like Gecko) Version/15.0 Mobile/15E148 Safari/604.1",
		"Referer": "https://m.kuwo.cn/",
	}
}

// parseKuwoRows 取 abslist；搜索接口的字段名全大写，值大多是字符串。
func parseKuwoRows(body []byte) []map[string]interface{} {
	var res struct {
		AbsList []map[string]interface{} `json:"abslist"`
	}
	if json.Unmarshal(body, &res) != nil {
		return nil
	}
	return res.AbsList
}

// kuwoSeconds 读 DURATION：接口给的是字符串，core.NumOr 只认数字类型，
// 所以先走 NumOr，取不到再按字符串解析。
// maxTrackSeconds 是第三方时长字段的可信上界（24 小时），超出按脏数据丢弃。
const maxTrackSeconds = 24 * 3600

func kuwoSeconds(v interface{}) float64 {
	// 两条分支都要过 saneSeconds：数字型字段（duration/number）里同样可能是
	// NaN/Inf，NumOr 不比 ParseFloat 更安全，漏过一条就写出 [NaN:NaN] 时间轴。
	if f := core.NumOr(v, 0); f > 0 {
		return saneSeconds(f)
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(core.Str(v)), 64)
	if err != nil {
		return 0
	}
	return saneSeconds(f)
}

// saneSeconds 把 NaN / ±Inf / 负数 / 超长时长统一折成 0。
// 这些值来自第三方 JSON：ParseFloat("NaN") 不报错，但 int(NaN) 会把
// 时间轴写成 [NaN:NaN.NaN]，时长比较也永远不成立。
func saneSeconds(f float64) float64 {
	if math.IsNaN(f) || math.IsInf(f, 0) || f < 0 || f > maxTrackSeconds {
		return 0
	}
	return f
}

// kuwoRid 把 "MUSIC_228908" 归一成歌词接口能吃的纯数字 ID。
// 先 TrimSpace 再剥前缀：以前顺序反了，" MUSIC_123" 的前导空格让前缀剥不掉。
func kuwoRid(v interface{}) string {
	s := strings.TrimSpace(core.Str(v))
	return strings.TrimSpace(strings.TrimPrefix(s, "MUSIC_"))
}

func searchKuwo(cfg *Runtime, track model.Track, limit int) []Candidate {
	if !ProviderOn(cfg, "kuwo") {
		return nil
	}
	kw := strings.TrimSpace(track.Title + " " + track.Artist)
	if kw == "" {
		return nil
	}
	n := limit
	if n < 8 {
		n = 8
	}
	v := url.Values{}
	v.Set("client", "kt")
	v.Set("all", kw)
	v.Set("pn", "0")
	v.Set("rn", strconv.Itoa(n))
	v.Set("uid", "1")
	v.Set("ver", "kwplayer_ar_9.2.2.1")
	v.Set("vipver", "1")
	v.Set("show_copyright_off", "1")
	v.Set("newver", "1")
	v.Set("ft", "music")
	v.Set("cluster", "0")
	v.Set("strategy", "2012")
	v.Set("encoding", "utf8")
	v.Set("rformat", "json")
	v.Set("mobi", "1")
	body, err := NewClient(cfg).Get(KuwoSearchURL+"?"+v.Encode(), kuwoHeaders(), "")
	if err != nil {
		diagErr(cfg, LabelKuwo, err)
		return nil
	}
	var out []Candidate
	// 用已收集条数判上限：以前用遍历下标 i，被跳过的空 ID 行也占名额，
	// limit=10 时实际只返回 8 条。
	for _, row := range parseKuwoRows(body) {
		if len(out) >= limit {
			break
		}
		id := kuwoRid(row["MUSICRID"])
		if id == "" {
			continue
		}
		out = append(out, Candidate{
			Source: LabelKuwo, ID: id,
			Title:  core.Str(row["SONGNAME"]),
			Artist: strings.ReplaceAll(core.Str(row["ARTIST"]), "&", " / "),
			Album:  core.Str(row["ALBUM"]),
			// 搜索接口的 DURATION 是秒（字符串），候选侧统一用秒。
			Duration: kuwoSeconds(row["DURATION"]),
			// 酷我和网易云/QQ 一样支持按 id 取带时间轴的歌词；没这个标记会被
			// search 路径过滤掉，自动补词永远拿不到这两个平台的候选。
			HasSync: true,
		})
	}
	return out
}

// kuwoLRC 把 lrclist（秒 + 行文本）拼成标准 LRC：每行 [mm:ss.xx]。
// 时间字段坏掉的行直接跳过，不能折成 0 秒把一批坏行堆在 [00:00.00]；
// 没有任何有效行时返回空。第二个返回值是跳过的坏行数。
func kuwoLRCBuild(list []struct {
	Line string `json:"lineLyric"`
	Time string `json:"time"`
}) (string, int) {
	var b strings.Builder
	written, skipped := 0, 0
	for _, l := range list {
		sec, err := strconv.ParseFloat(strings.TrimSpace(l.Time), 64)
		if err != nil || math.IsNaN(sec) || math.IsInf(sec, 0) || sec < 0 || sec > maxTrackSeconds {
			skipped++
			continue
		}
		// 按「总百分秒」换算再拆分：以前用 %05.2f 直接格式化秒差，
		// 59.996 会被四舍五入成 [00:60.00]，标准 LRC 不接受秒位 >= 60。
		cs := int(math.Round(sec * 100))
		m := cs / 6000
		c := cs % 6000
		b.WriteString(fmt.Sprintf("[%02d:%02d.%02d]%s\n", m, c/100, c%100, l.Line))
		written++
	}
	if written == 0 {
		return "", skipped
	}
	return strings.TrimRight(b.String(), "\n"), skipped
}

func kuwoLRC(list []struct {
	Line string `json:"lineLyric"`
	Time string `json:"time"`
}) string {
	lrc, _ := kuwoLRCBuild(list)
	return lrc
}

func kuwoLyricEx(cfg *Runtime, songID string) (string, error) {
	if !ProviderOn(cfg, "kuwo") {
		return "", nil
	}
	id := kuwoRid(songID)
	if id == "" {
		return "", nil
	}
	body, err := NewClient(cfg).Get(KuwoLyricURL+"?musicId="+url.QueryEscape(id), kuwoHeaders(), "")
	if err != nil {
		return "", err
	}
	var res struct {
		Status int `json:"status"`
		Data   *struct {
			LrcList []struct {
				Line string `json:"lineLyric"`
				Time string `json:"time"`
			} `json:"lrclist"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		diagDetail(cfg, LabelKuwo, "响应不是合法 JSON："+err.Error())
		return "", fmt.Errorf("酷我歌词响应不是合法 JSON：%w", err)
	}
	if res.Status != 200 && res.Status != 0 {
		msg := fmt.Sprintf("业务状态 %d（疑似风控或坏响应）", res.Status)
		if res.Status == 301 {
			msg = "业务状态 301（平台无版权或 VIP 限制）"
		}
		// 风控/坏响应/无版权都不能当成「平台没有歌词」：前者要可重试，
		// 后者也要让上层知道这次没取到而不是确认无歌词。
		diagDetail(cfg, LabelKuwo, msg)
		return "", fmt.Errorf("酷我歌词获取失败：%s", msg)
	}
	if res.Data == nil || len(res.Data.LrcList) == 0 {
		// status 200 但无歌词行：平台确实没有可返回的歌词。
		return "", nil
	}
	lrc, skipped := kuwoLRCBuild(res.Data.LrcList)
	if skipped > 0 {
		diagDetail(cfg, LabelKuwo, fmt.Sprintf("歌词时间字段无效，已跳过 %d 行", skipped))
	}
	if lrc != "" {
		return lrc, nil
	}
	diagDetail(cfg, LabelKuwo, "歌词行解析结果为空")
	return "", nil
}

// kuwoSource 只有检索与歌词：无 Cookie（CookieKey 留空，设置页不会为它显示登录态）、
// 无专辑详情、无封面接口。Health 留空即可，不需要假的「未填写」提示。
var kuwoSource = &Source{
	Name:     "kuwo",
	Label:    LabelKuwo,
	Aliases:  []string{"酷我", "kuwo.cn", "kuwo music"},
	Priority: 3, // 网易云 2 之上、LRCLIB 6 之下：曲库覆盖与 LRC 质量都还行
	// 新平台默认不打扰老用户：配置里没有 kuwo 键时视为关闭，在设置页打开即可
	// 启用；全新配置由注册表生成，kuwo 一开始就是 true。
	OptIn:  true,
	On:     func(cfg *Runtime) bool { return ProviderOn(cfg, "kuwo") },
	Search: searchKuwo,
	Lyric:  kuwoLyricEx,
}

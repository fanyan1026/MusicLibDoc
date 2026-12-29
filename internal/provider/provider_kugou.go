package provider

// 酷狗音乐：只做检索与取歌词，没有 Cookie、没有专辑详情接口。
//
// 两条接口都是实测可用的公开入口（2026-12 验证）：
//   - 检索：mobilecdn.kugou.com/api/v3/search/song（https），返回 data.info（songname/
//     singername/album_name/duration/hash），无需 Cookie，也无签名；
//   - 歌词：先用 hash 问 krcs.kugou.com/search 拿候选（id + accesskey），
//     再向 lyrics.kugou.com/download 要 fmt=lrc 的 base64 正文。
//     没有候选或成功响应但正文为空时按「平台确实没有这份歌词」处理（空文本 + nil）；
//     下载接口 status 非 200 视为风控或坏响应，返回 error 并记入诊断。
//
// 加这个平台只动了这一个文件 + 注册表一行。

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// 导出为变量，单测可以把它们指到本地测试服务器。
var (
	KugouSearchURL      = "https://mobilecdn.kugou.com/api/v3/search/song"
	KugouLyricSearchURL = "https://krcs.kugou.com/search"
	KugouLyricURL       = "https://lyrics.kugou.com/download"
)

func kugouHeaders() map[string]string {
	return map[string]string{
		"User-Agent": "Mozilla/5.0 (iPhone; CPU iPhone OS 15_0 like Mac OS X) AppleWebKit/605.1.15 " +
			"(KHTML, like Gecko) Version/15.0 Mobile/15E148 Safari/604.1",
		"Referer": "https://m.kugou.com/",
	}
}

// parseKugouRows 取 data.info；字段名全小写，duration 是秒。
func parseKugouRows(body []byte) []map[string]interface{} {
	var res struct {
		Data *struct {
			Info []map[string]interface{} `json:"info"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &res) != nil || res.Data == nil {
		return nil
	}
	return res.Data.Info
}

func searchKugou(cfg *Runtime, track model.Track, limit int) []Candidate {
	if !ProviderOn(cfg, "kugou") {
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
	v.Set("format", "json")
	v.Set("keyword", kw)
	v.Set("page", "1")
	v.Set("pagesize", strconv.Itoa(n))
	v.Set("showtype", "1")
	body, err := NewClient(cfg).Get(KugouSearchURL+"?"+v.Encode(), kugouHeaders(), "")
	if err != nil {
		diagErr(cfg, LabelKugou, err)
		return nil
	}
	var out []Candidate
	// 用已收集条数判上限（以前用遍历下标，被跳过的空 hash 行也占名额）。
	for _, row := range parseKugouRows(body) {
		if len(out) >= limit {
			break
		}
		hash := strings.TrimSpace(core.Str(row["hash"]))
		if hash == "" {
			continue
		}
		out = append(out, Candidate{
			Source: LabelKugou, ID: hash,
			Title:  core.Str(row["songname"]),
			Artist: strings.ReplaceAll(core.Str(row["singername"]), "、", " / "),
			Album:  core.Str(row["album_name"]),
			// duration 是秒（数字）。
			Duration: core.NumOr(row["duration"], 0),
			// 酷狗同样支持按 hash 取带时间轴的歌词；未标记会在 search 候选中被过滤。
			HasSync: true,
		})
	}
	return out
}

// kugouCandidate 是 krcs 检索结果里的可用项。
type kugouCandidate struct {
	ID        string `json:"id"`
	AccessKey string `json:"accesskey"`
	Song      string `json:"song"`
	Singer    string `json:"singer"`
}

func kugouLyricCandidates(cfg *Runtime, hash string) ([]kugouCandidate, error) {
	v := url.Values{}
	v.Set("ver", "1")
	v.Set("man", "yes")
	v.Set("client", "mobi")
	v.Set("hash", hash)
	body, err := NewClient(cfg).Get(KugouLyricSearchURL+"?"+v.Encode(), kugouHeaders(), "")
	if err != nil {
		diagErr(cfg, LabelKugou, err)
		return nil, err
	}
	var res struct {
		Status     int              `json:"status"`
		Candidates []kugouCandidate `json:"candidates"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		diagDetail(cfg, LabelKugou, "歌词候选响应不是合法 JSON："+err.Error())
		return nil, fmt.Errorf("酷狗歌词候选响应不是合法 JSON：%w", err)
	}
	if res.Status != 200 {
		msg := fmt.Sprintf("歌词候选业务状态 %d（疑似风控或坏响应）", res.Status)
		diagDetail(cfg, LabelKugou, msg)
		return nil, fmt.Errorf("酷狗歌词候选获取失败：%s", msg)
	}
	out := make([]kugouCandidate, 0, len(res.Candidates))
	for _, c := range res.Candidates {
		if c.ID != "" && c.AccessKey != "" {
			out = append(out, c)
		}
	}
	return out, nil
}

/*
kugouLRC 把 base64 正文解出来：去掉 UTF-8 BOM、CRLF 统一成 \n，
并丢掉酷狗自带的 [id:]/[hash:]/[total:]/[offset:]/[sign:]/[qq:] 私有标签；
[ar:]/[ti:]/[al:] 这些标准标签保留，交给上层按需处理。
*/
func kugouLRC(raw string) string {
	dec, err := base64.StdEncoding.DecodeString(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	text := strings.TrimPrefix(string(dec), "\ufeff")
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	keep := make([]string, 0, len(lines))
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if t == "" {
			continue
		}
		if kugouPrivateTag(t) {
			continue
		}
		keep = append(keep, ln)
	}
	return strings.TrimRight(strings.Join(keep, "\n"), "\n")
}

// kugouPrivateTag 判断一行是不是酷狗私有标签；[ar:]/[ti:]/[al:] 是标准 LRC，
// 不算私有，保留给上层。
func kugouPrivateTag(t string) bool {
	if !strings.HasPrefix(t, "[") {
		return false
	}
	i := strings.Index(t, ":")
	if i < 2 {
		return false
	}
	switch t[1:i] {
	case "id", "hash", "total", "offset", "sign", "qq", "by":
		return true
	}
	return false
}

// kugouVariantMarkers 标记「不是原版录音」的候选：伴奏、现场、翻唱、DJ 版等。
// 中文标记按子串判断；ASCII 标记必须处于词边界，否则 Alive / Deliver / Oliver
// 这类歌名会被 "live" 误伤，反而把真正的伴奏当成原版。
var kugouVariantMarkers = []string{
	"伴奏", "伴唱", "纯音乐", "现场", "演唱會", "演唱会",
}

var kugouASCIIVariantRE = regexp.MustCompile(`(^|[^a-z])(live|remix|instrumental|dj)([^a-z]|$)`)

// pickKugouCandidate 从候选里挑最像原版的那条。以前直接取 cands[0]，
// 同名 live/伴奏 排在前面时会把错误的歌词写进曲库。
func pickKugouCandidate(cands []kugouCandidate) kugouCandidate {
	best := cands[0]
	bestVariant := kugouIsVariant(best.Song)
	for _, c := range cands[1:] {
		if v := kugouIsVariant(c.Song); !v && bestVariant {
			best, bestVariant = c, v
		}
	}
	return best
}

func kugouIsVariant(song string) bool {
	s := strings.ToLower(strings.TrimSpace(song))
	for _, m := range kugouVariantMarkers {
		if strings.Contains(s, m) {
			return true
		}
	}
	return kugouASCIIVariantRE.MatchString(s)
}

func kugouLyricEx(cfg *Runtime, songID string) (string, error) {
	if !ProviderOn(cfg, "kugou") {
		return "", nil
	}
	hash := strings.TrimSpace(songID)
	if hash == "" {
		return "", nil
	}
	cands, err := kugouLyricCandidates(cfg, hash)
	if err != nil {
		return "", err
	}
	if len(cands) == 0 {
		return "", nil
	}
	best := pickKugouCandidate(cands)
	v := url.Values{}
	v.Set("ver", "1")
	v.Set("client", "pc")
	v.Set("id", best.ID)
	v.Set("accesskey", best.AccessKey)
	v.Set("fmt", "lrc")
	v.Set("charset", "utf8")
	body, err := NewClient(cfg).Get(KugouLyricURL+"?"+v.Encode(), kugouHeaders(), "")
	if err != nil {
		return "", err
	}
	var res struct {
		Status  int    `json:"status"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		diagDetail(cfg, LabelKugou, "歌词响应不是合法 JSON："+err.Error())
		return "", fmt.Errorf("酷狗歌词响应不是合法 JSON：%w", err)
	}
	if res.Status != 200 {
		msg := fmt.Sprintf("歌词业务状态 %d（疑似风控或坏响应）", res.Status)
		diagDetail(cfg, LabelKugou, msg)
		return "", fmt.Errorf("酷狗歌词获取失败：%s", msg)
	}
	if res.Content == "" {
		diagDetail(cfg, LabelKugou, "歌词业务状态 200 但 content 为空")
		return "", nil
	}
	if lrc := kugouLRC(res.Content); lrc != "" {
		return lrc, nil
	}
	diagDetail(cfg, LabelKugou, "歌词内容 base64 或正文解析为空")
	return "", nil
}

// kugouSource 只有检索与歌词：无 Cookie、无专辑详情、无封面接口。
// 和酷我一样是 OptIn「缺键即关」，老用户配置里没有 kugou 键时不会被意外启用。
var kugouSource = &Source{
	Name:     "kugou",
	Label:    LabelKugou,
	Aliases:  []string{"酷狗", "kugou", "kugou music"},
	Priority: 4, // 酷我 3 之后、LRCLIB 6 之前
	OptIn:    true,
	On:       func(cfg *Runtime) bool { return ProviderOn(cfg, "kugou") },
	Search:   searchKugou,
	Lyric:    kugouLyricEx,
}

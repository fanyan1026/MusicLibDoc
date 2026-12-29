package provider

// 网易云歌词译文合并与时间戳规范化。
import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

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
func neteaseLyricEx(cfg *Runtime, songID string) (string, error) {
	text, _, err := neteaseLyricTransEx(cfg, songID)
	return text, err
}

// neteaseLyricTransEx 在返回正文的同时说明「这份正文有没有合入平台译文」：
// tlyric 命中就是官方双语歌词，比按字形猜语种可靠。
func neteaseLyricTransEx(cfg *Runtime, songID string) (string, bool, error) {
	var lastErr error
	for _, level := range []string{"1", "3"} {
		v := url.Values{}
		v.Set("id", songID)
		v.Set("lv", level)
		v.Set("kv", "0")
		v.Set("tv", "-1")
		body, err := NewClient(cfg).GetFirstOK(NeteaseURLs("/api/song/lyric?"+v.Encode()), NeteaseHeaders(),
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

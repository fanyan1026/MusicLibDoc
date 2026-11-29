package main

// 歌词内容核对（等值移植 1.8.38 的 core/verify.py）
// 判据与老版一致：字符二元组覆盖率（不是 difflib），阈值 low=0.3 / mid=0.55，
// 只抓得分最高的前 2 个候选正文，相似度一过 mid 立即早退。

import (
	"fmt"
	"math"
	"regexp"
	"strings"
)

var (
	vKeepRe     = regexp.MustCompile(`[\x{4e00}-\x{9fff}0-9a-zA-Z]+`)
	vNoiseRe    = regexp.MustCompile(`(?i)^[（(【\[]?(纯音乐|暂无歌词|instrumental|no lyrics)[)）】\]]?$`)
	vInstrRe    = regexp.MustCompile(`(?i)纯音乐|暂无歌词|无歌词|没有填词|没填词|请欣赏|請欣賞|instrumental|no ?lyrics`)
	vBracketRe  = regexp.MustCompile(`[（(\[【][^）)\]】]*[）)\]】]`)
	vTimeTagRe  = regexp.MustCompile(`\[[^\]]*\]`)
	infoCodesPy = map[string]bool{"instrumental": true}
)

// verifySongKey 等价 verify._song_key：去掉 (Taylor's Version) 这类括注再归一。
func verifySongKey(title string) string {
	base := vBracketRe.ReplaceAllString(title, "")
	if k := normKey(base); k != "" {
		return k
	}
	return normKey(title)
}

// verifyBodyLines 取正文（去抬头、时间轴、空行）。
func verifyBodyLines(text string) []string {
	p := parseText(text)
	var out []string
	for _, e := range p.Entries {
		if t := strings.TrimSpace(e.Text); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// verifyBodyText 把 LRC 或纯正文统一成「一句一行」。
func verifyBodyText(text string) string {
	p := parseText(text)
	if len(p.Entries) > 0 {
		lines := make([]string, 0, len(p.Entries))
		for _, e := range p.Entries {
			if t := strings.TrimSpace(e.Text); t != "" {
				lines = append(lines, t)
			}
		}
		return strings.Join(lines, "\n")
	}
	var lines []string
	for _, ln := range strings.Split(text, "\n") {
		ln = strings.TrimSpace(vTimeTagRe.ReplaceAllString(ln, ""))
		if ln != "" {
			lines = append(lines, ln)
		}
	}
	return strings.Join(lines, "\n")
}

// verifyNormBody 比对用归一化：只留汉字/字母/数字。
func verifyNormBody(text string) string {
	return strings.Join(vKeepRe.FindAllString(strings.ToLower(text), -1), "")
}

// verifyLyricLines 真歌词行：去掉制作名单与纯音乐占位说明。
// 注意：readVerifyBody 返回的是已经去掉时间轴的纯正文，不能再交给
// parseText 解析，否则永远得到 0 行，整首歌会被误判成纯音乐。
func verifyLyricLines(text string) []string {
	var out []string
	for _, ln := range strings.Split(verifyBodyText(text), "\n") {
		t := strings.TrimSpace(ln)
		if t == "" || isCreditLine(t) || vInstrRe.MatchString(t) {
			continue
		}
		out = append(out, t)
	}
	return out
}

func bigrams(s string) map[string]bool {
	out := map[string]bool{}
	r := runes(s)
	if len(r) == 0 {
		return out
	}
	if len(r) == 1 {
		out[s] = true
		return out
	}
	for i := 0; i+1 < len(r); i++ {
		out[r[i]+r[i+1]] = true
	}
	return out
}

// lyricSimilarityPy 等价 verify.similarity：字符二元组交集 / min(两组大小)。
func lyricSimilarityPy(a, b string) float64 {
	na := verifyNormBody(verifyBodyText(a))
	nb := verifyNormBody(verifyBodyText(b))
	if na == "" || nb == "" {
		return 0.0
	}
	if na == nb {
		return 1.0
	}
	ba, bb := bigrams(na), bigrams(nb)
	inter := 0
	for k := range ba {
		if bb[k] {
			inter++
		}
	}
	if inter == 0 {
		return 0.0
	}
	den := len(ba)
	if len(bb) < den {
		den = len(bb)
	}
	return float64(inter) / float64(den)
}

// bodyMentionsPy 正文里出现过某个词（歌名/歌手）→ 加分。
func bodyMentionsPy(text, word string) bool {
	w := verifyNormBody(word)
	if w == "" || len(runes(w)) < 2 {
		return false
	}
	return strings.Contains(verifyNormBody(verifyBodyText(text)), w)
}

func readVerifyBody(rec Obj) string {
	p := str(rec["lrc_path"])
	if p == "" {
		return ""
	}
	raw, err := readRaw(p)
	if err != nil {
		return ""
	}
	return verifyBodyText(detectEncoding(raw).Text)
}

func pyRound(x float64) int {
	return int(math.RoundToEven(x))
}

// checkTrack 等价 verify.check_track（含 status/detail 文案）。
func checkTrack(rec Obj, cfg Obj, limitPer, topN int, low, mid float64) Obj {
	id, name := str(rec["id"]), str(rec["name"])
	base := func(status, detail string, sim float64, source string) Obj {
		return Obj{"id": id, "name": name, "status": status, "detail": detail,
			"sim": sim, "source": source}
	}
	if b, ok := rec["instrumental"].(bool); ok && b {
		return Obj{"id": id, "name": name, "status": "unknown",
			"detail": "纯音乐，无需核对歌词", "sim": 0.0, "source": "", "instrumental": true}
	}
	local := readVerifyBody(rec)
	n := 0
	for _, l := range strings.Split(local, "\n") {
		if strings.TrimSpace(l) != "" {
			n++
		}
	}
	if local == "" || n < 3 {
		return base("unknown", "本地歌词为空或不足 3 句，无法核对", 0, "")
	}
	first := ""
	if lines := strings.Split(strings.TrimSpace(local), "\n"); len(lines) > 0 {
		first = strings.TrimSpace(lines[0])
	}
	if vNoiseRe.MatchString(first) || len(verifyLyricLines(local)) == 0 {
		return Obj{"id": id, "name": name, "status": "unknown",
			"detail": "本地是纯音乐占位歌词（只有制作名单），无需核对", "sim": 0.0,
			"source": "", "instrumental": true}
	}
	if limitPer <= 0 {
		limitPer = 5
	}
	if topN <= 0 {
		topN = 2
	}
	minScore := cfgInt(cfg, "min_match_score")
	if minScore <= 0 {
		minScore = 65
	}
	cands := searchAll(rec, cfg, limitPer)
	type bestT struct {
		sim    float64
		source string
		title  string
		score  float64
	}
	var best *bestT
	tried := 0
	for i := range cands {
		if cands[i].Score < float64(minScore) {
			continue
		}
		if tried >= topN {
			break
		}
		cb := ensureLyric(cfg, &cands[i])
		tried++
		if cb == "" {
			continue
		}
		sim := lyricSimilarityPy(local, cb)
		if bodyMentionsPy(cb, str(rec["title"])) {
			sim = math.Min(1.0, sim+0.05)
		}
		if best == nil || sim > best.sim {
			best = &bestT{sim: sim, source: cands[i].Source, title: cands[i].Title, score: cands[i].Score}
		}
		if sim >= mid {
			break
		}
	}
	if best == nil {
		return base("unknown", fmt.Sprintf("平台没有找到带时间轴的匹配歌词（或匹配度不足 %d）", minScore), 0, "")
	}
	pct := pyRound(best.sim * 100)
	if best.sim < low {
		return base("wrong", fmt.Sprintf("与平台歌词「%s」（%s）相似度仅 %d%%，很可能不是这首歌的歌词",
			best.title, best.source, pct), best.sim, best.source)
	}
	if best.sim < mid {
		return base("warn", fmt.Sprintf("与平台歌词「%s」（%s）相似度 %d%%，疑似版本不同或错配，建议听一遍确认",
			best.title, best.source, pct), best.sim, best.source)
	}
	return base("ok", fmt.Sprintf("与平台歌词「%s」（%s）相似度 %d%%",
		best.title, best.source, pct), best.sim, best.source)
}

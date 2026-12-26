package jobs

// 歌词内容核对（由 1.8.38 的 core/verify.py 演进）
// 判据是字符二元组 Dice 相似度（不是 difflib），阈值 low=0.3 / mid=0.55，
// 只抓得分最高的前 2 个候选正文，相似度一过 mid 立即早退。

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"unicode"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
)

var (
	// 保留所有 Unicode 字母与数字：韩/泰/俄/日文假名歌词过去会被删空，相似度恒为 0。
	vKeepRe    = regexp.MustCompile(`[\p{L}\p{N}]+`)
	vNoiseRe   = regexp.MustCompile(`(?i)^[（(【\[]?(纯音乐|暂无歌词|instrumental|no lyrics)[)）】\]]?$`)
	vInstrRe   = regexp.MustCompile(`(?i)纯音乐|暂无歌词|无歌词|没有填词|没填词|请欣赏|請欣賞|instrumental|no ?lyrics|작사|작곡|연주`)
	vTimeTagRe = regexp.MustCompile(`\[[^\]]*\]`)
)

// verifyBodyText 把 LRC 或纯正文统一成「一句一行」。
func verifyBodyText(text string) string {
	p := core.ParseText(text)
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
	return strings.Join(vKeepRe.FindAllString(strings.ToLower(core.ToSimplified(text)), -1), "")
}

// VerifyLyricLines 真歌词行：去掉制作名单与纯音乐占位说明。
// 注意：ReadVerifyBody 返回的是已经去掉时间轴的纯正文，不能再交给
// parseText 解析，否则永远得到 0 行，整首歌会被误判成纯音乐。
func VerifyLyricLines(text string) []string {
	var out []string
	for _, ln := range strings.Split(verifyBodyText(text), "\n") {
		t := strings.TrimSpace(ln)
		if t == "" || core.IsCreditLine(t) || vInstrRe.MatchString(t) {
			continue
		}
		out = append(out, t)
	}
	return out
}

func bigrams(s string) map[string]bool {
	out := map[string]bool{}
	r := core.Runes(s)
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

// LyricSimilarityPy 比较两份歌词正文的字符二元组覆盖率：交集 / 较大一组的大小。
// 分母必须取较大的一组：取 min 时，几行重复歌词只要被长歌词包含就能拿到 1.0，
// 核对会把完全不同歌的歌词判成「核对通过」。
// 当本地正文以某一种文字为主时，只按该文字与平台正文比较，让平台多出的
// 译文行不参与分母，避免「单语本地歌词 vs 平台双语歌词」被长度差误报错配。
func LyricSimilarityPy(a, b string) float64 {
	na := verifyNormBody(verifyCleanBody(a))
	nb := verifyNormBody(verifyCleanBody(b))
	if na == "" || nb == "" {
		return 0.0
	}
	if na == nb {
		return 1.0
	}
	if dom := dominantScript(na); dom != scriptOther {
		if sa, sb := scriptOnly(na, dom), scriptOnly(nb, dom); sb != "" {
			na, nb = sa, sb
		}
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
	if len(bb) > den {
		den = len(bb)
	}
	return float64(inter) / float64(den)
}

// verifyCleanBody 去掉制作名单、纯音乐占位与广告行后再参与相似度比较；
// 纯文本老歌词与带时间轴歌词走同一口径，避免名单进入分母压低相似度。
func verifyCleanBody(text string) string {
	return strings.Join(VerifyLyricLines(text), "\n")
}

type lyricScript int

const (
	scriptOther lyricScript = iota
	scriptCJK
	scriptLatin
	scriptHangul
	scriptThai
	scriptCyrillic
)

func runeScript(r rune) lyricScript {
	switch {
	case unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r):
		return scriptCJK
	case unicode.Is(unicode.Hangul, r):
		return scriptHangul
	case unicode.Is(unicode.Thai, r):
		return scriptThai
	case unicode.Is(unicode.Cyrillic, r):
		return scriptCyrillic
	case unicode.Is(unicode.Latin, r) || unicode.IsDigit(r):
		return scriptLatin
	default:
		return scriptOther
	}
}

// dominantScript 返回归一化正文的主导文字（不分胜负时返回 scriptOther，
// 保持原有「中英混排不过滤」的行为）。
func dominantScript(s string) lyricScript {
	var counts [6]int
	for _, r := range s {
		if sc := runeScript(r); sc != scriptOther {
			counts[sc]++
		}
	}
	dom, max, tie := scriptOther, 0, false
	for sc := scriptCJK; sc <= scriptCyrillic; sc++ {
		switch {
		case counts[sc] > max:
			dom, max, tie = sc, counts[sc], false
		case counts[sc] == max && counts[sc] > 0:
			tie = true
		}
	}
	if tie {
		return scriptOther
	}
	return dom
}

// scriptOnly 只保留指定文字，其余字符丢弃。
func scriptOnly(s string, want lyricScript) string {
	var b strings.Builder
	for _, r := range s {
		if runeScript(r) == want {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// BodyMentionsPy 正文里出现过某个词（歌名/歌手）→ 加分。
func BodyMentionsPy(text, word string) bool {
	w := verifyNormBody(word)
	if w == "" || len(core.Runes(w)) < 2 {
		return false
	}
	return strings.Contains(verifyNormBody(verifyBodyText(text)), w)
}

func readVerifyBody(rec model.Track, repo library.TrackRepository) (string, error) {
	p := rec.LrcPath
	if p == "" || !repo.LrcPathOK(rec) {
		return "", nil
	}
	raw, err := core.ReadRaw(p)
	if err != nil {
		return "", err
	}
	return verifyBodyText(core.DetectEncoding(raw).Text), nil
}

// ReadVerifyBody 保留给只需要正文的调用方；核对流程必须用 readVerifyBody
// 区分「本地没有歌词」与「歌词读取失败」，后者不能当空歌词处理。
func ReadVerifyBody(rec model.Track, repo library.TrackRepository) string {
	body, _ := readVerifyBody(rec, repo)
	return body
}

func pyRound(x float64) int {
	return int(math.RoundToEven(x))
}

// VerifyResult 是单首歌词内容核对的结论；Instrumental 仅在纯音乐跳过时置位。
type VerifyResult struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	Status       string  `json:"status"`
	Detail       string  `json:"detail"`
	Sim          float64 `json:"sim"`
	Source       string  `json:"source"`
	Instrumental bool    `json:"instrumental,omitempty"`
}

func checkTrackWithRepo(rec model.Track, cfg map[string]any, limitPer, topN int, low, mid float64, repo library.TrackRepository) VerifyResult {
	local, readErr := readVerifyBody(rec, repo)
	if out, ok := verifyLocalPrecheck(rec, cfg, local, readErr); ok {
		return out
	}
	return verifyRemote(rec, cfg, local, limitPer, topN, low, mid)
}

// verifyLocalPrecheck 处理纯音乐、本地歌词读取失败与本地歌词不足三类无需联网的情况。
func verifyLocalPrecheck(rec model.Track, cfg map[string]any, local string, readErr error) (VerifyResult, bool) {
	skipInstr := true
	if v, ok := cfg["verify_skip_instrumental"].(bool); ok {
		skipInstr = v
	}
	if rec.Instrumental && skipInstr {
		out := verifyBase(rec.ID, rec.Name, "unknown",
			"纯音乐（按曲目标记跳过核对；若为误标，可在设置里关闭「核对时跳过纯音乐」）", 0, "")
		out.Instrumental = true
		return out, true
	}
	if readErr != nil {
		return verifyBase(rec.ID, rec.Name, "unknown",
			"读取本地歌词失败，未执行核对："+readErr.Error(), 0, ""), true
	}
	n := 0
	for _, l := range strings.Split(local, "\n") {
		if strings.TrimSpace(l) != "" {
			n++
		}
	}
	if local == "" || n < 3 {
		return verifyBase(rec.ID, rec.Name, "unknown", "本地歌词为空或不足 3 句，无法核对", 0, ""), true
	}
	first := ""
	if lines := strings.Split(strings.TrimSpace(local), "\n"); len(lines) > 0 {
		first = strings.TrimSpace(lines[0])
	}
	if vNoiseRe.MatchString(first) || len(VerifyLyricLines(local)) == 0 {
		out := verifyBase(rec.ID, rec.Name, "unknown", "本地是纯音乐占位歌词（只有制作名单），无需核对", 0, "")
		out.Instrumental = true
		return out, true
	}
	return VerifyResult{}, false
}

func verifyBase(id, name, status, detail string, sim float64, source string) VerifyResult {
	return VerifyResult{ID: id, Name: name, Status: status, Detail: detail,
		Sim: sim, Source: source}
}

func verifyRemote(rec model.Track, cfg map[string]any, local string, limitPer, topN int, low, mid float64) VerifyResult {
	id, name := rec.ID, rec.Name
	if limitPer <= 0 {
		limitPer = 5
	}
	if topN <= 0 {
		topN = 2
	}
	minScore := core.CfgInt(cfg, "min_match_score")
	if minScore <= 0 {
		minScore = 65
	}
	cands := provider.SearchAll(rec.Obj(), cfg, limitPer)
	type bestT struct {
		sim    float64
		source string
		title  string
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
		cb := provider.EnsureLyric(cfg, &cands[i])
		tried++
		if cb == "" {
			continue
		}
		sim := LyricSimilarityPy(local, cb)
		if BodyMentionsPy(cb, rec.Title) {
			sim = math.Min(1.0, sim+0.05)
		}
		if best == nil || sim > best.sim {
			best = &bestT{sim: sim, source: cands[i].Source, title: cands[i].Title}
		}
		if sim >= mid {
			break
		}
	}
	if best == nil {
		return verifyBase(id, name, "unknown", fmt.Sprintf("平台没有找到带时间轴的匹配歌词（或匹配度不足 %d）", minScore), 0, "")
	}
	pct := pyRound(best.sim * 100)
	if best.sim < low {
		return verifyBase(id, name, "wrong", fmt.Sprintf("与平台歌词「%s」（%s）相似度仅 %d%%，很可能不是这首歌的歌词",
			best.title, best.source, pct), best.sim, best.source)
	}
	if best.sim < mid {
		return verifyBase(id, name, "warn", fmt.Sprintf("与平台歌词「%s」（%s）相似度 %d%%，疑似版本不同或错配，建议听一遍确认",
			best.title, best.source, pct), best.sim, best.source)
	}
	return verifyBase(id, name, "ok", fmt.Sprintf("与平台歌词「%s」（%s）相似度 %d%%",
		best.title, best.source, pct), best.sim, best.source)
}

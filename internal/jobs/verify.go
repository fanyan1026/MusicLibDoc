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
	vKeepRe = regexp.MustCompile(`[\p{L}\p{N}]+`)
	// 纯音乐占位说明与韩文制作名单必须分开：韩文角色词要锚定在行首并带冒号或整行，
	// 否则歌词正文里的「연주」「작사」等词会被当成制作名单整行删掉。
	vInstrRe    = regexp.MustCompile(`(?i)纯音乐|暂无歌词|无歌词|没有填词|没填词|请欣赏|請欣賞|instrumental|no ?lyrics`)
	vKoCreditRe = regexp.MustCompile(`^\s*[（(【\[]?\s*(?:작사|작곡|편곡|연주)\s*(?:[:：]|$)`)
	vThanksRe   = regexp.MustCompile(`(?i)^[\s（(【\[]*(谢谢|謝謝|感谢|感謝|thanks?(?:\s+you)?)(?:收听|聆听|欣賞|欣赏|观看)?[）)】\]]*[。.!！~～\s]*$`)
	vTimeTagRe  = regexp.MustCompile(`\[[^\]]*\]`)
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
// 致谢/收听客套行只去掉结尾连续出现的部分；整首只有这类行且没有制作名单/
// 纯音乐占位时保留，避免真实短歌词被清空后误判成纯音乐或“未核对”。
func VerifyLyricLines(text string) []string {
	var out []string
	sawMeta := false
	for _, ln := range strings.Split(verifyBodyText(text), "\n") {
		t := strings.TrimSpace(ln)
		if t == "" {
			continue
		}
		if core.IsCreditLine(t) || vInstrRe.MatchString(t) || vKoCreditRe.MatchString(t) {
			sawMeta = true
			continue
		}
		out = append(out, t)
	}
	// 只有前面已经有不少于 3 行正文时才把结尾致谢/客套行当噪声去掉；
	// 短歌的末行“谢谢”本身就是歌词，截掉会把 3 行歌缩成 2 行短样本。
	cut := len(out)
	for cut > 0 && vThanksRe.MatchString(out[cut-1]) {
		cut--
	}
	if cut < len(out) {
		if cut == 0 {
			// 有制作名单/纯音乐占位，且只剩结尾致谢：当作占位而非真歌词。
			if sawMeta {
				return out[:0]
			}
			// 整首只有“谢谢/感谢”等词且没有占位说明：保留歌词，不当作纯音乐占位清空。
			return out
		}
		// 短歌的末行“谢谢”本身就是歌词，前面不足 3 行正文时不截断。
		if cut < 3 {
			return out
		}
	}
	return out[:cut]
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

// LyricContainmentPy 判断「本地短片段有多少比例出现在平台歌词里」：
// 交集 / 本地二元组数。本地只有 1-2 句时整首覆盖率天然偏低，不能用对称分母
// 误判错配；命中的是本地片段在平台歌词中的包含率。仅用于本地不足 3 句。
func LyricContainmentPy(a, b string) float64 {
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
	if len(ba) == 0 {
		return 0.0
	}
	inter := 0
	for k := range ba {
		if bb[k] {
			inter++
		}
	}
	return float64(inter) / float64(len(ba))
}

// shortSampleSimilarity 对不足 3 句的短样本做保守相似度：
// 只有 1 句时封顶 0.5（避免“我爱你”一句就被包含率算成 1.0）；
// 2 句及以上要求命中数达到 max(2, total/2)（total 为本地 bigram 数），
// 否则封顶；常规样本 total≥4 时等价于“相似度至少 0.5 才不封顶”，
// 极短样本仍靠至少 2 个 bigram 压到 0.5。
func shortSampleSimilarity(a, b string, sampleLines int) float64 {
	sim := LyricContainmentPy(a, b)
	if sampleLines < 2 {
		return math.Min(sim, 0.5)
	}
	matched, total := shortSampleBigramStats(a, b)
	need := 2
	if total/2 > need {
		need = total / 2
	}
	if matched < need {
		return math.Min(sim, 0.5)
	}
	return sim
}

func shortSampleBigramStats(a, b string) (int, int) {
	na := verifyNormBody(verifyCleanBody(a))
	nb := verifyNormBody(verifyCleanBody(b))
	if na == "" || nb == "" {
		return 0, 0
	}
	if dom := dominantScript(na); dom != scriptOther {
		if sa, sb := scriptOnly(na, dom), scriptOnly(nb, dom); sb != "" {
			na, nb = sa, sb
		}
	}
	ba, bb := bigrams(na), bigrams(nb)
	n := 0
	for k := range ba {
		if bb[k] {
			n++
		}
	}
	return n, len(ba)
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
	scriptArabic
	scriptDevanagari
	scriptHebrew
	scriptTotal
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
	case unicode.Is(unicode.Arabic, r):
		return scriptArabic
	case unicode.Is(unicode.Devanagari, r):
		return scriptDevanagari
	case unicode.Is(unicode.Hebrew, r):
		return scriptHebrew
	case unicode.Is(unicode.Latin, r) || unicode.IsDigit(r):
		return scriptLatin
	default:
		return scriptOther
	}
}

// dominantScript 返回归一化正文的主导文字（不分胜负时返回 scriptOther，
// 保持原有「中英混排不过滤」的行为）。
func dominantScript(s string) lyricScript {
	var counts [scriptTotal]int
	for _, r := range s {
		if sc := runeScript(r); sc != scriptOther {
			counts[sc]++
		}
	}
	dom, max, tie := scriptOther, 0, false
	for sc := scriptCJK; sc < scriptTotal; sc++ {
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

// verifyLocalPrecheck 只拦截不进入联网核对的本地情况：纯音乐、读取失败、
// 本地没有有效歌词。只要还有至少 1 句有效歌词就继续核对（不足 3 句走片段
// 包含率并在结果里注明样本较少，不再直接判“无法核对”）。
func verifyLocalPrecheck(rec model.Track, cfg map[string]any, local string, readErr error) (VerifyResult, bool) {
	skipInstr := true
	if v, ok := cfg["verify_skip_instrumental"].(bool); ok {
		skipInstr = v
	}
	if rec.Instrumental && skipInstr {
		out := verifyBase(rec.ID, rec.Name, "unknown",
			"未核对：纯音乐（按曲目标记跳过；若为误标，可在设置里关闭「核对时跳过纯音乐」）", 0, "")
		out.Instrumental = true
		return out, true
	}
	if readErr != nil {
		return verifyBase(rec.ID, rec.Name, "unknown",
			"未核对：读取本地歌词失败："+readErr.Error(), 0, ""), true
	}
	if strings.TrimSpace(local) == "" {
		return verifyBase(rec.ID, rec.Name, "unknown", "未核对：本地没有歌词或歌词为空", 0, ""), true
	}
	if len(VerifyLyricLines(local)) == 0 {
		out := verifyBase(rec.ID, rec.Name, "unknown", "未核对：本地只有纯音乐占位或制作名单，没有有效歌词", 0, "")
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
	sampleLines := len(VerifyLyricLines(local))
	shortSample := sampleLines > 0 && sampleLines < 3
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
		var sim float64
		if shortSample {
			sim = shortSampleSimilarity(local, cb, sampleLines)
		} else {
			sim = LyricSimilarityPy(local, cb)
		}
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
		return verifyBase(id, name, "unknown", fmt.Sprintf("未核对：平台没有找到带时间轴的匹配歌词（或匹配度不足 %d）", minScore), 0, "")
	}
	return verifyVerdict(id, name, best.sim, best.source, best.title, shortSample, sampleLines, low, mid)
}

// verifyVerdict 把相似度映射为通过/建议人工确认/疑似错配，并统一理由前缀。
// 短样本（本地不足 3 句）只做片段包含率，最高只能给 warn：片段命中不代表
// 整首就是同一首歌，必须明确让用户人工确认。
func verifyVerdict(id, name string, sim float64, source, title string, shortSample bool, sampleLines int, low, mid float64) VerifyResult {
	pct := pyRound(sim * 100)
	metric := "相似度"
	shortNote := ""
	if shortSample {
		metric = "片段匹配"
		shortNote = fmt.Sprintf("（本地仅 %d 句，样本较少）", sampleLines)
	}
	if sim < low {
		return verifyBase(id, name, "wrong", fmt.Sprintf("疑似错配：与平台歌词「%s」（%s）%s仅 %d%%%s，很可能不是这首歌的歌词",
			title, source, metric, pct, shortNote), sim, source)
	}
	if shortSample {
		return verifyBase(id, name, "warn", fmt.Sprintf("建议人工确认：与平台歌词「%s」（%s）片段匹配 %d%%%s，样本不足，无法确认整首是否匹配",
			title, source, pct, shortNote), sim, source)
	}
	if sim < mid {
		return verifyBase(id, name, "warn", fmt.Sprintf("建议人工确认：与平台歌词「%s」（%s）%s %d%%%s，可能是版本不同或错配",
			title, source, metric, pct, shortNote), sim, source)
	}
	return verifyBase(id, name, "ok", fmt.Sprintf("通过：与平台歌词「%s」（%s）%s %d%%%s",
		title, source, metric, pct, shortNote), sim, source)
}

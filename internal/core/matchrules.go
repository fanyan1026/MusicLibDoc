package core

// 候选歌词质量评估与多源择优（等值移植 1.8.38 的 core/match.py）

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"sync"
)

var (
	matchNoiseLine = noiseRe
	// 广告/版权整行：这类行即使带时间轴也是推广，不是歌词正文。
	promoLineRe = regexp.MustCompile(`(?i)^(本歌曲来自|未经许可|关注主播|每晚直播|点击收听|版权所有|请勿转载|版权归)`)
	// 平台开头推广行：只认行首平台名，避免误删歌词正文里提到平台名的句子。
	promoPlatformRe = regexp.MustCompile(`(?i)^\s*[（(【\[]?\s*(网易云音乐|qq音乐|酷狗音乐?|酷我音乐?|虾米音乐?)`)
	// 整行只有推广/版本标签（如「独家首发」「试听」「纯音乐」「DJ版」）才丢弃；
	// 正文里出现「翻唱/伴奏/首发/试听/独家/DJ版」等普通词不再按子串误判。
	promoExactRe = regexp.MustCompile(`(?i)^\s*[（(【\[]?\s*(?:(?:(?:独家|新歌|原创)\s*)?(?:首发|首播|试听|预告)(?:\s*版)?|(?:伴奏|纯音乐|dj\s*版|instrumental)(?:\s*版)?)\s*[)）】\]]?\s*[。.!！]?$`)
	lrcTagRe     = regexp.MustCompile(`^\[[^\]]*\]`)
	lrcTimeTagRe = regexp.MustCompile(`^\d{1,3}:\d{2}(?:[.:]\d{1,3})?$`)
)

// promoAdWord 返回无时间轴行命中的推广词；不是推广行返回空串。
// 仅匹配明确的整行推广文案、行首平台名或整行版本标签，不做普通词子串匹配。
func promoAdWord(line string) string {
	t := strings.TrimSpace(line)
	if t == "" {
		return ""
	}
	if w := promoLineRe.FindString(t); w != "" {
		return w
	}
	if m := promoPlatformRe.FindStringSubmatch(t); len(m) > 1 {
		return m[1]
	}
	if m := promoExactRe.FindStringSubmatch(t); len(m) > 0 {
		for i := 1; i < len(m); i++ {
			if strings.TrimSpace(m[i]) != "" {
				return strings.TrimSpace(m[i])
			}
		}
		return t
	}
	return ""
}

var (
	sourcePriorMu sync.RWMutex
	// 平台权重由 provider 装配时按 Source.Priority 注册；core 本身不认识任何平台名。
	// 兜底表与当前三个平台的取值一致，保证库单测/未装配时打分不漂移。
	sourcePriorMap = map[string]float64{"LRCLIB": 6, "网易云": 2, "QQ音乐": 1}
)

// RegisterSourcePriority 登记一个平台在歌词候选择优里的权重（越大越优先）。
// 由 provider 的 init 调用：新增平台只改平台文件，不必回来改这张表。
func RegisterSourcePriority(label string, w float64) {
	if label == "" {
		return
	}
	sourcePriorMu.Lock()
	sourcePriorMap[label] = w
	sourcePriorMu.Unlock()
}

type Quality struct {
	Score      float64
	Sync       bool
	Lines      int
	Coverage   float64
	Last       float64
	Duration   float64
	TailGap    float64
	SecPerLine float64
	Ads        bool
	NoTimeline bool
	Bilingual  bool
	Reasons    []string
}

type Enriched struct {
	Cand        Candidate
	Text        string
	Quality     Quality
	FinalScore  float64
	Reasons     []string
	Recommended bool
}

func Round1(v float64) float64 { return math.RoundToEven(v*10) / 10 }

// Round1NonNeg 一位小数四舍五入，但把负数折叠成 -1 哨兵。
// 无损检测的截止频率/电平类指标里，负数代表「未检出」（-1 是既有协议值），
// 所以这里不能用纯舍入的 Round1：那会把 -0.4 dB 舍成 -0.4 而不是「未检出」。
func Round1NonNeg(f float64) float64 {
	if f < 0 {
		return -1
	}
	return math.Round(f*10) / 10
}
func RoundN(v float64, n int) float64 {
	pow := math.Pow(10, float64(n))
	return math.RoundToEven(v*pow) / pow
}

// lyricJudge 是一份候选歌词的打分过程：解析结果、时长与各分项累加。
type lyricJudge struct {
	p        Parsed
	text     string
	duration float64
	last     float64

	score      float64
	sync       bool
	bilingual  bool
	lines      int
	adsHit     []string
	coverage   float64
	tailGap    float64
	secPerLine float64
	reasons    []string
}

// AnalyzeLyric 等价 match.analyze_lyric。
func AnalyzeLyric(text string, track map[string]any, candDuration float64) Quality {
	j := &lyricJudge{p: ParseText(text), text: text, score: 55.0}
	j.duration = candDuration
	if j.duration <= 0 {
		j.duration = NumOr(track["duration"], 0)
	}
	if len(j.p.Entries) == 0 || !j.p.HasTimeline {
		// 这不是「含广告」，是「没有时间轴」：得分 0、明确淘汰原因。
		return Quality{NoTimeline: true, Reasons: []string{"没有可识别的时间轴"}}
	}
	j.sync = hasEffectiveLyricEntries(j.p)
	if !j.sync {
		j.reasons = append(j.reasons, "没有有效歌词正文")
	}
	j.scoreLines()
	j.penalizeAds()
	j.penalizeNoise()
	j.analyzeTimeline()
	j.checkBilingual()
	j.penalizeRepeats()
	return j.quality()
}

// scoreLines 按行数加减分：行多加分，行过少扣分并写原因。
func (j *lyricJudge) scoreLines() {
	// 行数只统计有效正文：纯音乐占位行不算，否则会先吃「行数≥8 +8」
	// 再在下面被扣 25，评分口径前后矛盾。
	for _, e := range j.p.Entries {
		t := strings.TrimSpace(e.Text)
		if t != "" && !matchNoiseLine.MatchString(t) {
			j.lines++
		}
	}
	if j.lines >= 8 {
		j.score += 8
	} else if j.lines <= 3 {
		j.score -= 15
		j.reasons = append(j.reasons, fmt.Sprintf("歌词行数过少（%d 行）", j.lines))
	}
}

// penalizeAds 推广/噪声音扣分，单次最多扣 20，原因只列前三个词。
func (j *lyricJudge) penalizeAds() {
	j.adsHit = adHits(j.text)
	if len(j.adsHit) == 0 {
		return
	}
	pen := float64(6 * len(j.adsHit))
	if pen > 20 {
		pen = 20
	}
	j.score -= pen
	top := j.adsHit
	if len(top) > 3 {
		top = top[:3]
	}
	j.reasons = append(j.reasons, "含推广/噪声音："+strings.Join(top, "、"))
}

// penalizeNoise 纯音乐占位行扣 25 分，只扣一次。
func (j *lyricJudge) penalizeNoise() {
	for _, e := range j.p.Entries {
		if matchNoiseLine.MatchString(strings.TrimSpace(e.Text)) {
			j.score -= 25
			j.reasons = append(j.reasons, "歌词为纯音乐占位")
			break
		}
	}
}

// analyzeTimeline 按末行与音频时长的关系加减分，并算出覆盖率/行密度。
func (j *lyricJudge) analyzeTimeline() {
	j.last = j.p.Entries[len(j.p.Entries)-1].Start
	if j.duration <= 0 {
		return
	}
	j.coverage = j.last / j.duration
	if j.coverage > 1.2 {
		j.coverage = 1.2
	}
	if j.coverage < 0 {
		// 负 [offset:] 尚未修复时末行可能落在 0 之前；覆盖率按 0 展示和计分，
		// 不能在诊断里写出「-67%」这种负数百分比。
		j.coverage = 0
	}
	j.tailGap = j.duration - j.last
	den := j.lines
	if den < 1 {
		den = 1
	}
	// 每行占多少秒（行密度），不是行间平均间隔。
	j.secPerLine = j.duration / float64(den)
	j.scoreCoverage()
	j.scoreDensity()
}

func (j *lyricJudge) scoreCoverage() {
	switch {
	case j.last > j.duration+15:
		j.score -= 10
		j.reasons = append(j.reasons, fmt.Sprintf("末行超出时长 %.0fs", j.last-j.duration))
	case j.coverage >= 0.55:
		j.score += 12
		pct := j.coverage * 100
		if pct > 100 {
			pct = 100
		}
		j.reasons = append(j.reasons, fmt.Sprintf("时间轴覆盖 %.0f%%", pct))
	case j.coverage < 0.3:
		j.score -= 10
		j.reasons = append(j.reasons, fmt.Sprintf("时间轴仅覆盖 %.0f%%，疑似截断", j.coverage*100))
	}
}

func (j *lyricJudge) scoreDensity() {
	if j.secPerLine >= 2 && j.secPerLine <= 14 {
		j.score += 6
	} else if j.secPerLine < 0.8 {
		j.score -= 5
		j.reasons = append(j.reasons, fmt.Sprintf("平均 %.1fs 一行，时间轴偏密", j.secPerLine))
	}
}

// checkBilingual 同一时间戳出现多行视为双语字幕：组数达到 lines/6（至少 2）才计。
func (j *lyricJudge) checkBilingual() {
	starts := map[float64]bool{}
	dup := 0
	for _, e := range j.p.Entries {
		if starts[e.Start] {
			dup++
		}
		starts[e.Start] = true
	}
	minDup := j.lines / 6
	if minDup < 2 {
		minDup = 2
	}
	j.bilingual = dup >= minDup
	if j.bilingual {
		j.score += 4
		j.reasons = append(j.reasons, fmt.Sprintf("含双语字幕（%d 组）", dup))
	}
}

// penalizeRepeats 连续三行以上相同视为重复抓取，扣 4×行数（上限 15）。
func (j *lyricJudge) penalizeRepeats() {
	var texts []string
	for _, e := range j.p.Entries {
		if e.Text != "" {
			texts = append(texts, NormKey(e.Text))
		}
	}
	run, maxRun := 1, 1
	for i := 1; i < len(texts); i++ {
		if texts[i] != "" && texts[i] == texts[i-1] {
			run++
			if run > maxRun {
				maxRun = run
			}
		} else {
			run = 1
		}
	}
	if maxRun < 3 {
		return
	}
	pen := float64(4 * maxRun)
	if pen > 15 {
		pen = 15
	}
	j.score -= pen
	j.reasons = append(j.reasons, fmt.Sprintf("存在连续重复 %d 行，疑似重复抓取", maxRun))
}

// quality 收口分数并把各分项按展示精度归整。
func (j *lyricJudge) quality() Quality {
	score := j.score
	if score < 0 {
		score = 0
	}
	if score > 100 {
		score = 100
	}
	return Quality{Score: Round1(score), Sync: j.sync, Lines: j.lines,
		Coverage: RoundN(j.coverage, 2), Last: RoundN(j.last, 2), Duration: RoundN(j.duration, 2),
		TailGap: Round1(j.tailGap), SecPerLine: Round1(j.secPerLine), Ads: len(j.adsHit) > 0,
		Bilingual: j.bilingual, Reasons: j.reasons}
}

// TimelineOK 等价 match.timeline_ok：覆盖 ≥60% 或尾部空白 ≤60s，
// 但末行明显晚于音频结束的必须先掐掉。
//
// 旧判定只有「覆盖高 或 尾部空白小」这个或条件：末行远超时长时覆盖率必然
// 被顶到 1.2 的上限、尾部空白是负数也必然「够小」，长混音/串烧/错版本的歌词
// 就这样一路合格。超出 60 秒的余量足够容下版本差异和片尾字幕，再长就不合理。
func TimelineOK(q Quality) bool {
	if q.Duration <= 0 {
		// 时长未知时「末行是否超出音频」无从判断，不能因此判定合格：串烧版歌词
		// 在时长未知的曲目上会被直接按 95 分采用（标签写着单曲、歌词却是整张
		// 专辑的串烧）。这里退回普通打分，不再走直取/满分档。
		return false
	}
	if q.Last > q.Duration+60 {
		return false
	}
	return q.Coverage >= 0.60 || q.TailGap <= 60.0
}

func sourcePrior(source string) float64 {
	sourcePriorMu.RLock()
	defer sourcePriorMu.RUnlock()
	return sourcePriorMap[source]
}

// metaPriorFloor：元数据分低于这个值说明候选可能同名不同曲，
// 此时不再叠加源先验（否则 LRCLIB +6 可能压过元数据正确的其它源）。
const metaPriorFloor = 45.0

func effectivePrior(c Candidate) float64 {
	if c.Score < metaPriorFloor {
		return 0
	}
	return sourcePrior(c.Source)
}

// adHits 只在「正文之外」找推广词：整行推广文案（即使带时间轴），
// 以及没有时间轴的独立行。正文歌词行里出现「翻唱/独家/首发/试听」
// 这类普通词不算广告，避免正常歌词被误扣 6–20 分。
func adHits(text string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(w string) {
		if w == "" || seen[w] {
			return
		}
		seen[w] = true
		out = append(out, w)
	}
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		timed := false
		for strings.HasPrefix(line, "[") {
			m := lrcTagRe.FindString(line)
			if m == "" {
				break
			}
			tag := strings.Trim(m, "[]")
			if lrcTimeTagRe.MatchString(tag) {
				timed = true
			}
			line = strings.TrimSpace(line[len(m):])
		}
		if line == "" {
			continue
		}
		if promoLineRe.MatchString(line) {
			if w := promoLineRe.FindString(line); w != "" {
				add(w)
			}
			continue
		}
		if !timed {
			if w := promoAdWord(line); w != "" {
				add(w)
			}
		}
	}
	return out
}

// combinedFinalScore 把「元数据 0.42 + 歌词质量 0.43」先归一到 100 分刻度，
// 再加源先验和共识分。原公式权重合计只有 0.85，两个 70 分的候选只算 61.5 分，
// 会被默认 65 分阈值误杀。
func CombinedFinalScore(meta, quality, prior, consensus float64) float64 {
	base := (meta*0.42 + quality*0.43) / 0.85
	total := base + prior + consensus
	if total < 0 {
		total = 0
	}
	if total > 100 {
		total = 100
	}
	return total
}

func combinedReasons(c Candidate, q Quality) []string {
	var out []string
	out = append(out, fmt.Sprintf("元数据匹配 %.0f", c.Score))
	if q.Sync {
		out = append(out, fmt.Sprintf("歌词质量 %.0f（%d 行，覆盖 %.0f%%）", q.Score, q.Lines, q.Coverage*100))
	}
	out = append(out, q.Reasons...)
	if p := effectivePrior(c); p != 0 {
		out = append(out, fmt.Sprintf("%s 源可信度 +%d", c.Source, int(p)))
	} else if sourcePrior(c.Source) != 0 {
		out = append(out, fmt.Sprintf("%s 元数据偏低，不计源先验", c.Source))
	}
	return out
}

func HeadKey(text string) string {
	var parts []string
	for _, e := range ParseText(text).Entries {
		if k := NormKey(e.Text); k != "" {
			parts = append(parts, k)
		}
		if len(parts) >= 5 {
			break
		}
	}
	return strings.Join(parts, "")
}

// enrichCandidates 等价 match.enrich：为前 topN 个候选拉正文并评估，多源首句一致给共识分。
func EnrichCandidates(track map[string]any, cands []Candidate, topN int, ensureLyric func(*Candidate) string) []Enriched {
	if topN <= 0 {
		topN = 4
	}
	type key struct {
		src, title, artist string
		dur5               int
	}
	seen := map[key]bool{}
	var uniq []Candidate
	for _, c := range cands {
		k := key{c.Source, NormKey(c.Title), NormKey(c.Artist), int(c.Duration / 5)}
		if seen[k] {
			continue
		}
		seen[k] = true
		uniq = append(uniq, c)
	}
	var enriched []Enriched
	for i, c := range uniq {
		if i >= topN {
			break
		}
		// ensureLyric 由调用方注入；候选自带正文时也可直接缺省。
		text := c.Text
		if ensureLyric != nil {
			text = ensureLyric(&c)
		}
		// 覆盖率必须按本地音频时长算：平台候选是剪辑版/加长版时，
		// 用候选自己的时长会把本来合格的歌词判成覆盖不足。本地时长未知时保持 0，
		// 交给 TimelineOK 判「无法确认」；不能拿候选时长兜底，否则串烧歌词
		// 会被按候选自己的时长算出满覆盖并判合格。
		duration := NumOr(track["duration"], 0)
		q := AnalyzeLyric(text, track, duration)
		enriched = append(enriched, Enriched{Cand: c, Text: text, Quality: q})
	}
	heads := make([]string, len(enriched))
	for i := range enriched {
		if enriched[i].Text != "" {
			heads[i] = HeadKey(enriched[i].Text)
		}
	}
	consensus := map[int]float64{}
	for i, a := range enriched {
		if a.Text == "" {
			continue
		}
		h := heads[i]
		if h == "" {
			continue
		}
		for j, b := range enriched {
			if i == j || b.Text == "" || a.Cand.Source == b.Cand.Source {
				continue
			}
			h2 := heads[j]
			if h2 == "" {
				continue
			}
			ha, hb := Runes(h), Runes(h2)
			n := 20
			if len(ha) < n {
				n = len(ha)
			}
			if len(hb) < n {
				n = len(hb)
			}
			prefixA := strings.Join(ha[:n], "")
			prefixB := strings.Join(hb[:n], "")
			if n > 0 && (prefixA == prefixB || (len(ha) > 20 && prefixB != "" && strings.Contains(h2, prefixA))) {
				consensus[i] += 3
			}
		}
	}
	for i := range enriched {
		enriched[i].FinalScore = Round1(CombinedFinalScore(
			enriched[i].Cand.Score, enriched[i].Quality.Score, effectivePrior(enriched[i].Cand), consensus[i]))
		enriched[i].Reasons = combinedReasons(enriched[i].Cand, enriched[i].Quality)
		if consensus[i] != 0 {
			enriched[i].Reasons = append(enriched[i].Reasons,
				fmt.Sprintf("与其它源交叉一致 +%d", int(consensus[i])))
		}
	}
	for i := 1; i < len(enriched); i++ {
		for j := i; j > 0 && enriched[j].FinalScore > enriched[j-1].FinalScore; j-- {
			enriched[j], enriched[j-1] = enriched[j-1], enriched[j]
		}
	}
	if len(enriched) > 0 {
		enriched[0].Recommended = true
	}
	return enriched
}

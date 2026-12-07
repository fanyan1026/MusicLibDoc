package core

// 候选歌词质量评估与多源择优（等值移植 1.8.38 的 core/match.py）

import (
	"fmt"
	"math"
	"regexp"
	"strings"
)

var (
	adWords = []string{"网易云音乐", "本歌曲来自", "QQ音乐", "酷狗", "酷我", "虾米", "未经许可", "翻唱",
		"关注主播", "每晚直播", "点击收听", "独家", "版权所有", "首发", "试听", "DJ版",
		"伴奏", "纯音乐", " instrumental"}
	matchNoiseLine = regexp.MustCompile(`(?i)^[（(【\[]?(纯音乐|暂无歌词|instrumental|no lyrics)[)）】\]]?$`)
)

var sourcePriorMap = map[string]float64{"LRCLIB": 6, "网易云": 2, "QQ音乐": 1}

type Quality struct {
	Score     float64
	Sync      bool
	Lines     int
	Coverage  float64
	Last      float64
	Duration  float64
	TailGap   float64
	AvgGap    float64
	Ads       bool
	Bilingual bool
	Reasons   []string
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
func RoundN(v float64, n int) float64 {
	pow := math.Pow(10, float64(n))
	return math.RoundToEven(v*pow) / pow
}

// analyzeLyric 等价 match.analyze_lyric。
func AnalyzeLyric(text string, track Obj, candDuration float64) Quality {
	var reasons []string
	p := ParseText(text)
	duration := candDuration
	if duration <= 0 {
		duration = NumOr(track["duration"], 0)
	}
	if len(p.Entries) == 0 {
		return Quality{Ads: true, Reasons: []string{"没有可识别的时间轴"}}
	}
	sync := hasEffectiveLyricEntries(p)
	if !sync {
		reasons = append(reasons, "没有有效歌词正文")
	}
	score := 55.0
	lines := len(p.Entries)
	if lines >= 8 {
		score += 8
	} else if lines <= 3 {
		score -= 15
		reasons = append(reasons, fmt.Sprintf("歌词行数过少（%d 行）", lines))
	}
	var adsHit []string
	for _, w := range adWords {
		if strings.Contains(text, w) {
			adsHit = append(adsHit, w)
		}
	}
	if len(adsHit) > 0 {
		pen := float64(6 * len(adsHit))
		if pen > 20 {
			pen = 20
		}
		score -= pen
		top := adsHit
		if len(top) > 3 {
			top = top[:3]
		}
		reasons = append(reasons, "含推广/噪声音："+strings.Join(top, "、"))
	}
	for _, e := range p.Entries {
		if matchNoiseLine.MatchString(strings.TrimSpace(e.Text)) {
			score -= 25
			reasons = append(reasons, "歌词为纯音乐占位")
			break
		}
	}
	var coverage, avgGap, tailGap float64
	last := p.Entries[len(p.Entries)-1].Start
	if duration > 0 {
		coverage = last / duration
		if coverage > 1.2 {
			coverage = 1.2
		}
		tailGap = duration - last
		den := lines
		if den < 1 {
			den = 1
		}
		avgGap = duration / float64(den)
		if last > duration+15 {
			score -= 10
			reasons = append(reasons, fmt.Sprintf("末行超出时长 %.0fs", last-duration))
		} else if coverage >= 0.55 {
			score += 12
			pct := coverage * 100
			if pct > 100 {
				pct = 100
			}
			reasons = append(reasons, fmt.Sprintf("时间轴覆盖 %.0f%%", pct))
		} else if coverage < 0.3 {
			score -= 10
			reasons = append(reasons, fmt.Sprintf("时间轴仅覆盖 %.0f%%，疑似截断", coverage*100))
		}
		if avgGap >= 2 && avgGap <= 14 {
			score += 6
		} else if avgGap < 0.8 {
			score -= 5
			reasons = append(reasons, fmt.Sprintf("平均 %.1fs 一行，时间轴偏密", avgGap))
		}
	}
	starts := map[float64]bool{}
	dup := 0
	for _, e := range p.Entries {
		if starts[e.Start] {
			dup++
		}
		starts[e.Start] = true
	}
	minDup := lines / 6
	if minDup < 2 {
		minDup = 2
	}
	bilingual := dup >= minDup
	if bilingual {
		score += 4
		reasons = append(reasons, fmt.Sprintf("含双语字幕（%d 组）", dup))
	}
	var texts []string
	for _, e := range p.Entries {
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
	if maxRun >= 3 {
		pen := float64(4 * maxRun)
		if pen > 15 {
			pen = 15
		}
		score -= pen
		reasons = append(reasons, fmt.Sprintf("存在连续重复 %d 行，疑似重复抓取", maxRun))
	}
	if score < 0 {
		score = 0
	}
	if score > 100 {
		score = 100
	}
	return Quality{Score: Round1(score), Sync: sync, Lines: lines,
		Coverage: RoundN(coverage, 2), Last: RoundN(last, 2), Duration: RoundN(duration, 2),
		TailGap: Round1(tailGap), AvgGap: Round1(avgGap), Ads: len(adsHit) > 0,
		Bilingual: bilingual, Reasons: reasons}
}

// timelineOK 等价 match.timeline_ok：覆盖 ≥60% 或尾部空白 ≤60s。
func TimelineOK(q Quality) bool {
	if q.Duration <= 0 {
		return true
	}
	return q.Coverage >= 0.60 || q.TailGap <= 60.0
}

func sourcePrior(source string) float64 { return sourcePriorMap[source] }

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

// combinedScore 等价 match.combined，但使用 100 分刻度的综合分。
func CombinedScore(c Candidate, q Quality) float64 {
	return Round1(CombinedFinalScore(c.Score, q.Score, sourcePrior(c.Source), 0))
}

func combinedReasons(c Candidate, q Quality) []string {
	var out []string
	out = append(out, fmt.Sprintf("元数据匹配 %.0f", c.Score))
	if q.Sync {
		out = append(out, fmt.Sprintf("歌词质量 %.0f（%d 行，覆盖 %.0f%%）", q.Score, q.Lines, q.Coverage*100))
	}
	out = append(out, q.Reasons...)
	if p := sourcePrior(c.Source); p != 0 {
		out = append(out, fmt.Sprintf("%s 源可信度 +%d", c.Source, int(p)))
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
func EnrichCandidates(track Obj, cands []Candidate, cfg Obj, topN int) []Enriched {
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
		// EnsureLyric 由装配层注入；单独跑 core 包时可能为空，用候选自带正文兜底。
		text := c.Text
		if EnsureLyric != nil {
			text = EnsureLyric(cfg, &c)
		}
		// 覆盖率必须按本地音频时长算：平台候选是剪辑版/加长版时，
		// 用候选自己的时长会把本来合格的歌词判成覆盖不足。
		duration := NumOr(track["duration"], 0)
		if duration <= 0 {
			duration = c.Duration
		}
		q := AnalyzeLyric(text, track, duration)
		enriched = append(enriched, Enriched{Cand: c, Text: text, Quality: q})
	}
	consensus := map[int]float64{}
	for i, a := range enriched {
		if a.Text == "" {
			continue
		}
		h := HeadKey(a.Text)
		if h == "" {
			continue
		}
		for j, b := range enriched {
			if i == j || b.Text == "" || a.Cand.Source == b.Cand.Source {
				continue
			}
			h2 := HeadKey(b.Text)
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
			enriched[i].Cand.Score, enriched[i].Quality.Score, sourcePrior(enriched[i].Cand.Source), consensus[i]))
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

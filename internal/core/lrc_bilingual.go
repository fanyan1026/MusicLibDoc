package core

// 双语歌词：制作名单/干扰行识别、中英分行与同行混排切分、配对去重。
import (
	"fmt"
	"math"
	"regexp"
	"strings"
)

var creditsRe = regexp.MustCompile(`(?i)^[（(【\[]?\s*(作词|作曲|编曲|制作人|监制|出品|演唱|和声|吉他|贝斯|鼓|混音|母带|录音|词曲|词|曲|翻译|校对|策划|统筹|发行|版权|人声|器乐|编配|助理|制作|后期|原唱|翻唱|来源|整理)\s*[:：]`)
var requestRe = regexp.MustCompile(`(?i)^[（(【\[]?\s*(OP|SP|OST|主题曲|片头曲|片尾曲|插曲)\s*[:：]`)
var noiseRe = regexp.MustCompile(`^(?:纯音乐|暂无歌词|请欣赏|无歌词)[，,。.、 ]*$`)
var creditWordRe = regexp.MustCompile(`(?i)作词|作曲|编曲|制作|监制|出品|录音|混音|母带|发行|版权|策划|统筹|翻译|校对|助理|后期|钢琴|贝斯|吉他|鼓|弦乐|合成器|打击|和声|合唱|音效|配唱|编写|混声|企划|Studio|Records|Publishing|Engineer|Producer|Composed|Arranger|Arrangement|Composer|Lyricist|Lyrics|Instrument|Mix(?:ing)?\s*Engineer|Mastering|Vocal|Chorus|Guitar|Bass|Drum|Piano|Keyboard|Synthes|Strings`)
var roleRe = regexp.MustCompile(`(?i)Backing|Vocals?|Recorded?\s*By|Recording|Directed|Direction|Design|Photograph|Styling|Make.?Up|Hair|Management|A&R|Marketing|Supervisor|Coordinator|Assisted|Mixed|Mastered|Executive|Producer|Lead|Chorus|Strings|Conductor|Orchestra|Programming|Guitarist|Drummer|Bassist|Keyboardist|Engineer|Editing|Editor|Promotion|Publicity|Legal|Licen`)
var dashRe = regexp.MustCompile(`[：:–—-]`)

func IsCreditLine(text string) bool {
	t := strings.TrimSpace(text)
	if t == "" {
		return false
	}
	if creditsRe.MatchString(t) || requestRe.MatchString(t) {
		return true
	}
	if dashRe.MatchString(t) && creditWordRe.MatchString(t) {
		return true
	}
	fields := strings.Fields(t)
	if len(fields) > 1 && len(fields) <= 6 && !hasCJK(t) && roleRe.MatchString(t) &&
		strings.Trim(t, "*·-—") == t {
		return true
	}
	return false
}

var chantTokens = map[string]bool{}
var chantPhrases = []string{"come on", "say good bye", "goodbye", "try try", "oh yeah", "woo hoo",
	"yeah yeah", "la la", "na na", "oh oh", "hey hey", "let's go", "lets go"}

func init() {
	for _, w := range []string{"la", "laa", "lah", "da", "na", "oh", "ooh", "ah", "eh", "yeah", "yeh",
		"hey", "yo", "woo", "gao", "ya", "ha", "huh", "mm", "mmm", "uh", "di", "do", "re", "mi", "boom", "wow"} {
		chantTokens[w] = true
	}
}

var nonLetters = regexp.MustCompile(`[^A-Za-z' ]+`)

func isMeaningfulLatin(text string) bool {
	t := strings.ToLower(nonLetters.ReplaceAllString(text, " "))
	var words []string
	for _, w := range strings.Fields(t) {
		if !chantTokens[w] {
			words = append(words, w)
		}
	}
	s := strings.Join(words, " ")
	for _, ph := range chantPhrases {
		s = strings.ReplaceAll(s, ph, " ")
	}
	set := map[string]bool{}
	for _, w := range strings.Fields(s) {
		if len(w) > 1 {
			set[w] = true
		}
	}
	return len(set) >= 2
}

const (
	sameTsTol      = 0.06
	bilingualGap   = 0.45
	inlineMin      = 5
	pairCoverMin   = 0.12
	inlineRatioMin = 0.35
	inlineRatioMax = 2.0
	dupTsTol       = sameTsTol
)

func inlineRatioOk(latin, cjk string) bool {
	words := len(latinWordRe.FindAllString(latin, -1))
	chars := len(cjkRe.FindAllString(cjk, -1))
	if words <= 0 {
		return false
	}
	ratio := float64(chars) / (float64(words) * 1.7)
	return ratio >= inlineRatioMin && ratio <= inlineRatioMax
}

var edgeChars = " \t\u3000，,、—–-:：。.!?！？|/／\"'“”‘’()（）[]【】"
var bracketsAnyRe = regexp.MustCompile(`[()（）\[\]【】]`)
var spaceDashRe = regexp.MustCompile(` - `)

func tidyPair(latin, cjk string) (string, string, bool) {
	for i := 0; i < 3; i++ {
		latin = strings.Trim(latin, edgeChars)
		cjk = strings.Trim(cjk, edgeChars)
	}
	if latin == "" || cjk == "" {
		return "", "", false
	}
	if IsCreditLine(latin) || IsCreditLine(cjk) {
		return "", "", false
	}
	if bracketsAnyRe.MatchString(latin) || bracketsAnyRe.MatchString(cjk) {
		return "", "", false
	}
	if spaceDashRe.MatchString(latin) || spaceDashRe.MatchString(cjk) {
		return "", "", false
	}
	if strings.Count(latin, " - ") >= 2 {
		return "", "", false
	}
	if strings.Count(latin, "/") >= 2 && !strings.Contains(latin, " / ") {
		return "", "", false
	}
	return latin, cjk, true
}
func splitInlineBilingual(text string) (string, string, bool) {
	t := strings.TrimSpace(text)
	if t == "" || IsCreditLine(t) || noiseRe.MatchString(t) {
		return "", "", false
	}
	if len(cjkRe.FindAllString(t, -1)) < 4 || len(latinWordRe.FindAllString(t, -1)) < 2 {
		return "", "", false
	}
	for _, sep := range []string{"/", "／", "|", "｜", "—", "–"} {
		if idx := strings.Index(t, sep); idx >= 0 {
			left := strings.TrimSpace(t[:idx])
			right := strings.TrimSpace(t[idx+len(sep):])
			if left == "" || right == "" {
				continue
			}
			if latinOnly(left) && cjkOnly(right) && len(cjkRe.FindAllString(right, -1)) >= 4 {
				return tidyPair(left, right)
			}
			if cjkOnly(left) && latinOnly(right) && len(cjkRe.FindAllString(left, -1)) >= 4 {
				return tidyPair(right, left)
			}
		}
	}
	loc := cjkRe.FindStringIndex(t)
	if loc != nil {
		left := strings.Trim(t[:loc[0]], " ，,、—–-:：。")
		right := strings.TrimSpace(t[loc[0]:])
		if latinOnly(left) && cjkOnly(right) &&
			len(latinWordRe.FindAllString(left, -1)) >= 4 && len(cjkRe.FindAllString(right, -1)) >= 6 {
			return tidyPair(left, right)
		}
	}
	return "", "", false
}

type pair struct {
	idx       int
	Kind      string // ok / order / gap / inline
	latin     string
	cjk       string
	start     float64
	rawStart  float64
	hasRaw    bool
	precision int
}

func bilingualPairs(entries []Entry, gap float64) []pair {
	var out []pair
	n := len(entries)
	dupStarts := 0
	seen := map[float64]bool{}
	for _, e := range entries {
		if seen[e.Start] {
			dupStarts++
		}
		seen[e.Start] = true
	}
	twoLineFile := dupStarts >= MaxInt(3, int(float64(n)*0.2))
	i := 0
	for i < n {
		if IsCreditLine(entries[i].Text) {
			i++
			continue
		}
		a := entries[i]
		var b *Entry
		if i+1 < n {
			b = &entries[i+1]
		}
		var dt float64
		hasB := b != nil && !IsCreditLine(b.Text)
		if hasB {
			dt = b.Start - a.Start
		}
		if hasB && dt >= 0 && dt <= gap {
			if strings.Contains(a.Text, " - ") || strings.Contains(b.Text, " - ") {
				i++
				continue
			}
			if zhLine(a.Text) && enLine(b.Text) {
				if i > 0 && enLine(entries[i-1].Text) &&
					math.Abs(a.Start-entries[i-1].Start) <= sameTsTol && !IsCreditLine(entries[i-1].Text) {
					i++
					continue
				}
				out = append(out, pair{idx: i, Kind: "order", latin: b.Text, cjk: a.Text,
					start: a.Start, rawStart: entryRawTime(a), hasRaw: a.HasRaw, precision: a.Precision})
				i += 2
				continue
			}
			if enLine(a.Text) && zhLine(b.Text) {
				Kind := "ok"
				if dt > sameTsTol {
					Kind = "gap"
				}
				out = append(out, pair{idx: i, Kind: Kind, latin: a.Text, cjk: b.Text,
					start: a.Start, rawStart: entryRawTime(a), hasRaw: a.HasRaw, precision: a.Precision})
				i += 2
				continue
			}
		}
		if !twoLineFile {
			if latin, cjk, ok := splitInlineBilingual(a.Text); ok {
				if isMeaningfulLatin(latin) && inlineRatioOk(latin, cjk) {
					out = append(out, pair{idx: i, Kind: "inline", latin: latin, cjk: cjk,
						start: a.Start, rawStart: entryRawTime(a), hasRaw: a.HasRaw, precision: a.Precision})
					i++
					continue
				}
			}
		}
		i++
	}
	inlineCount := 0
	for _, p := range out {
		if p.Kind == "inline" {
			inlineCount++
		}
	}
	cover := float64(len(out)) / float64(MaxInt(1, n))
	if inlineCount > 0 && (inlineCount < inlineMin || cover < pairCoverMin) {
		var keep []pair
		for _, p := range out {
			if p.Kind != "inline" {
				keep = append(keep, p)
			}
		}
		out = keep
	}
	return out
}
func BilingualProblems(entries []Entry, gap float64) []pair {
	var out []pair
	for _, p := range bilingualPairs(entries, gap) {
		if p.Kind != "ok" {
			out = append(out, p)
		}
	}
	return out
}
func StandardizeBilingualMode(p Parsed, gap float64, mode string) (string, int) {
	if NormalizeBiMode(mode) == "std" {
		return renderParsed(p), 0
	}
	merge := NormalizeBiMode(mode) == "merge"
	raw := p.Entries
	entries := dedupeNearDups(raw, dupTsTol)
	removed := len(raw) - len(entries)
	pairsAll := bilingualPairs(entries, gap)
	pairByIdx := map[int]pair{}
	for _, pp := range pairsAll {
		pairByIdx[pp.idx] = pp
	}
	changed := removed
	var lines []string
	tagOf := func(e Entry) string {
		return fmtTimePrecision(entryRawTime(e), e.Precision)
	}
	pairTag := func(pp pair) string {
		return fmtTimePrecision(pp.start, pp.precision)
	}
	i := 0
	for i < len(entries) {
		if pp, ok := pairByIdx[i]; ok {
			// Kind=="ok" 表示「英文行紧跟中文行、时间差已在容差内」的规范交错写法：
			// 交错模式下原样排一遍等于没改，所以不算改动；但合并模式会把它并成一行，
			// 输出确实变了，必须计数——否则用户选「合并（英文 / 中文同一行）」会得到
			// 一句「无需修改」，最常见的那种双语歌词反而合并不了。
			if pp.Kind != "ok" || merge {
				changed++
			}
			if merge {
				lines = append(lines, fmt.Sprintf("[%s]%s / %s", pairTag(pp),
					strings.TrimSpace(pp.latin), strings.TrimSpace(pp.cjk)))
			} else {
				lines = append(lines, fmt.Sprintf("[%s]%s", pairTag(pp), strings.TrimSpace(pp.latin)))
				lines = append(lines, fmt.Sprintf("[%s]%s", pairTag(pp), strings.TrimSpace(pp.cjk)))
			}
			if pp.Kind == "inline" {
				i++
			} else {
				i += 2
			}
			continue
		}
		if i < len(entries) {
			lines = append(lines, fmt.Sprintf("[%s]%s", tagOf(entries[i]), entries[i].Text))
		}
		i++
	}
	head := renderMetaLines(p)
	return joinLRCLines(append(head, lines...), p.EOL), changed
}
func renderParsed(p Parsed) string {
	head := renderMetaLines(p)
	var lines []string
	for _, e := range p.Entries {
		lines = append(lines, fmt.Sprintf("[%s]%s", entryTimeTag(e), e.Text))
	}
	return joinLRCLines(append(head, lines...), p.EOL)
}
func NormLine(text string) string {
	return strings.ToLower(normLineRe.ReplaceAllString(text, ""))
}
func DuplicateLines(entries []Entry, tol float64) []Entry {
	var out []Entry
	seen := map[string]float64{}
	for _, e := range entries {
		k := NormLine(e.Text)
		if k == "" {
			continue
		}
		if prev, ok := seen[k]; ok && math.Abs(e.Start-prev) <= tol {
			out = append(out, e)
			continue
		}
		seen[k] = e.Start
	}
	return out
}
func dedupeNearDups(entries []Entry, tol float64) []Entry {
	var out []Entry
	seen := map[string]float64{}
	for _, e := range entries {
		k := NormLine(e.Text)
		if k != "" {
			if prev, ok := seen[k]; ok && math.Abs(e.Start-prev) <= tol {
				continue
			}
			seen[k] = e.Start
		}
		out = append(out, e)
	}
	return out
}

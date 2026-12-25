package core

// 两处相似度算法需要精确一致：
//   1) 歌词候选相似度   → difflib.SequenceMatcher(None,a,b).ratio() 语义
//   2) 专辑曲目槽位对齐 → difflib.SequenceMatcher 的 get_matching_blocks() 语义
// 不用 LCS 近似，否则候选排序与槽位对齐会漂移；这里按 CPython difflib 的
// 算法逐行实现（无 junk、autojunk=False）。

import (
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/text/width"
)

type seqMatcher struct {
	a, b []string
	b2j  map[string][]int
}

func newSeqMatcher(a, b []string) *seqMatcher {
	b2j := map[string][]int{}
	for j, s := range b {
		b2j[s] = append(b2j[s], j)
	}
	return &seqMatcher{a: a, b: b, b2j: b2j}
}

// findLongestMatch 等价于 difflib 在「无 junk、autojunk=False」时的实现。
func (m *seqMatcher) findLongestMatch(alo, ahi, blo, bhi int) (int, int, int) {
	besti, bestj, bestsize := alo, blo, 0
	j2len := map[int]int{}
	for i := alo; i < ahi; i++ {
		newj2len := map[int]int{}
		for _, j := range m.b2j[m.a[i]] {
			if j < blo {
				continue
			}
			if j >= bhi {
				break
			}
			k := j2len[j-1] + 1
			newj2len[j] = k
			if k > bestsize {
				besti, bestj, bestsize = i-k+1, j-k+1, k
			}
		}
		j2len = newj2len
	}
	// 无 junk，Python 的向后/向前延展在这里不会发生（相邻元素必然不等），
	// 但保留一版显式延展以贴合原实现（isbjunk 恒 false）。
	for besti > alo && bestj > blo && m.a[besti-1] == m.b[bestj-1] {
		besti--
		bestj--
		bestsize++
	}
	for besti+bestsize < ahi && bestj+bestsize < bhi &&
		m.a[besti+bestsize] == m.b[bestj+bestsize] {
		bestsize++
	}
	return besti, bestj, bestsize
}

func (m *seqMatcher) getMatchingBlocks() [][3]int {
	la, lb := len(m.a), len(m.b)
	type rng struct{ alo, ahi, blo, bhi int }
	queue := []rng{{0, la, 0, lb}}
	var blocks [][3]int
	for len(queue) > 0 {
		r := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		i, j, k := m.findLongestMatch(r.alo, r.ahi, r.blo, r.bhi)
		if k > 0 {
			blocks = append(blocks, [3]int{i, j, k})
			if r.alo < i && r.blo < j {
				queue = append(queue, rng{r.alo, i, r.blo, j})
			}
			if i+k < r.ahi && j+k < r.bhi {
				queue = append(queue, rng{i + k, r.ahi, j + k, r.bhi})
			}
		}
	}
	// 排序后合并相邻块（与 difflib 的收尾一致）
	for pass := 0; pass < 2; pass++ {
		for x := 1; x < len(blocks); x++ {
			for y := x; y > 0 && blocks[y][0] < blocks[y-1][0]; y-- {
				blocks[y], blocks[y-1] = blocks[y-1], blocks[y]
			}
		}
	}
	merged := make([][3]int, 0, len(blocks))
	for _, b := range blocks {
		if n := len(merged); n > 0 {
			p := merged[n-1]
			if p[0]+p[2] == b[0] && p[1]+p[2] == b[1] {
				merged[n-1][2] += b[2]
				continue
			}
		}
		merged = append(merged, b)
	}
	merged = append(merged, [3]int{la, lb, 0})
	return merged
}

func (m *seqMatcher) ratio() float64 {
	matches := 0
	for _, b := range m.getMatchingBlocks() {
		matches += b[2]
	}
	total := len(m.a) + len(m.b)
	if total == 0 {
		return 1.0
	}
	return 2.0 * float64(matches) / float64(total)
}

func Runes(s string) []string {
	out := make([]string, 0, utf8.RuneCountInString(s))
	for _, r := range s {
		out = append(out, string(r))
	}
	return out
}

// pyRatio 等价 difflib.SequenceMatcher(None, a, b).ratio()（按字符）。
func pyRatio(a, b string) float64 {
	return newSeqMatcher(Runes(a), Runes(b)).ratio()
}

// pyBlocks 等价 difflib.SequenceMatcher(None, a, b).get_matching_blocks()（按元素）。
func PyBlocks(a, b []string) [][3]int {
	return newSeqMatcher(a, b).getMatchingBlocks()
}

// 只保留「字母 + ASCII 数字」：这里必须用 \p{L} 而不是列脚本。列成
// 汉字+假名+谚文时，纯俄文/希腊文/泰文标题会被滤成空串，两条完全不同的歌
// 都变空串互相「满分匹配」或恒 0 分（拿不到歌词）。
var allowedCharsRe = regexp.MustCompile(`[\p{L}0-9]+`)

// FoldWidth 把全角字符折成半角（`ＴＯＫＹＯ` → `TOKYO`），与 lrc_meta 的 NormKey
// 同一口径。相似度和关键词检索都必须过它：不折的话全角拉丁标题/艺人跟 ASCII 侧
// 一个字符都对不上，PSim 直接给 0，正确的候选被阈值挡掉。
func FoldWidth(s string) string { return width.Narrow.String(s) }

// simText 是 PSim 的归一链：全角折半角 → 繁转简 → 小写 → 只留字母与 ASCII 数字。
func simText(s string) string {
	s = strings.ToLower(ToSimplified(FoldWidth(s)))
	return strings.Join(allowedCharsRe.FindAllString(s, -1), "")
}

// pSim 在 providers.sim 口径上统一繁简，只留汉字/字母/数字，小写后按 difflib 算比例。
func PSim(a, b string) float64 {
	ja := simText(a)
	jb := simText(b)
	// 过滤后两边都为空（纯符号/数字外的字符被清光）不能算 1.0：这是「都没法
	// 比」，不是「完全一致」。difflib 的 1.0 只保留在 pyRatio 内部。
	if ja == "" && jb == "" {
		return 0
	}
	return pyRatio(ja, jb)
}

var titleBracketRe = regexp.MustCompile(`[\[\(（【]`)
var titleBracketCharsRe = regexp.MustCompile(`[\[\]\(\)（）【】]`)

// titleParts 等价 providers._title_parts：(主标题, 括号里的版本说明)
func titleParts(s string) (string, string) {
	loc := titleBracketRe.FindStringIndex(s)
	if loc == nil {
		return strings.TrimSpace(s), ""
	}
	head := s[:loc[0]]
	rest := s[len(head):]
	return strings.TrimSpace(head), strings.TrimSpace(titleBracketCharsRe.ReplaceAllString(rest, " "))
}

// titleSim 等价 providers._title_sim：主标题 0.6 + 版本说明 0.4。
func TitleSim(a, b string) float64 {
	coreA, restA := titleParts(a)
	coreB, restB := titleParts(b)
	if strings.TrimSpace(coreA) == "" || strings.TrimSpace(coreB) == "" {
		// 主标题为空时不能靠「两边都没有版本说明」白拿版本分（0.4）。
		// 退化为整串比较：空标题对任何非空候选都是 0，纯括号标题仍可互相匹配。
		return PSim(a, b)
	}
	coreS := PSim(coreA, coreB)
	var restS float64
	if restA == "" && restB == "" {
		restS = 1.0
	} else if restA == "" || restB == "" {
		restS = 0.0
	} else {
		restS = PSim(restA, restB)
	}
	return coreS*0.6 + restS*0.4
}

// versionKind 识别括号里的常见版本说明，用于对「录音室版 vs 现场/混音/伴奏」
// 这类明显不同录音的候选追加惩罚。只认版本词，不把普通副标题当版本。
func versionKind(title string) string {
	_, rest := titleParts(title)
	if rest == "" {
		return ""
	}
	low := strings.ToLower(FoldWidth(rest))
	hasWord := func(word string) bool { return hasASCIIWord(low, word) }
	hasAny := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(low, w) {
				return true
			}
		}
		return false
	}
	switch {
	case hasAny("伴奏", "纯音乐", "instrumental", "karaoke", "卡拉ok", "ktv"):
		return "accompaniment"
	case hasWord("remix") || hasAny("混音", "rmx"):
		return "remix"
	case hasWord("live") || hasAny("现场", "演唱会"):
		return "live"
	case hasWord("acoustic") || hasAny("不插电", "unplugged"):
		return "acoustic"
	case hasWord("demo"):
		return "demo"
	case hasWord("cover") || hasAny("翻唱"):
		return "cover"
	}
	return ""
}

// hasASCIIWord 判断 s 中是否出现独立的 ASCII 单词 word。边界按 ASCII
// 字母/数字判断，中文等非 ASCII 字符自然构成边界：Live版 / Live现场 都要能
// 命中 live，而 Alive / Deliver 不能误命中。
func hasASCIIWord(s, word string) bool {
	for from := 0; ; {
		i := strings.Index(s[from:], word)
		if i < 0 {
			return false
		}
		start := from + i
		end := start + len(word)
		if (start == 0 || !isASCIIAlnum(s[start-1])) &&
			(end == len(s) || !isASCIIAlnum(s[end])) {
			return true
		}
		from = start + 1
	}
}

func isASCIIAlnum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

// versionConflict 两个标题的版本标签是否互相冲突：一方带版本词而另一方没有，
// 或双方版本词不同（如 Live vs Remix）。两边都没有版本词不算冲突。
func versionConflict(a, b string) bool {
	va, vb := versionKind(a), versionKind(b)
	if va == "" && vb == "" {
		return false
	}
	return va != vb
}

// feat/ft 必须处于词/括号边界（前面是空白、行首或左括号；后面是点/空白/行尾），
// 不能裸子串匹配：否则 Feather / Feature / Defeat 会被切成 her / ure / De。
var artistSplitRe = regexp.MustCompile(`(?i)[&/,、;]|(?:^|[\s(（\[【]+)(?:feat|ft)(?:\.\s*|\s+|$)`)

var closingBracketOpeners = map[rune]rune{')': '(', '）': '（', ']': '[', '】': '【'}

// trimUnmatchedClosingBracket 去掉因 feat 分隔符吃掉了左括号而落单的右括号，
// 例如 "A (feat. B)" 切出的 "B)" → "B"；本身配对的艺人名（如 "[Alexandros]"）不动。
func trimUnmatchedClosingBracket(s string) string {
	s = strings.TrimSpace(s)
	for s != "" {
		r := []rune(s)
		last := r[len(r)-1]
		open, ok := closingBracketOpeners[last]
		if !ok || strings.Count(s, string(last)) <= strings.Count(s, string(open)) {
			break
		}
		s = strings.TrimSpace(string(r[:len(r)-1]))
	}
	return s
}

// splitArtists 等价 providers._split_artists。
func splitArtists(s string) []string {
	var out []string
	for _, p := range artistSplitRe.Split(s, -1) {
		if t := trimUnmatchedClosingBracket(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

var (
	nameLeadRe = regexp.MustCompile(`^\s*[\[\(]?\d{1,3}[\]\)]?\s*[-\s._]+\s*`)
	audioExtRe = regexp.MustCompile(`(?i)\.(flac|mp3|m4a|m4b|mp4|wav|ape|ogg|oga|opus|aac|wma|asf|dsf|dff|wv|tta)$`)
)

// artistSuffixReCache 缓存「去掉曲名结尾歌手名」的正则。原先在循环体内
// regexp.MustCompile，逐曲逐歌手重复编译；按歌手名做包级缓存后行为不变。
// 上限 4096 条：极端库/导入噪声里的歌手字符串不会让正则缓存无限膨胀。
const artistSuffixReCacheMax = 4096

var artistSuffixReCache = struct {
	sync.Mutex
	items map[string]*regexp.Regexp
}{items: map[string]*regexp.Regexp{}}

func artistSuffixRe(form string) *regexp.Regexp {
	artistSuffixReCache.Lock()
	if re, ok := artistSuffixReCache.items[form]; ok {
		artistSuffixReCache.Unlock()
		return re
	}
	artistSuffixReCache.Unlock()
	// 全角连字符、破折号、间隔号也要认：`歌名－周杰伦` / `歌名·周杰伦`
	// 以前剥不掉，整串会被当成标题参与打分。
	re := regexp.MustCompile(`(?i)\s*[-\s－–—·・]+\s*` + regexp.QuoteMeta(form) + `$`)
	artistSuffixReCache.Lock()
	if len(artistSuffixReCache.items) >= artistSuffixReCacheMax {
		clear(artistSuffixReCache.items)
	}
	artistSuffixReCache.items[form] = re
	artistSuffixReCache.Unlock()
	return re
}

// trackFullTitle 等价 providers.track_full_title：从文件名还原完整曲名。
func trackFullTitle(t map[string]any) string {
	name := Str(t["name"])
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	name = audioExtRe.ReplaceAllString(name, "")
	name = nameLeadRe.ReplaceAllString(name, "")
	for _, a := range splitArtists(Str(t["artist"])) {
		for _, form := range []string{a, ToSimplified(a), ToTraditional(a)} {
			name = artistSuffixRe(form).ReplaceAllString(name, "")
		}
	}
	if s := strings.TrimSpace(name); s != "" {
		return s
	}
	return Str(t["title"])
}

var multiSpaceRe2 = regexp.MustCompile(`\s{2,}`)

// titleVariants 等价 providers.title_variants：短名 + 文件名完整名（最多 2 条）。
func TitleVariants(t map[string]any) []string {
	var out []string
	for _, v := range []string{Str(t["title"]), trackFullTitle(t)} {
		v = strings.TrimSpace(multiSpaceRe2.ReplaceAllString(v, " "))
		if v == "" {
			continue
		}
		dup := false
		for _, x := range out {
			if x == v {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, v)
		}
		if len(out) >= 2 {
			break
		}
	}
	return out
}

// trackSearchVariants 保留原始检索参数；本地含繁体时，再补一组简体参数。
func TrackSearchVariants(t map[string]any) []map[string]any {
	simplified := make(map[string]any, len(t))
	for k, v := range t {
		simplified[k] = v
	}
	changed := false
	for _, k := range []string{"title", "name", "artist", "album"} {
		value := Str(t[k])
		if value == "" {
			continue
		}
		converted := ToSimplified(value)
		if converted != value {
			simplified[k] = converted
			changed = true
		}
	}
	if !changed {
		return []map[string]any{t}
	}
	return []map[string]any{t, simplified}
}

var langTagRe = regexp.MustCompile(`(?i)(mandarin|english|italian|japanese|korean|cantonese|spanish|french|german|portuguese|粤语|国语|普通话|日语|韩语|英文|中文|意大利语)`)

func canonicalLanguage(tag string) string {
	switch strings.ToLower(ToSimplified(strings.TrimSpace(tag))) {
	case "mandarin", "国语", "普通话", "中文":
		return "mandarin"
	case "english", "英文":
		return "english"
	case "italian", "意大利语":
		return "italian"
	case "japanese", "日语":
		return "japanese"
	case "korean", "韩语":
		return "korean"
	case "粤语", "cantonese":
		return "cantonese"
	default:
		return strings.ToLower(strings.TrimSpace(tag))
	}
}

// candDashSepRe 匹配候选标题里的 " - " / " – " 分隔符。
var candDashSepRe = regexp.MustCompile(`\s+[-–—]\s+`)

// stripCandidateArtistSuffix 剥掉候选标题尾部的歌手名（"歌曲 - 歌手" 格式）。
// 只有当分隔符之后的部分与候选歌手或本地歌手高度相似时才剥，避免误伤标题里
// 本来就带 " - " 的歌名（如 "Rock - Roll"）。
func stripCandidateArtistSuffix(title, candArtist, localArtist string) string {
	locs := candDashSepRe.FindAllStringIndex(title, -1)
	if len(locs) == 0 {
		return title
	}
	// 取最后一个分隔符：尾部通常为歌手名。
	loc := locs[len(locs)-1]
	tail := strings.TrimSpace(title[loc[1]:])
	if tail == "" {
		return title
	}
	sim := 0.0
	if candArtist != "" {
		sim = PSim(tail, candArtist)
	}
	if localArtist != "" {
		if v := PSim(tail, localArtist); v > sim {
			sim = v
		}
	}
	if sim >= 0.6 {
		return strings.TrimSpace(title[:loc[0]])
	}
	return title
}

// scoreCandidatePy 等价 providers.score_candidate。
// 权重与语言版惩罚都按 Python：标题 .55 / 艺人 .27 / 时长 .18，分数为百分制。
func ScoreCandidatePy(track map[string]any, c *Candidate) float64 {
	full := ""
	if Str(track["name"]) != "" {
		full = trackFullTitle(track)
	}
	base := Str(track["title"])
	if full != "" && full != Str(track["title"]) {
		base = full
	}
	// 候选标题常写成 "歌曲 - 歌手"（LRCLIB/网易云常见）。比较标题时剥掉尾部的
	// 歌手名，避免歌手名把标题分顶高：本地标题若填成 "Taylor Swift"，候选
	// "Delicate - Taylor Swift"（同专辑另一首）会因含歌手名拿到 0.84 的虚高标题分，
	// 进而靠歌词质量挤进推荐第一位——实测把整张专辑的歌词当成当前这首。
	candTitle := stripCandidateArtistSuffix(c.Title, c.Artist, Str(track["artist"]))
	titleS := TitleSim(base, candTitle)
	artistS := 0.0
	for _, part := range splitArtists(Str(track["artist"])) {
		if v := PSim(part, c.Artist); v > artistS {
			artistS = v
		}
	}
	var durS float64
	dur := NumOr(track["duration"], 0)
	if dur > 0 && c.Duration > 0 {
		diff := dur - c.Duration
		if diff < 0 {
			diff = -diff
		}
		durS = 1.0 - diff/12.0
		if durS < 0 {
			durS = 0
		}
	} else {
		durS = 0.6
	}
	var total float64
	if dur > 0 && c.Duration > 0 {
		total = (titleS*0.55 + artistS*0.27 + durS*0.18) * 100
	} else {
		// 时长缺失时不用固定 0.6 硬塞：按剩余两项重新归一到 100，
		// 避免「时长未知」白丢 0.18*100 的一部分分。
		total = (titleS*0.55 + artistS*0.27) / (0.55 + 0.27) * 100
	}
	localLang := map[string]bool{}
	candLang := map[string]bool{}
	for _, x := range langTagRe.FindAllString(strings.ToLower(ToSimplified(Str(track["title"])+" "+full)), -1) {
		localLang[canonicalLanguage(x)] = true
	}
	for _, x := range langTagRe.FindAllString(strings.ToLower(ToSimplified(c.Title)), -1) {
		candLang[canonicalLanguage(x)] = true
	}
	if len(candLang) > 0 && len(localLang) > 0 {
		overlap := false
		for k := range candLang {
			if localLang[k] {
				overlap = true
				break
			}
		}
		if !overlap {
			total *= 0.7
		}
	}
	// 录音室版标题对 Live/Remix/伴奏 候选：TitleSim 已把版本说明权重压到 0，
	// 但 0.6 的主标题分叠加歌手/时长后仍可能过 65 分线。这里再打 0.8 折，
	// 让版本冲突候选落到阈值以下，避免现场版歌词覆盖录音室版。
	if versionConflict(base, candTitle) {
		total *= 0.8
	}
	// 本地没有语言标签时不惩罚：原版本可能本来就和本地同一语言，
	// 只有「双方都有标签且完全不重叠」才算语言版冲突。
	// Round1 是银行家舍入（半数取偶），与 Python round(x, 1) 一致。
	return Round1(total)
}

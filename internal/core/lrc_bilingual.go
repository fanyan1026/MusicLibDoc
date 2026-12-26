package core

// 双语歌词：制作名单/干扰行识别、中英分行与同行混排切分、配对去重。
import (
	"fmt"
	"math"
	"regexp"
	"strings"

	"golang.org/x/text/unicode/norm"
)

var creditsRe = regexp.MustCompile(`(?i)^[（(【\[]?\s*(作词|作詞|作曲|编曲|編曲|制作人|製作人|监制|監製|出品|演唱|歌手|和声|和聲|吉他|贝斯|貝斯|鼓|混音|母带|母帶|录音|錄音|词曲|詞曲|词|詞|曲|翻译|翻譯|校对|校對|策划|策劃|统筹|統籌|发行|發行|版权|版權|人声|人聲|器乐|器樂|编配|編配|助理|制作|製作|后期|後期|原唱|翻唱|来源|來源|整理|主题曲|主題曲|主题歌|主題歌|片头曲|片頭曲|片尾曲|片尾曲|插曲)\s*[:：]`)
var requestRe = regexp.MustCompile(`(?i)^[（(【\[]?\s*(OP|SP|OST|主题曲|主題曲|主题歌|主題歌|片头曲|片頭曲|片尾曲|插曲)\s*[:：]`)
var noiseRe = regexp.MustCompile(`(?i)^[\s（(【\[]*(?:(?:此歌曲|此曲|本歌曲|这首歌|這首歌)\s*)?(?:为|為)?(?:(?:没有填词的|沒有填詞的)\s*(?:纯音乐|純音樂|音乐|音樂)|(?:纯音乐|純音樂|暂无歌词|暫無歌詞|请欣赏|請欣賞|无歌词|無歌詞|instrumental(?:\s+music)?|no\s+lyrics?))(?:[，,。.、\s]*(?:请?您?欣赏|請?您?欣賞|请欣赏|請欣賞))?[）)】\]]*[。.!！~～\s]*$`)

// 英文制作行只认两种形态：行首角色词 + 分隔符 + 内容，或「角色词 + by/at + 内容」。
// 不能再对任意短句做子串匹配，否则 "I hear the chorus - right now"、
// "Sing the chorus"、"Follow the lead"、"Turn up the bass - yeah" 这些正常歌词
// 都会被当成制作名单剔除；中文也只认 creditsRe 的行首角色 + 冒号。
var enLeadRoleRe = regexp.MustCompile(`(?i)^[（(【\[]?\s*(?:A&R|Backing\s+Vocals?|Lead\s+Vocals?|Vocals?|Record(?:ed)?|Recording|Directed|Direction|Design(?:er)?|Photograph(?:y|er)?|Styling|Make.?Up|Hair|Management|Marketing|Supervisor|Coordinator|Assisted|Mixed|Mastered|Executive\s+Producer|Producer|Lead|Chorus|Strings|Conductor|Orchestra|Programming|Guitarist|Drummer|Bassist|Keyboardist|Engineer(?:ing)?|Editing|Editor|Promotion|Publicity|Legal|Licen[cs]e|Composer|Lyricist|Lyrics?|Arranger|Arrangement|Piano|Keyboards?|Synthesi[sz]ers?|Guitar|Bass|Drums?|Instruments?|Music)\s*(?:[:：]|[-–—]\s*)\s*\S`)
var enRoleByRe = regexp.MustCompile(`(?i)^[（(【\[]?\s*(?:(?:Strings?|Chorus|Vocals?|Guitar|Bass|Drums?|Piano|Keyboards?|Lyrics?|Music|Arrangement|Instruments?)\s+)?(?:A&R|Backing\s+Vocals?|Lead\s+Vocals?|Vocals?|Record(?:ed)?|Directed|Design(?:ed)?|Photograph(?:ed|y|er)?|Assisted|Mixed|Mastered|Executive\s+Producer|Producer|Produced|Composed|Arranged|Written|Performed|Lyrics?|Music|Guitar|Bass|Drums?|Piano|Keyboards?|Strings|Chorus|Engineer(?:ed|ing)?|Instruments?|Arrangement)\s+(?:by|at)\s*[:：]?\s*\S`)

// 假名/谚文：出现就不是中文行。日文汉字全落在 cjkRe 范围内，只靠汉字区
// 判断会把「今日はいい天気」当成中文行，再和英文行合并成「英文 / 日文」。
var kanaRe = regexp.MustCompile(`[\x{3041}-\x{309F}\x{30A1}-\x{30FA}]`)
var hangulRe = regexp.MustCompile(`[\x{1100}-\x{11FF}\x{AC00}-\x{D7A3}]`)

func hasKana(s string) bool   { return kanaRe.MatchString(s) }
func hasHangul(s string) bool { return hangulRe.MatchString(s) }

// 收尾/开场套话：LRC 里经常恰好一行中文一行英文、还写同一时间戳，
// 不排除就会被当成一对译文。
var closingRe = regexp.MustCompile(`(?i)^[\s（(【\[]*(谢谢(收听|观看|欣赏)|感谢(收听|观看|欣赏)|敬请(收听|欣赏)|谢谢大家|thank\s*(s|you)?\s*(for\s*)?(listening|watching))`)

// IsNoiseLine 判断整行是否属于「没有歌词含义」的噪声行（纯音乐提示、收尾套话）。
func IsNoiseLine(text string) bool {
	t := strings.TrimSpace(text)
	if t == "" {
		return true
	}
	return noiseRe.MatchString(t) || closingRe.MatchString(t)
}

// untimedTranslationRe 识别官方译文行；这类行即使正文里带广告词也要保留。
var untimedTranslationRe = regexp.MustCompile(`(?i)^[（(【\[]?\s*(译文|譯文|translation)\s*[:：]`)

// isAdLine 判断无时间轴行是否属于平台广告/版权推广行。
func isAdLine(text string) bool {
	t := strings.TrimSpace(text)
	if promoLineRe.MatchString(t) {
		return true
	}
	low := strings.ToLower(t)
	for _, w := range adWords {
		if strings.Contains(low, strings.ToLower(w)) {
			return true
		}
	}
	return false
}

// keepUntimedLine 决定无时间轴正文是否保留：译文行优先保留；其余丢弃
// 纯音乐占位、制作名单与广告推广行。
func keepUntimedLine(text string) bool {
	t := strings.TrimSpace(text)
	if untimedTranslationRe.MatchString(t) {
		return true
	}
	return !IsNoiseLine(t) && !IsCreditLine(t) && !isAdLine(t)
}

// pinyinSyllables 是汉语拼音音节表：用它判定「拉丁行其实是拼音/罗马音」。
// 拼音是逐字转写，音节数和汉字数基本一一对应，这是和英文译文的关键区别。
var pinyinSyllables = map[string]bool{}

var englishCommon = map[string]bool{
	"i": true, "you": true, "me": true, "my": true, "we": true, "he": true, "she": true, "it": true,
	"is": true, "are": true, "am": true, "be": true, "was": true, "were": true, "the": true,
	"a": true, "an": true, "and": true, "or": true, "of": true, "to": true, "in": true, "on": true,
	"at": true, "do": true, "does": true, "not": true, "no": true, "so": true, "if": true,
	"but": true, "for": true, "with": true, "this": true, "that": true, "these": true, "those": true,
	"what": true, "when": true, "where": true, "why": true, "how": true, "can": true, "will": true,
	"would": true, "should": true, "could": true, "love": true, "like": true, "all": true, "just": true,
	"get": true, "got": true, "go": true, "gone": true, "come": true, "away": true,
	"here": true, "there": true, "now": true, "then": true, "time": true, "day": true, "night": true,
}

func init() {
	for _, s := range strings.Fields(`a ai an ang ao ba bai ban bang bao bei ben beng bi bian biao bie bin bing bo bu
		ca cai can cang cao ce cen ceng cha chai chan chang chao che chen cheng chi chong chou chu chua chuai
		chuan chuang chui chun chuo ci cong cou cu cuan cui cun cuo da dai dan dang dao de dei deng di dian
		diao die ding diu dong dou du duan dui dun duo e ei en eng er fa fan fang fei fen feng fo fou fu
		ga gai gan gang gao ge gei gen geng gong gou gu gua guai guan guang gui gun guo ha hai han hang hao
		he hei hen heng hong hou hu hua huai huan huang hui hun huo ji jia jian jiang jiao jie jin jing
		jiong jiu ju juan jue jun ka kai kan kang kao ke ken keng kong kou ku kua kuai kuan kuang kui kun
		kuo la lai lan lang lao le lei leng li lia lian liang liao lie lin ling liu long lou lu luan lun
		luo lv lve ma mai man mang mao me mei men meng mi mian miao mie min ming miu mo mou mu na nai nan
		nang nao ne nei nen neng ni nian niang niao nie nin ning niu nong nou nu nuan nuo nv nve o ou pa
		pai pan pang pao pei pen peng pi pian piao pie pin ping po pou pu qi qia qian qiang qiao qie qin
		qing qiong qiu qu quan que qun ran rang rao re ren reng ri rong rou ru rua ruan rui run ruo sa
		sai san sang sao se sen seng sha shai shan shang shao she shei shen sheng shi shou shu shua shuai
		shuan shuang shui shun shuo si song sou su suan sui sun suo ta tai tan tang tao te teng ti tian
		tiao tie ting tong tou tu tuan tui tun tuo wa wai wan wang wei wen weng wo wu xi xia xian
		xiang xiao xie xin xing xiong xiu xu xuan xue xun ya yan yang yao ye yi yin ying yo yong you
		yu yuan yue yun za zai zan zang zao ze zei zen zeng zha zhai zhan zhang zhao zhe zhei zhen
		zheng zhi zhong zhou zhu zhua zhuai zhuan zhuang zhui zhun zhuo zi zong zou zu zuan zui zun zuo`) {
		pinyinSyllables[s] = true
	}
}

var latinTokenRe = regexp.MustCompile(`[A-Za-z']+`)

// isRomanizationPair 判断「拉丁行 + 中文行」是不是拼音/罗马音转写，而不是译文。
// 条件收紧到「每个音节都是合法拼音、音节数与汉字数接近、且不含常见英文词」，
// 宁可漏判成译文（只是多一条提示），也不要把真译文当成拼音排除掉。
func isRomanizationPair(latin, cjk string) bool {
	tokens := latinTokenRe.FindAllString(latin, -1)
	if len(tokens) < 2 {
		return false
	}
	chars := len(cjkRe.FindAllString(cjk, -1))
	if chars < 2 || len(tokens) > chars*2 || chars > len(tokens)*2 {
		return false
	}
	for _, w := range tokens {
		w = strings.ToLower(strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' || r == '\'' {
				return -1
			}
			return r
		}, w))
		if englishCommon[w] || !pinyinSyllables[w] {
			return false
		}
	}
	return true
}

func IsCreditLine(text string) bool {
	t := strings.TrimSpace(text)
	if t == "" {
		return false
	}
	if creditsRe.MatchString(t) || requestRe.MatchString(t) {
		return true
	}
	if hasCJK(t) {
		return false
	}
	return enLeadRoleRe.MatchString(t) || enRoleByRe.MatchString(t)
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
	BilingualGap   = 0.45
	inlineMin      = 5
	pairCoverMin   = 0.12
	inlineRatioMin = 0.35
	inlineRatioMax = 2.0
	DupTsTol       = sameTsTol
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
	if t == "" || IsCreditLine(t) || IsNoiseLine(t) {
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
		if IsCreditLine(entries[i].Text) || IsNoiseLine(entries[i].Text) {
			i++
			continue
		}
		a := entries[i]
		var b *Entry
		if i+1 < n {
			b = &entries[i+1]
		}
		var dt float64
		hasB := b != nil && !IsCreditLine(b.Text) && !IsNoiseLine(b.Text)
		if hasB {
			dt = b.Start - a.Start
		}
		if hasB && dt >= 0 && dt <= gap {
			if strings.Contains(a.Text, " - ") || strings.Contains(b.Text, " - ") {
				i++
				continue
			}
			if zhLine(a.Text) && enLine(b.Text) {
				// 拼音/罗马音转写不是译文，排除掉（否则整理后变成「拼音 / 中文」）。
				if isRomanizationPair(b.Text, a.Text) {
					i++
					continue
				}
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
				if isRomanizationPair(a.Text, b.Text) {
					i++
					continue
				}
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
				if !isRomanizationPair(latin, cjk) && isMeaningfulLatin(latin) && inlineRatioOk(latin, cjk) {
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
	raw := shiftEntriesNonNegative(p.Entries)
	entries, prefix := dedupeNearDupsMapped(raw, DupTsTol)
	changed := len(raw) - len(entries)
	untimed := remapUntimed(p.Untimed, prefix)
	lines, added := renderBilingualLines(entries, bilingualPairIndex(entries, gap), merge, untimed)
	changed += added
	head := renderMetaLines(p)
	return joinLRCLines(append(head, lines...), p.EOL), changed
}

// bilingualPairIndex 找出真正要处理的配对，并剔除三语组。
// 三语组保护：一对中英之后紧跟同时间戳的第三种文字（假名/谚文）时整组跳过，
// 否则整理出来是「一半合并、一半分行」的混合文件，比不整理更难读。
func bilingualPairIndex(entries []Entry, gap float64) map[int]pair {
	pairsAll := bilingualPairs(entries, gap)
	pairByIdx := map[int]pair{}
	skipIdx := map[int]bool{}
	for _, pp := range pairsAll {
		next := pp.idx + 1
		if pp.Kind != "inline" {
			next = pp.idx + 2
		}
		if next < len(entries) && math.Abs(entries[next].Start-pp.start) <= sameTsTol &&
			(hasKana(entries[next].Text) || hasHangul(entries[next].Text)) {
			skipIdx[pp.idx] = true
		}
	}
	for _, pp := range pairsAll {
		if !skipIdx[pp.idx] {
			pairByIdx[pp.idx] = pp
		}
	}
	return pairByIdx
}

// renderBilingualLines 按配对结果重排歌词行，返回新行与「实际改动条数」。
// untimed 是无时间标签的断行（如官方译文），按绑定位置原样插回。
func renderBilingualLines(entries []Entry, pairByIdx map[int]pair, merge bool, untimed []UntimedLine) ([]string, int) {
	changed := 0
	var lines []string
	leading, trail := bucketUntimedByEntry(untimed, len(entries))
	lines = append(lines, leading...)
	tagOf := func(e Entry) string {
		return fmtTimePrecision(entryRawTime(e), e.Precision)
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
			tag := fmtTimePrecision(pp.start, pp.precision)
			if merge {
				lines = append(lines, fmt.Sprintf("[%s]%s / %s", tag,
					strings.TrimSpace(pp.latin), strings.TrimSpace(pp.cjk)))
			} else {
				lines = append(lines, fmt.Sprintf("[%s]%s", tag, strings.TrimSpace(pp.latin)))
				lines = append(lines, fmt.Sprintf("[%s]%s", tag, strings.TrimSpace(pp.cjk)))
			}
			consume := 2
			if pp.Kind == "inline" {
				consume = 1
			}
			for k := i; k < i+consume && k < len(entries); k++ {
				lines = append(lines, trail[k]...)
			}
			i += consume
			continue
		}
		lines = append(lines, fmt.Sprintf("[%s]%s", tagOf(entries[i]), entries[i].Text))
		lines = append(lines, trail[i]...)
		i++
	}
	return lines, changed
}
func renderParsed(p Parsed) string {
	head := renderMetaLines(p)
	entries := shiftEntriesNonNegative(p.Entries)
	leading, trail := bucketUntimedByEntry(p.Untimed, len(entries))
	lines := append([]string{}, leading...)
	for i, e := range entries {
		lines = append(lines, fmt.Sprintf("[%s]%s", entryTimeTag(e), e.Text))
		lines = append(lines, trail[i]...)
	}
	return joinLRCLines(append(head, lines...), p.EOL)
}
func NormLine(text string) string {
	return strings.ToLower(normLineRe.ReplaceAllString(norm.NFC.String(text), ""))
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

// dedupeNearDupsMapped 在去重时返回 prefix：prefix[i] 表示原前 i 条里保留了几条，
// 供 remapUntimed 保持无时间行绑定关系。
func dedupeNearDupsMapped(entries []Entry, tol float64) ([]Entry, []int) {
	var out []Entry
	prefix := make([]int, len(entries)+1)
	seen := map[string]float64{}
	for i, e := range entries {
		k := NormLine(e.Text)
		keep := true
		if k != "" {
			if prev, ok := seen[k]; ok && math.Abs(e.Start-prev) <= tol {
				keep = false
			} else {
				seen[k] = e.Start
			}
		}
		if keep {
			out = append(out, e)
			prefix[i+1] = prefix[i] + 1
		} else {
			prefix[i+1] = prefix[i]
		}
	}
	return out, prefix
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

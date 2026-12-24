// Package naming 提供路径命名、安全清理与格式化规则。
package naming

// 专辑名/数字的纯字符串规范化。这里不依赖扫描、媒体或存储，扫描、平台检索
// 都可以复用，避免 provider 为了两个纯函数反向依赖 scan。

import (
	"fmt"
	"regexp"
	"strings"
)

var noiseWords = []string{"flac", "ape", "wav", "mp3", "320k", "128k", "无损", "分轨", "整轨", "原抓",
	"cd", "disc", "disk", "dvd", "remaster", "remastered", "deluxe", "edition",
	"首版", "再版", "复刻", "高音质", "完整版", "典藏版", "收藏版", "官方版",
	"专辑", "album", "ost", "ep", "豪华版", "限定版", "特别版", "纪念版"}

var (
	yearInBracket  = regexp.MustCompile(`(?:19|20)\d{2}`)
	oneTwoDigitRe  = regexp.MustCompile(`^\d{1,2}$`)
	bracketNoiseRe = regexp.MustCompile(`[\[(（【]([^\[\]【】]{1,24})[\])）】]`)
	trailDigitsRe  = regexp.MustCompile(`[\s\-_·]+(?:19|20)\d{2}(?:\s*年)?\s*$`)
	leadDigitsRe   = regexp.MustCompile(`^\s*(?:(?:19|20)\d{2}\s*年\s*[\-_.·、]?|(?:19|20)\d{2}\s*[\-_.·、])\s*`)
	trailNoiseRe   = regexp.MustCompile(`(?i)[\s\-_·\[(（【]+(?:` + strings.Join(quoteAll(noiseWords), "|") + `)[\s\])）】]*$`)
	multiSpaceRe   = regexp.MustCompile(`\s{2,}`)
)

func quoteAll(ws []string) []string {
	out := make([]string, len(ws))
	for i, w := range ws {
		out[i] = regexp.QuoteMeta(w)
	}
	return out
}

// bracketSubstringNoise 是允许按子串判断的噪声词：组合词（DeluxeEdition）
// 或本身足够长不会误伤版本名的词。其余短英文词必须整词匹配，
// 否则 (Reprise)/(Step)/(Lost)/(Ghost)/(Disco) 会被 ep/ost/disc 子串误删。
var bracketSubstringNoise = map[string]bool{
	"deluxe": true, "edition": true, "remaster": true, "remastered": true,
}

func isASCIIWord(w string) bool {
	for i := 0; i < len(w); i++ {
		if w[i] >= 0x80 {
			return false
		}
	}
	return true
}

func asciiWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
}

// containsWholeWord 判断 ASCII 词 w 是否以独立词出现在 low 中（前后不是字母/数字）。
func containsWholeWord(low, w string) bool {
	for start := 0; ; {
		i := strings.Index(low[start:], w)
		if i < 0 {
			return false
		}
		i += start
		before := i == 0 || !asciiWordByte(low[i-1])
		end := i + len(w)
		after := end == len(low) || !asciiWordByte(low[end])
		if before && after {
			return true
		}
		start = i + 1
	}
}

func bracketNoise(low string) bool {
	for _, w := range noiseWords {
		if !isASCIIWord(w) || bracketSubstringNoise[w] {
			if strings.Contains(low, w) {
				return true
			}
			continue
		}
		if containsWholeWord(low, w) {
			return true
		}
	}
	return false
}

func CleanAlbumName(name string) string {
	s := strings.TrimSpace(name)
	prev := "\x00"
	for prev != s {
		prev = s
		s = leadDigitsRe.ReplaceAllString(s, "")
		s = bracketNoiseRe.ReplaceAllStringFunc(s, func(m string) string {
			inner := strings.TrimSpace(bracketNoiseRe.FindStringSubmatch(m)[1])
			low := strings.ToLower(inner)
			if yearInBracket.MatchString(inner) {
				return " "
			}
			if bracketNoise(low) {
				return " "
			}
			if oneTwoDigitRe.MatchString(inner) {
				return " "
			}
			return m
		})
		s = trailNoiseRe.ReplaceAllString(s, "")
		s = trailDigitsRe.ReplaceAllString(s, "")
	}
	s = multiSpaceRe.ReplaceAllString(s, " ")
	s = strings.TrimSpace(strings.Trim(s, " -_·[]【】"))
	// 结尾 Trim 不能无条件吃掉圆括号：版本名 "1989 (Taylor's Version)"
	// 的右括号一旦被削掉就变成 "1989 (Taylor's Version"，平台检索会失配。
	// 只有当右括号落单（没有配对的左括号）时才当作噪声去掉。
	for strings.HasSuffix(s, ")") && strings.Count(s, ")") > strings.Count(s, "(") {
		s = strings.TrimSpace(strings.TrimSuffix(s, ")"))
	}
	for strings.HasSuffix(s, "）") && strings.Count(s, "）") > strings.Count(s, "（") {
		s = strings.TrimSpace(strings.TrimSuffix(s, "）"))
	}
	return s
}

var cjkDigits = map[string]int{"零": 0, "一": 1, "二": 2, "三": 3, "四": 4, "五": 5, "六": 6, "七": 7, "八": 8, "九": 9}
var cjkSeqRe = regexp.MustCompile(`[零一二三四五六七八九十]{1,4}`)

func NumeralToDigits(s string) string {
	return cjkSeqRe.ReplaceAllStringFunc(s, func(m string) string {
		if !strings.Contains(m, "十") {
			return m
		}
		left, right, _ := strings.Cut(m, "十")
		tens := 1
		if left != "" {
			v, ok := cjkDigits[left]
			if !ok {
				return m
			}
			tens = v
		}
		ones := 0
		if right != "" {
			v, ok := cjkDigits[right]
			if !ok {
				return m
			}
			ones = v
		}
		return fmt.Sprintf("%d", tens*10+ones)
	})
}

// NormArtistKey 给艺人名做映射表查找用的归一：忽略大小写、空格与常见标点。
// 地区清单、别名表和整理规则必须共用同一口径，否则同一个艺人会生成两个 key。
func NormArtistKey(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	for _, r := range s {
		switch r {
		case ' ', '\t', '-', '–', '—', '.', '·', '\'', '"', '(', ')', '[', ']':
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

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
			for _, w := range noiseWords {
				if strings.Contains(low, w) {
					return " "
				}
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

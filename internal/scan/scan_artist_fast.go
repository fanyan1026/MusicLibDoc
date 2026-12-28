package scan

import (
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// parseArtistSimple 处理不含任何分隔符/合作关键词的常见艺人名，跳过两次
// 正则 Split 与空串循环；只要可能命中 featCutRe/artistSepRe 就返回 false 走原路径。
func parseArtistSimple(raw string) (ArtistInfo, bool) {
	if artistNeedsRegex(raw) {
		return ArtistInfo{}, false
	}
	main := strings.Trim(raw, " \t-—_·")
	if main == "" {
		main = raw
	}
	mainKey := core.NormKey(main)
	if variousNames[mainKey] {
		return ArtistInfo{"群星", core.NormKey("群星"), raw, []string{}, "various", 0}, true
	}
	if otherNames[mainKey] {
		main = "其他"
		mainKey = core.NormKey(main)
	}
	kind := "normal"
	if main == "群星" {
		kind = "various"
	} else if main == "其他" {
		kind = "other"
	}
	return ArtistInfo{main, mainKey, raw, []string{}, kind, 0}, true
}

func artistNeedsRegex(raw string) bool {
	if strings.ContainsAny(raw, "&/,;+、＋，") || hasArtistSpaceX(raw) {
		return true
	}
	for _, kw := range []string{"feat", "ft", "with"} {
		if containsFoldASCII(raw, kw) {
			return true
		}
	}
	for _, kw := range []string{"合唱", "伴唱", "和声", "助唱"} {
		if strings.Contains(raw, kw) {
			return true
		}
	}
	return false
}

func hasArtistSpaceX(s string) bool {
	isSpace := func(c byte) bool {
		return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
	}
	for i := 1; i+1 < len(s); i++ {
		if (s[i] == 'x' || s[i] == 'X') && isSpace(s[i-1]) && isSpace(s[i+1]) {
			return true
		}
	}
	return false
}

func containsFoldASCII(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		match := true
		for j := 0; j < len(sub); j++ {
			c := s[i+j]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != sub[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// ArtistNormKey 先做繁转简再归一，保证「張學友」和「张学友」落到同一个 key。
// 再统一常见乐队后缀和英文冠词：「黑豹 / 黑豹乐队」「Beyond / The Beyond」
// 会落到同一个 key。中英文名、艺名这种字面完全无关的写法没有可靠规律，
// 只能靠 config.json 里的 artist_aliases 手工合并。
func ArtistNormKey(s string) string {
	s = strings.TrimSpace(s)
	var k string
	if ascii, ok := asciiArtistKey(s); ok {
		k = ascii
	} else {
		k = groupKey(core.ToSimplified(s))
	}
	for {
		changed := false
		if strings.HasPrefix(k, "the") && len([]rune(k)) > 3 {
			k = strings.TrimPrefix(k, "the")
			changed = true
		}
		for _, suffix := range []string{"乐队组合", "乐团组合", "合唱团", "乐队", "乐团", "组合", "band", "group", "orchestra"} {
			// 去掉后缀后至少留两个字符：否则「信乐团」会归一成「信」，
			// 与苏见信的艺名「信」撞车，乐团和主唱再也分不开。
			if strings.HasSuffix(k, suffix) && len([]rune(k)) > len([]rune(suffix))+1 {
				k = strings.TrimSuffix(k, suffix)
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	return k
}

// asciiArtistKey 跳过 ASCII 文本的繁转简与正则：等价于 groupKey(s) 只保留小写字母和数字。
func asciiArtistKey(s string) (string, bool) {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return "", false
		}
	}
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			out = append(out, c)
		}
	}
	return string(out), true
}

package core

// 繁简转换：直接复用 Python 版打包的 zhconv 词典（MediaWiki 转换表），
// 用最大正向匹配实现，和 Python 版结果一致。

import (
	"embed"
	"encoding/json"
	"strings"
	"sync"
)

//go:embed assets/zhcdict.json
var zhFS embed.FS

type zhDict struct {
	zh2Hans  map[string]string
	zh2Hant  map[string]string
	zh2CN    map[string]string
	zh2TW    map[string]string
	zh2HK    map[string]string
	zh2SG    map[string]string
	simpOnly map[string]bool
	tradOnly map[string]bool
	prefixMu sync.Mutex
	prefixes map[string]map[string]bool // locale -> 所有词前缀
}

var (
	zhOnce sync.Once
	zhData *zhDict
)

func loadZH() *zhDict {
	zhOnce.Do(func() {
		d := &zhDict{}
		b, err := zhFS.ReadFile("assets/zhcdict.json")
		if err != nil {
			zhData = d
			return
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(b, &raw); err != nil {
			zhData = d
			return
		}
		get := func(k string) map[string]string {
			m := map[string]string{}
			if v, ok := raw[k]; ok {
				_ = json.Unmarshal(v, &m)
			}
			return m
		}
		d.zh2Hans = get("zh2Hans")
		d.zh2Hant = get("zh2Hant")
		d.zh2CN = get("zh2CN")
		d.zh2TW = get("zh2TW")
		d.zh2HK = get("zh2HK")
		d.zh2SG = get("zh2SG")
		d.simpOnly = map[string]bool{}
		d.tradOnly = map[string]bool{}
		var arr []string
		if v, ok := raw["SIMPONLY"]; ok {
			_ = json.Unmarshal(v, &arr)
			for _, s := range arr {
				d.simpOnly[s] = true
			}
		}
		arr = nil
		if v, ok := raw["TRADONLY"]; ok {
			_ = json.Unmarshal(v, &arr)
			for _, s := range arr {
				d.tradOnly[s] = true
			}
		}
		d.prefixes = map[string]map[string]bool{}
		zhData = d
	})
	return zhData
}

func (d *zhDict) dictFor(locale string) map[string]string {
	switch locale {
	case "zh-hans", "zh-cn", "zh-sg", "zh-my":
		if locale == "zh-hans" {
			return d.zh2Hans
		}
		out := map[string]string{}
		for k, v := range d.zh2Hans {
			out[k] = v
		}
		if locale == "zh-cn" {
			for k, v := range d.zh2CN {
				out[k] = v
			}
		}
		if locale == "zh-sg" || locale == "zh-my" {
			for k, v := range d.zh2SG {
				out[k] = v
			}
		}
		return out
	case "zh-hant":
		return d.zh2Hant
	case "zh-tw":
		out := map[string]string{}
		for k, v := range d.zh2Hant {
			out[k] = v
		}
		for k, v := range d.zh2TW {
			out[k] = v
		}
		return out
	case "zh-hk", "zh-mo":
		out := map[string]string{}
		for k, v := range d.zh2Hant {
			out[k] = v
		}
		for k, v := range d.zh2HK {
			out[k] = v
		}
		return out
	}
	return map[string]string{}
}

func (d *zhDict) prefixSet(locale string) map[string]bool {
	d.prefixMu.Lock()
	defer d.prefixMu.Unlock()
	if p, ok := d.prefixes[locale]; ok {
		return p
	}
	dict := d.dictFor(locale)
	p := map[string]bool{}
	for w := range dict {
		for i := 1; i <= len([]rune(w)); i++ {
			p[string([]rune(w)[:i])] = true
		}
	}
	d.prefixes[locale] = p
	return p
}

func zhConvert(s, locale string) string {
	if s == "" || locale == "zh" {
		return s
	}
	d := loadZH()
	dict := d.dictFor(locale)
	if len(dict) == 0 {
		return s
	}
	prefix := d.prefixSet(locale)
	rs := []rune(s)
	n := len(rs)
	var b strings.Builder
	pos := 0
	for pos < n {
		// 最大正向匹配
		best := ""
		bestEnd := pos
		for i := pos + 1; i <= n; i++ {
			frag := string(rs[pos:i])
			if !prefix[frag] && !hasPrefix(prefix, rs[pos:i]) {
				break
			}
			if _, ok := dict[frag]; ok {
				best = frag
				bestEnd = i
			}
		}
		if best == "" {
			b.WriteRune(rs[pos])
			pos++
			continue
		}
		b.WriteString(dict[best])
		pos = bestEnd
	}
	return b.String()
}

// hasPrefix 判断 runes 是否为某个词的前缀（用于提前结束匹配）。
func hasPrefix(prefix map[string]bool, runes []rune) bool {
	return prefix[string(runes)]
}

func toSimplified(s string) string  { return zhConvert(s, "zh-hans") }
func toTraditional(s string) string { return zhConvert(s, "zh-hant") }

// countTraditional 返回 (繁体字符数, 示例)
func countTraditional(s string) (int, []string) {
	conv := zhConvert(s, "zh-hans")
	a := []rune(s)
	b := []rune(conv)
	n := 0
	var samples []string
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] && strings.TrimSpace(string(a[i])) != "" {
			n++
			ch := string(a[i])
			if len(samples) < 5 {
				dup := false
				for _, x := range samples {
					if x == ch {
						dup = true
						break
					}
				}
				if !dup {
					samples = append(samples, ch)
				}
			}
		}
	}
	return n, samples
}

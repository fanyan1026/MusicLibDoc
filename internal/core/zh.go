package core

// 繁简转换：使用 zhconv（MediaWiki 转换表）词典，按最大正向匹配实现。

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
	dictMu   sync.Mutex
	dicts    map[string]map[string]string // locale -> 合成后的转换表，只构建一次
	prefixMu sync.Mutex
	prefixes map[string]map[string]bool // locale -> 所有词前缀
}

var (
	zhOnce sync.Once
	zhData *zhDict
)

func LoadZH() *zhDict {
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
		d.dicts = map[string]map[string]string{}
		d.prefixes = map[string]map[string]bool{}
		zhData = d
		// 预热最常用的简体表：前缀集首次构建要遍历上万词条，
		// 放到首次转换（HTTP 请求或任务循环）里会让首曲明显卡顿。
		d.prefixSet("zh-hans")
	})
	return zhData
}

// dictFor 返回 locale 对应的转换表。基础表直接共享；地区表只合成一次并缓存，
// 避免 zhConvert 每次调用都复制上万条目的 map（批量转换时 CPU/GC 开销显著）。
// 返回的 map 是共享只读数据，调用方不得修改。
func (d *zhDict) dictFor(locale string) map[string]string {
	locale = normalizeZHLocale(locale)
	switch locale {
	case "zh-hans":
		return d.zh2Hans
	case "zh-hant":
		return d.zh2Hant
	}

	// 独立锁：prefixSet 持有 prefixMu 时会调用本函数，共用一把锁会自锁。
	d.dictMu.Lock()
	defer d.dictMu.Unlock()
	if m, ok := d.dicts[locale]; ok {
		return m
	}

	var base, extra map[string]string
	switch locale {
	case "zh-cn", "zh-sg", "zh-my":
		base, extra = d.zh2Hans, d.zh2CN
		if locale == "zh-sg" || locale == "zh-my" {
			extra = d.zh2SG
		}
	case "zh-tw":
		base, extra = d.zh2Hant, d.zh2TW
	case "zh-hk", "zh-mo":
		base, extra = d.zh2Hant, d.zh2HK
	}

	out := map[string]string{}
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	if d.dicts == nil {
		d.dicts = map[string]map[string]string{}
	}
	d.dicts[locale] = out
	return out
}

// normalizeZHLocale 把 BCP-47 写法的 locale 归一到支持的键：
// zh-Hant、zh-Hant-TW、zh_TW 之类的变体不再静默拿到空表（等于不转换）。
func normalizeZHLocale(locale string) string {
	l := strings.ToLower(strings.TrimSpace(locale))
	l = strings.ReplaceAll(l, "_", "-")
	switch l {
	case "", "zh":
		return "zh"
	case "zh-hans", "zh-hant", "zh-cn", "zh-sg", "zh-my", "zh-tw", "zh-hk", "zh-mo":
		return l
	}
	has := func(parts ...string) bool {
		for _, p := range parts {
			if strings.Contains(l, p) {
				return true
			}
		}
		return false
	}
	if has("hant") || has("-tw", "-hk", "-mo") {
		switch {
		case has("-tw"):
			return "zh-tw"
		case has("-hk"):
			return "zh-hk"
		case has("-mo"):
			return "zh-mo"
		}
		return "zh-hant"
	}
	if has("hans") || has("-cn", "-sg", "-my") {
		switch {
		case has("-sg"):
			return "zh-sg"
		case has("-my"):
			return "zh-my"
		}
		return "zh-cn"
	}
	return ""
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
		rs := []rune(w) // 每个词只转换一次（原来在循环里重复转换）
		for i := 1; i <= len(rs); i++ {
			p[string(rs[:i])] = true
		}
	}
	if d.prefixes == nil {
		d.prefixes = map[string]map[string]bool{}
	}
	d.prefixes[locale] = p
	return p
}

func zhConvert(s, locale string) string {
	if s == "" {
		return s
	}
	locale = normalizeZHLocale(locale)
	if locale == "zh" || locale == "" {
		return s
	}
	d := LoadZH()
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
			// 与原判断 !prefix[frag] && hasPrefix(prefix, rs[pos:i]) 等价；
			// hasPrefix 查的是同一个 key，这里少一次 []rune->string 转换。
			if !prefix[frag] {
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

// containsKana 判断文本是否含日文假名（平假名/片假名，含半角片假名与片假名扩展）。
// 日文歌词里的汉字（如 聞/節/車）与中文繁体字字形重叠，但日文新字体本身就是
// 简体写法，不能套中文繁简转换表；带假名的文本按日文原样保留。
func containsKana(s string) bool {
	for _, r := range s {
		switch {
		case r >= 0x3040 && r <= 0x309F: // 平假名
			return true
		case r >= 0x30A0 && r <= 0x30FF && r != 0x30FB: // 片假名（排除中文名也会用的「・」）
			return true
		case r >= 0x31F0 && r <= 0x31FF: // 片假名扩展
			return true
		case r >= 0xFF66 && r <= 0xFF9D: // 半角片假名
			return true
		}
	}
	return false
}

// ToSimplified 把中文文本转成简体；含日文假名的文本原样返回，避免把日文
// 汉字转成半日半中的混合结果。
func ToSimplified(s string) string {
	if containsKana(s) {
		return s
	}
	return zhConvert(s, "zh-hans")
}

// ToTraditional 把中文文本转成繁体；日文文本同样保持原样。
func ToTraditional(s string) string {
	if containsKana(s) {
		return s
	}
	return zhConvert(s, "zh-hant")
}

// countTraditional 返回 (繁体字符数, 示例)
func CountTraditional(s string) (int, []string) {
	// 日文歌词不参与繁体检测：日文汉字会被中文繁简表误判成繁体字。
	if containsKana(s) {
		return 0, nil
	}
	// 按「单字转换后是否变化」逐 rune 判断：整句转换后逐位对齐会被
	// 长度变化的词条（3 字→4 字）整体带偏，计数与样例都不可信。
	n := 0
	var samples []string
	for _, r := range s {
		ch := string(r)
		if strings.TrimSpace(ch) == "" {
			continue
		}
		if zhConvert(ch, "zh-hans") == ch {
			continue
		}
		n++
		dup := false
		for _, x := range samples {
			if x == ch {
				dup = true
				break
			}
		}
		if !dup && len(samples) < 5 {
			samples = append(samples, ch)
		}
	}
	return n, samples
}

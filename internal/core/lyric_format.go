package core

// 歌词终处理：所有写盘路径共用同一套规则。
// 顺序固定为：简繁转换 → 中英模式整理 → 抬头补齐，避免下载、自动修复、
// 手动修复各自一套逻辑导致结果不一致。

import "strings"

type LyricWriteOptions struct {
	Zh       string // off / t2s / s2t
	Bi       string // std / inter / merge
	FillMeta bool
}

func defaultLyricOptions() LyricWriteOptions {
	return LyricWriteOptions{Zh: "off", Bi: "std", FillMeta: true}
}

func LyricOptionsFromReq(req map[string]any) LyricWriteOptions {
	zh := Str(req["zh"])
	zhConvert, _ := req["zh_convert"].(bool)
	bi := Str(req["bi"])
	var fillMeta *bool
	if b, ok := req["fill_meta"].(bool); ok {
		fillMeta = &b
	}
	return LyricOptionsFromFields(zh, zhConvert, bi, fillMeta)
}

// LyricOptionsFromFields 按显式字段构造歌词写盘选项；fillMeta 为 nil 表示
// 请求未提供该字段，沿用默认值 true，显式 false 才会关闭抬头补齐。
func LyricOptionsFromFields(zh string, zhConvert bool, bi string, fillMeta *bool) LyricWriteOptions {
	opt := defaultLyricOptions()
	opt.Zh = zh
	if opt.Zh == "" && zhConvert {
		opt.Zh = "t2s"
	}
	opt.Zh = normalizeZhMode(opt.Zh)
	opt.Bi = NormalizeBiMode(OrDefault(bi, "std"))
	if fillMeta != nil {
		opt.FillMeta = *fillMeta
	}
	return opt
}

func normalizeZhMode(v string) string {
	switch v {
	case "t2s", "s2t":
		return v
	default:
		return "off"
	}
}

func NormalizeBiMode(v string) string {
	switch v {
	case "inter", "merge":
		return v
	default:
		return "std"
	}
}

// finalizeLyricText 是唯一允许在写盘前改动歌词正文的入口。
func FinalizeLyricText(track map[string]any, text string, opt LyricWriteOptions) string {
	text = NormalizeText(text)
	switch normalizeZhMode(opt.Zh) {
	case "t2s":
		text = ToSimplified(text)
	case "s2t":
		text = ToTraditional(text)
	}
	mode := NormalizeBiMode(opt.Bi)
	if mode == "inter" || mode == "merge" {
		parsed := ParseText(text)
		if len(parsed.Entries) > 0 && len(bilingualPairs(parsed.Entries, BilingualGap)) > 0 {
			text, _ = StandardizeBilingualMode(parsed, BilingualGap, mode)
		}
	}
	if opt.FillMeta {
		text = ensureMetaFull(text, Str(track["title"]), Str(track["artist"]), Str(track["album"]))
	}
	return text
}

func ensureMetaFull(text, title, artist, album string) string {
	text = NormalizeText(text)
	text = ensureMeta(text, title, artist)
	album = CleanMeta(album)
	if album == "" {
		return text
	}
	lines := strings.Split(strings.TrimSpace(text), "\n")
	var head, body []string
	inHead := true
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		if inHead && t == "" {
			head = append(head, ln)
			continue
		}
		if inHead {
			if m := MetaTagRe.FindStringSubmatch(t); m != nil {
				head = append(head, ln)
				continue
			}
			inHead = false
		}
		body = append(body, ln)
	}
	var ti, ar, others []string
	for _, ln := range head {
		t := strings.TrimSpace(ln)
		m := MetaTagRe.FindStringSubmatch(t)
		if m == nil {
			continue
		}
		switch strings.ToLower(m[1]) {
		case "ti":
			ti = append(ti, ln)
		case "ar":
			ar = append(ar, ln)
		case "al":
			// 已有专辑名：保留原值，不覆盖用户手改的抬头。
			return strings.TrimSpace(strings.Join(append(head, body...), "\n")) + "\n"
		default:
			others = append(others, ln)
		}
	}
	newHead := append([]string{}, ti...)
	newHead = append(newHead, ar...)
	newHead = append(newHead, "[al:"+album+"]")
	newHead = append(newHead, others...)
	return strings.TrimSpace(strings.Join(append(newHead, body...), "\n")) + "\n"
}

func BilingualModeLabel(v string) string {
	switch NormalizeBiMode(v) {
	case "inter":
		return "交错（英文上、中文下）"
	case "merge":
		return "合并（英文 / 中文同一行）"
	default:
		return "标准（平台原样）"
	}
}

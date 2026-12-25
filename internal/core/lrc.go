package core

// LRC 歌词：编码识别、解析、时间轴校验、双语判定与规范化。
// 判据与阈值保持稳定，保证同一个曲库在不同版本中结论一致。

import (
	"bytes"
	"fmt"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	"golang.org/x/text/transform"
	"math"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

var (
	timeTagRe         = regexp.MustCompile(`\[(\d{1,3}):(\d{1,2})(?:[.:](\d{1,3}))?\]`)
	MetaTagRe         = regexp.MustCompile(`(?i)^\[([a-z][a-z0-9_-]*):([^\]]*)\]$`)
	cjkRe             = regexp.MustCompile(`[\x{3400}-\x{9fff}\x{f900}-\x{faff}]`)
	latinWordRe       = regexp.MustCompile(`[A-Za-z]{2,}`)
	normLineRe        = regexp.MustCompile(`[^0-9A-Za-z\x{3400}-\x{9fff}\x{3040}-\x{30ff}]+`)
	nonWordRe         = regexp.MustCompile(`[^\p{L}\p{N}]+`)
	bracketContentsRe = regexp.MustCompile(`[（(\[【].*?[)）\]】]`)
)

var garbledHints = []string{"锟斤拷", "烫烫", "屯屯", "Ã¤", "Ã©", "â€", "\ufffd"}

type LrcInfo struct {
	Encoding     string
	Text         string
	NeedsConvert bool
	Confidence   float64
	Note         string
}

type Entry struct {
	Start float64
	Text  string
	// Precision 记录原时间戳的小数位（0/1/2/3）；0 表示原文件没有小数部分。
	// 不能全局按 2 位输出，否则 [00:01.234] 保真写回会变成 [00:01.23]。
	Precision int
	// RawStart 是未折算 [offset] 前的原始时间；Start 是播放器实际生效时间。
	// 写回时用 RawStart + 原 [offset]，避免把 offset 折进每行后重复偏移。
	RawStart float64
	HasRaw   bool
}

// UntimedLine 保留没有时间标签的正文行（典型场景是平台官方双语里的译文行）。
// After 表示它跟在第几条 Entry 之后（0 表示在最前面），清理/重排时据此保持位置。
type UntimedLine struct {
	After int
	Text  string
}

type Parsed struct {
	Meta        map[string]string
	MetaOrder   []string
	Entries     []Entry
	Untimed     []UntimedLine
	HasTimeline bool
	FirstStart  float64
	LastStart   float64
	// EOL 保留源文件换行风格（\n / \r\n / \r），写回时据此还原。
	EOL string
}

func ReadRaw(path string) ([]byte, error) {
	return os.ReadFile(path) // #nosec G304 -- 调用方为歌词解析/修复链路，路径源头已由音乐根目录校验
}

// EncodeWith 是 DecodeWith 的反向：用于写回必须用指定编码的容器（ID3v1 的
// 字符段没有编码字段，读侧按 gb18030 解，写侧就必须按 gb18030 编码）。
func EncodeWith(text []byte, enc string) ([]byte, bool) {
	switch enc {
	case "gb18030":
		out, _, err := transform.Bytes(simplifiedchinese.GB18030.NewEncoder(), text)
		if err != nil {
			return nil, false
		}
		return out, true
	}
	return nil, false
}

func DecodeWith(raw []byte, enc string) (string, bool) {
	switch enc {
	case "gb18030":
		out, _, err := transform.Bytes(simplifiedchinese.GB18030.NewDecoder(), raw)
		if err != nil {
			return "", false
		}
		return string(out), true
	case "big5":
		out, _, err := transform.Bytes(traditionalchinese.Big5.NewDecoder(), raw)
		if err != nil {
			return "", false
		}
		return string(out), true
	}
	return "", false
}

func DecodeUTF16(raw []byte, little bool) string {
	if len(raw)%2 != 0 {
		raw = raw[:len(raw)-1]
	}
	var u []uint16
	for i := 0; i+1 < len(raw); i += 2 {
		if little {
			u = append(u, uint16(raw[i])|uint16(raw[i+1])<<8)
		} else {
			u = append(u, uint16(raw[i])<<8|uint16(raw[i+1]))
		}
	}
	return string(utf16.Decode(u))
}

// detectUTF16NoBOM 识别没有 BOM 的 UTF-16 歌词。不能只看字节奇偶或 NUL 比例：
// 真正的 UTF-16 解码后必须没有 NUL/替换符/控制符/私用区，并且带有 LRC 的
// 时间轴或抬头结构（或 ASCII 文本特有的高字节 0 比例），避免把 GBK/Big5 误判。
func detectUTF16NoBOM(raw []byte) (LrcInfo, bool) {
	if len(raw) < 4 || len(raw)%2 != 0 {
		return LrcInfo{}, false
	}
	type utf16Cand struct {
		enc   string
		text  string
		score int
	}
	var best utf16Cand
	for _, little := range []bool{true, false} {
		text, score, ok := utf16NoBOMCandidate(raw, little)
		if !ok || score <= best.score {
			continue
		}
		enc := "utf-16-be"
		if little {
			enc = "utf-16-le"
		}
		best = utf16Cand{enc: enc, text: text, score: score}
	}
	if best.enc == "" {
		return LrcInfo{}, false
	}
	return LrcInfo{best.enc, best.text, true, 0.85, "无 BOM 的 UTF-16 编码（" + best.enc + "）"}, true
}

func utf16NoBOMCandidate(raw []byte, little bool) (string, int, bool) {
	text := DecodeUTF16(raw, little)
	if bad, private, _ := textProblems(text); bad > 0 || private > 0 {
		return "", 0, false
	}
	pairs := len(raw) / 2
	highZeros := 0
	for i := 0; i+1 < len(raw); i += 2 {
		if little {
			if raw[i+1] == 0 {
				highZeros++
			}
		} else if raw[i] == 0 {
			highZeros++
		}
	}
	shape := lrcShapeScore(text)
	if shape == 0 && highZeros*4 < pairs {
		return "", 0, false
	}
	score := textQuality(text) + shape
	if score <= 0 {
		return "", 0, false
	}
	return text, score, true
}

// lrcShapeScore 给解码结果里的 LRC 结构加分：时间标签最可靠，其次是抬头标签。
func lrcShapeScore(s string) int {
	score := 0
	if timeTagRe.MatchString(s) {
		score += 40
	}
	meta := 0
	for _, ln := range strings.Split(s, "\n") {
		if m := MetaTagRe.FindStringSubmatch(strings.TrimSpace(ln)); m != nil {
			switch strings.ToLower(m[1]) {
			case "ti", "ar", "al", "by", "offset", "length", "re", "ve":
				meta++
			}
		}
	}
	if meta > 0 {
		score += 15 + meta
	}
	if strings.Contains(s, "[") && strings.Contains(s, "]") {
		score += 5
	}
	return score
}

func DetectEncoding(raw []byte) LrcInfo {
	if bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) {
		return LrcInfo{"utf-8-sig", string(raw[3:]), true, 0.95, "文件含 UTF-8 BOM"}
	}
	if bytes.HasPrefix(raw, []byte{0xFF, 0xFE}) {
		return LrcInfo{"utf-16-le(BOM)", DecodeUTF16(raw[2:], true), true, 0.95, "文件为 UTF-16 编码"}
	}
	if bytes.HasPrefix(raw, []byte{0xFE, 0xFF}) {
		return LrcInfo{"utf-16-be(BOM)", DecodeUTF16(raw[2:], false), true, 0.95, "文件为 UTF-16 编码"}
	}
	// 无 BOM 的 UTF-16 在 Windows 记事本/老下载源里很常见：中文歌词不是合法
	// UTF-8，会被后面的 GB18030/Big5 误当成中文解码出一屏乱码；纯 ASCII 歌词
	// 本身是合法 UTF-8，但夹杂 NUL 控制符。这里先按时间轴/抬头结构识别 UTF-16。
	if info, ok := detectUTF16NoBOM(raw); ok {
		return info
	}
	// 纯 UTF-8 优先。老中文歌词常见 GB18030 或 Big5：以前固定按 gb18030、big5
	// 顺序尝试，gb18030 几乎总能“成功”解码，Big5 分支实际上永远走不到。
	// 现在两种都解一遍，按常用字/乱码比例选更像正常文本的那份。
	if utf8.Valid(raw) {
		text := string(raw)
		bad, private, hint := textProblems(text)
		if bad > 0 || private > 0 || hint {
			return LrcInfo{"utf-8", text, true, 0.7, "检测到乱码字符或控制符"}
		}
		return LrcInfo{"utf-8", text, false, 0.95, ""}
	}
	type cand struct {
		enc  string
		text string
		q    int
	}
	var best cand
	for _, enc := range []string{"gb18030", "big5"} {
		text, ok := DecodeWith(raw, enc)
		if !ok {
			continue
		}
		q := textQuality(text)
		if best.text == "" || q > best.q {
			best = cand{enc, text, q}
		}
	}
	if best.text != "" {
		return LrcInfo{best.enc, best.text, true, 0.9, "非 UTF-8 编码（" + best.enc + "），播放器可能显示乱码"}
	}
	return LrcInfo{"utf-16?", DecodeUTF16(raw, true), true, 0.4, "编码无法准确识别，已按 UTF-16 猜测"}
}

// textQuality 粗略衡量解码结果像不像正常中文歌词：常用字加分，乱码/控制符重罚。
func textQuality(s string) int {
	common := "的一是不我你他她它们这那就都很也还在有和与么什为说时后国会学过对里来到去好看听爱想没天年日心人事情"
	score, bad := 0, 0
	for _, ch := range s {
		switch {
		case ch == '\ufffd' || (ch < 32 && ch != '\r' && ch != '\n' && ch != '\t'):
			bad++
		case ch >= 0x4E00 && ch <= 0x9FFF:
			score += 2
		case ch >= 0xE000 && ch <= 0xF8FF:
			bad += 2
		case ch < 128:
			score++
		}
		if strings.ContainsRune(common, ch) {
			score += 2
		}
	}
	return score - bad*6
}

func textProblems(text string) (bad, private int, hint bool) {
	for _, ch := range text {
		if ch == '\ufffd' || (ch < 32 && ch != '\r' && ch != '\n' && ch != '\t') {
			bad++
		}
		if ch >= 0xE000 && ch <= 0xF8FF {
			private++
		}
	}
	for _, h := range garbledHints {
		if strings.Contains(text, h) {
			hint = true
			break
		}
	}
	return
}

func detectEOL(text string) string {
	if i := strings.IndexByte(text, '\n'); i > 0 && text[i-1] == '\r' {
		return "\r\n"
	}
	if strings.ContainsRune(text, '\r') && !strings.ContainsRune(text, '\n') {
		return "\r"
	}
	return "\n"
}

func NormalizeText(text string) string {
	eol := detectEOL(text)
	// 统一到 LF 做控制符清理，最后再还原源文件的换行风格。
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	var b strings.Builder
	for _, ch := range text {
		if ch == '\n' || ch == '\t' || ch >= 32 {
			b.WriteRune(ch)
		}
	}
	text = b.String()
	// 保留行尾空格与空行，LE-05 要求修复不能顺手“美化”原文；
	// 但统一补一个末尾换行会让没有末尾换行的文件被改写，因此按原样返回。
	return strings.ReplaceAll(text, "\n", eol)
}

// parseTimeTagPrecision 在解析时间的同时返回小数位数，供原样写回使用。
// 小数位为 0 时表示源标签没有小数部分（例如 [00:01]）。
func parseTimeTagPrecision(ln string, loc []int) (float64, int, bool) {
	mm, err := strconv.Atoi(ln[loc[2]:loc[3]])
	if err != nil || mm < 0 {
		return 0, 0, false
	}
	ss, err := strconv.Atoi(ln[loc[4]:loc[5]])
	if err != nil || ss < 0 || ss > 59 {
		return 0, 0, false
	}
	ms := 0
	precision := 0
	if loc[6] >= 0 {
		frac := ln[loc[6]:loc[7]]
		v, err := strconv.Atoi(frac)
		if err != nil {
			return 0, 0, false
		}
		precision = len(frac)
		switch len(frac) {
		case 1:
			ms = v * 100
		case 2:
			ms = v * 10
		default:
			ms = v
		}
	}
	return math.Round((float64(mm*60+ss)+float64(ms)/1000.0)*1000) / 1000, precision, true
}

func ParseText(text string) Parsed {
	meta := map[string]string{}
	metaOrder := []string{}
	entries := []Entry{}
	type rawUntimed struct {
		after int
		text  string
	}
	var rawUntimedLines []rawUntimed
	eol := detectEOL(text)
	// 先归一 CRLF/CR-only，再按 LF 切行；否则 CR-only 文件整份会被当成一行，
	// 同行的多个时间标签还会把全文重复挂到每条 Entry 上。
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	for _, ln := range strings.Split(text, "\n") {
		ln = strings.TrimSpace(ln)
		if m := MetaTagRe.FindStringSubmatch(ln); m != nil {
			key := strings.ToLower(m[1])
			if _, seen := meta[key]; !seen {
				metaOrder = append(metaOrder, key)
			}
			meta[key] = strings.TrimSpace(m[2])
			continue
		}
		before := len(entries)
		entries = parseTimedLine(entries, ln)
		// 没产出时间轴行的非空正文（官方译文行、或坏时间标签行）不能直接丢；
		// 记在它前面的 Entry 之后，写回/清理时按原顺序输出。
		if len(entries) == before && ln != "" {
			rawUntimedLines = append(rawUntimedLines, rawUntimed{after: before, text: ln})
		}
	}
	off := 0
	if s := strings.TrimSpace(meta["offset"]); s != "" {
		if v, err := strconv.Atoi(s); err == nil {
			off = v
		}
	}
	if off != 0 {
		for i := range entries {
			// 保留负的生效时间，不在这里逐行钳到 0：那会把多行歌词挤到同一
			// 时间点，时间轴间距全部丢失。清理输出时再整体平移成非负时间。
			entries[i].Start = math.Round((entries[i].Start+float64(off)/1000.0)*1000) / 1000
		}
	}
	// 稳定排序：同一时间戳的多行（英中双语）必须保持源文件里的先后顺序，
	// 否则会被判成「顺序错」并被双语整理改写。同时把无时间行绑定到它前面那条
	// Entry 排序后的新位置，避免乱序文件里译文跟错行。
	order := make([]int, len(entries))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool { return entries[order[i]].Start < entries[order[j]].Start })
	sorted := make([]Entry, len(entries))
	newPos := make([]int, len(entries))
	for newIdx, oldIdx := range order {
		sorted[newIdx] = entries[oldIdx]
		newPos[oldIdx] = newIdx
	}
	entries = sorted
	var untimed []UntimedLine
	for _, u := range rawUntimedLines {
		after := 0
		if u.after > 0 && len(newPos) > 0 {
			oldIdx := u.after - 1
			if oldIdx >= len(newPos) {
				oldIdx = len(newPos) - 1
			}
			after = newPos[oldIdx] + 1
		}
		untimed = append(untimed, UntimedLine{After: after, Text: u.text})
	}
	p := Parsed{Meta: meta, MetaOrder: metaOrder, Entries: entries, Untimed: untimed, HasTimeline: len(entries) > 0, EOL: eol}
	if len(entries) > 0 {
		p.FirstStart = entries[0].Start
		p.LastStart = entries[len(entries)-1].Start
	}
	return p
}

// parseTimedLine 解析一行带时间标签的歌词并追加到 entries。
func parseTimedLine(entries []Entry, ln string) []Entry {
	locs := timeTagRe.FindAllStringSubmatchIndex(ln, -1)
	if len(locs) == 0 {
		return entries
	}
	// 正文是「去掉所有时间标签」后剩下的部分：以前只取最后一个标签
	// 之后，`歌词 [00:01.00]` 这种标签在句尾的写法会整句丢掉。
	body := strings.TrimSpace(timeTagRe.ReplaceAllString(ln, ""))
	starts := make([]float64, 0, len(locs))
	precisions := make([]int, 0, len(locs))
	for _, loc := range locs {
		// 单个标签非法只丢弃该标签，不影响同一行其余合法标签与其他行。
		if at, precision, ok := parseTimeTagPrecision(ln, loc); ok {
			starts = append(starts, at)
			precisions = append(precisions, precision)
		}
	}
	for i, at := range starts {
		entries = append(entries, Entry{
			Start: at, Text: body, Precision: precisions[i],
			RawStart: at, HasRaw: true,
		})
	}
	return entries
}

func hasEffectiveLyricEntries(p Parsed) bool {
	if !p.HasTimeline {
		return false
	}
	for _, e := range p.Entries {
		text := strings.TrimSpace(e.Text)
		if text != "" && !IsCreditLine(text) && !noiseRe.MatchString(text) && !matchNoiseLine.MatchString(text) {
			return true
		}
	}
	return false
}

// HasEffectiveLyricText 判断时间轴中是否至少有一行可保存的真实歌词正文。
func HasEffectiveLyricText(text string) bool {
	return hasEffectiveLyricEntries(ParseText(text))
}

// FmtTime 按两位小数输出时间；整体偏移的写入走 FoldLRCOffset（见 lrc_offset.go）。
func FmtTime(sec float64) string {
	return fmtTimePrecision(sec, 2)
}

// fmtTimePrecision 按源标签的小数位输出时间，0/1/2/3 位都支持。
// 先按目标精度四舍五入再拆分，避免 59.999 被格式化成非法的 [00:60.00]。
func fmtTimePrecision(sec float64, digits int) string {
	if digits < 0 || digits > 3 {
		digits = 2
	}
	unit := 1
	for i := 0; i < digits; i++ {
		unit *= 10
	}
	if sec < 0 {
		sec = 0
	}
	n := int(math.Round(sec * float64(unit)))
	m := n / (60 * unit)
	s := (n % (60 * unit)) / unit
	if digits == 0 {
		return fmt.Sprintf("%02d:%02d", m, s)
	}
	frac := n % unit
	return fmt.Sprintf("%02d:%02d.%0*d", m, s, digits, frac)
}

func entryRawTime(e Entry) float64 {
	// 写回输出的是已经折算 offset 的生效时间；[offset] 本身不落盘，
	// 否则再读一遍会把偏移应用两次。RawStart 保留给需要原时间戳的调用方。
	return e.Start
}

func entryTimeTag(e Entry) string {
	return fmtTimePrecision(entryRawTime(e), e.Precision)
}

// renderMetaLines 按源文件中的出现顺序输出元数据；没有顺序信息时退回
// 常用四项顺序。未知标签也保留，不再只认 ti/ar/al/by。
func renderMetaLines(p Parsed) []string {
	order := p.MetaOrder
	if len(order) == 0 {
		order = []string{"ti", "ar", "al", "by"}
		for _, k := range []string{"offset", "re", "ve", "length"} {
			if _, ok := p.Meta[k]; ok {
				order = append(order, k)
			}
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, k := range order {
		if seen[k] || k == "offset" {
			continue
		}
		seen[k] = true
		if v := p.Meta[k]; v != "" {
			out = append(out, fmt.Sprintf("[%s:%s]", k, v))
		}
	}
	return out
}

func joinLRCLines(lines []string, eol string) string {
	if eol == "" {
		eol = "\n"
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, eol) + eol
}

func hasCJK(s string) bool       { return cjkRe.MatchString(s) }
func hasLatinWord(s string) bool { return latinWordRe.MatchString(s) }

func enLine(s string) bool { return hasLatinWord(s) && !hasCJK(s) && !hasKana(s) }

func zhLine(s string) bool {
	// 出现假名就是日文行：日文汉字全落在 cjkRe 里，不排除的话
	// 「今日はいい天気」会被判成中文行，跟英文行配成一对再合并成「英文 / 日文」。
	if hasKana(s) {
		return false
	}
	if len(cjkRe.FindAllString(s, -1)) < 3 {
		return false
	}
	words := latinWordRe.FindAllString(s, -1)
	if len(words) == 0 {
		return true
	}
	set := map[string]bool{}
	for _, w := range words {
		set[strings.ToLower(w)] = true
	}
	return len(set) <= 2
}

func cjkOnly(s string) bool   { return hasCJK(s) && !hasLatinWord(s) }
func latinOnly(s string) bool { return hasLatinWord(s) && !hasCJK(s) }

func MaxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func CleanTimeline(p Parsed, duration float64) string {
	type cleanRec struct {
		e    Entry
		orig int
	}
	var recs []cleanRec
	for i, e := range p.Entries {
		if duration > 0 && e.Start > duration+5 {
			continue
		}
		recs = append(recs, cleanRec{e: e, orig: i})
	}
	type key struct {
		s float64
		t string
	}
	seen := map[key]bool{}
	var cleaned []cleanRec
	for _, r := range recs {
		k := key{math.Round(r.e.Start*100) / 100, r.e.Text}
		if seen[k] {
			continue
		}
		seen[k] = true
		cleaned = append(cleaned, r)
	}
	// 稳定排序：同一时间戳的中英两行（以及重复时间戳的注释行）在写回时要保持
	// 原始先后顺序，否则每次清理都可能把双语行对调，读路径那边已经是 SliceStable。
	sort.SliceStable(cleaned, func(i, j int) bool { return cleaned[i].e.Start < cleaned[j].e.Start })
	// 负 offset 折算后首句可能落在 0 之前。输出时间标签不能为负，也不能逐行
	// 钳到 0（会把多行压成同一时间）；整体平移使首句落到 0，保留各行间距。
	if len(cleaned) > 0 && cleaned[0].e.Start < 0 {
		shift := -cleaned[0].e.Start
		digits := offsetDigits(int(math.Round(shift * 1000)))
		for i := range cleaned {
			cleaned[i].e.Start = math.Round((cleaned[i].e.Start+shift)*1000) / 1000
			if cleaned[i].e.Precision < digits {
				cleaned[i].e.Precision = digits
			}
		}
	}
	leading, trail := bucketUntimedByEntry(p.Untimed, len(p.Entries))
	var lines []string
	lines = append(lines, renderMetaLines(p)...)
	if len(cleaned) > 0 {
		lines = append(lines, leading...)
	}
	for _, r := range cleaned {
		lines = append(lines, fmt.Sprintf("[%s]%s", entryTimeTag(r.e), r.e.Text))
		lines = append(lines, trail[r.orig]...)
	}
	return joinLRCLines(lines, p.EOL)
}

// bucketUntimedByEntry 把无时间行按 After 分桶：After<=0 归 leading，
// After>0 挂到它前面那条 Entry 的尾部（越界时贴到最后一条，避免丢行）。
func bucketUntimedByEntry(untimed []UntimedLine, n int) (leading []string, trail map[int][]string) {
	trail = map[int][]string{}
	for _, u := range untimed {
		if u.Text == "" {
			continue
		}
		idx := u.After
		if idx <= 0 || n <= 0 {
			leading = append(leading, u.Text)
			continue
		}
		if idx > n {
			idx = n
		}
		trail[idx-1] = append(trail[idx-1], u.Text)
	}
	return leading, trail
}

// remapUntimed 在 Entry 被去重/过滤后，用 prefix[i]（原前 i 条里保留下来的数量）
// 重算无时间行的 After。
func remapUntimed(untimed []UntimedLine, prefix []int) []UntimedLine {
	if len(untimed) == 0 {
		return nil
	}
	n := len(prefix) - 1
	out := make([]UntimedLine, 0, len(untimed))
	for _, u := range untimed {
		idx := u.After
		if idx < 0 {
			idx = 0
		}
		if idx > n {
			idx = n
		}
		out = append(out, UntimedLine{After: prefix[idx], Text: u.Text})
	}
	return out
}

// shiftEntriesNonNegative 返回把整体平移量补齐后的副本：负 offset 折算后
// 首句落在 0 之前时，整体平移到 0 起算并提升小数位，避免逐行钳 0 把间距压没。
func shiftEntriesNonNegative(entries []Entry) []Entry {
	if len(entries) == 0 {
		return entries
	}
	minStart := entries[0].Start
	for _, e := range entries[1:] {
		if e.Start < minStart {
			minStart = e.Start
		}
	}
	if minStart >= 0 {
		return entries
	}
	shift := -minStart
	digits := offsetDigits(int(math.Round(shift * 1000)))
	out := make([]Entry, len(entries))
	copy(out, entries)
	for i := range out {
		out[i].Start = math.Round((out[i].Start+shift)*1000) / 1000
		if out[i].Precision < digits {
			out[i].Precision = digits
		}
	}
	return out
}

// ---------------- 制作名单 / 干扰行 ----------------

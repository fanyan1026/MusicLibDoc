package core

// LRC 歌词：编码识别、解析、时间轴校验、双语判定与规范化。
// 与 Python 版逐条对应（判据、阈值保持一致），保证同一个库在 Go 版里结论不变。

import (
	"bytes"
	"crypto/md5" // #nosec G501 -- 兼容已落库的文件签名/导出指纹，不是安全校验
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	"golang.org/x/text/transform"
	"golang.org/x/text/width"
)

var (
	timeTagRe         = regexp.MustCompile(`\[(\d{1,3}):(\d{1,2})(?:[.:](\d{1,3}))?\]`)
	metaTagRe         = regexp.MustCompile(`(?i)^\[([a-z][a-z0-9_-]*):([^\]]*)\]$`)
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

type Parsed struct {
	Meta        map[string]string
	MetaOrder   []string
	Entries     []Entry
	HasTimeline bool
	FirstStart  float64
	LastStart   float64
	// EOL 保留源文件换行风格（\n / \r\n / \r），写回时据此还原。
	EOL string
}

func readRaw(path string) ([]byte, error) {
	return os.ReadFile(path) // #nosec G304 -- 调用方为歌词解析/修复链路，路径源头已由音乐根目录校验
}

func decodeWith(raw []byte, enc string) (string, bool) {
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

func decodeUTF16(raw []byte, little bool) string {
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

func detectEncoding(raw []byte) LrcInfo {
	if bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) {
		return LrcInfo{"utf-8-sig", string(raw[3:]), true, 0.95, "文件含 UTF-8 BOM"}
	}
	if bytes.HasPrefix(raw, []byte{0xFF, 0xFE}) {
		return LrcInfo{"utf-16-le(BOM)", decodeUTF16(raw[2:], true), true, 0.95, "文件为 UTF-16 编码"}
	}
	if bytes.HasPrefix(raw, []byte{0xFE, 0xFF}) {
		return LrcInfo{"utf-16-be(BOM)", decodeUTF16(raw[2:], false), true, 0.95, "文件为 UTF-16 编码"}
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
		text, ok := decodeWith(raw, enc)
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
	return LrcInfo{"utf-16?", decodeUTF16(raw, true), true, 0.4, "编码无法准确识别，已按 UTF-16 猜测"}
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

func normalizeText(text string) string {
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

func parseText(text string) Parsed {
	meta := map[string]string{}
	metaOrder := []string{}
	entries := []Entry{}
	eol := detectEOL(text)
	for _, ln := range strings.Split(text, "\n") {
		ln = strings.TrimSpace(ln)
		if m := metaTagRe.FindStringSubmatch(ln); m != nil {
			key := strings.ToLower(m[1])
			if _, seen := meta[key]; !seen {
				metaOrder = append(metaOrder, key)
			}
			meta[key] = strings.TrimSpace(m[2])
			continue
		}
		locs := timeTagRe.FindAllStringSubmatchIndex(ln, -1)
		if len(locs) == 0 {
			continue
		}
		body := strings.TrimSpace(ln[locs[len(locs)-1][1]:])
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
	}
	off := 0
	if s := strings.TrimSpace(meta["offset"]); s != "" {
		if v, err := strconv.Atoi(s); err == nil {
			off = v
		}
	}
	if off != 0 {
		for i := range entries {
			entries[i].Start = math.Round(math.Max(0, entries[i].Start+float64(off)/1000.0)*1000) / 1000
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Start < entries[j].Start })
	p := Parsed{Meta: meta, MetaOrder: metaOrder, Entries: entries, HasTimeline: len(entries) > 0, EOL: eol}
	if len(entries) > 0 {
		p.FirstStart = entries[0].Start
		p.LastStart = entries[len(entries)-1].Start
	}
	return p
}

func hasEffectiveLyricEntries(p Parsed) bool {
	if !p.HasTimeline {
		return false
	}
	for _, e := range p.Entries {
		text := strings.TrimSpace(e.Text)
		if text != "" && !isCreditLine(text) && !noiseRe.MatchString(text) && !matchNoiseLine.MatchString(text) {
			return true
		}
	}
	return false
}

// HasEffectiveLyricText 判断时间轴中是否至少有一行可保存的真实歌词正文。
func HasEffectiveLyricText(text string) bool {
	return hasEffectiveLyricEntries(parseText(text))
}

// setLRCOffset 更新标准 offset 元数据，保留每行原始时间戳。
func setLRCOffset(text string, offsetMS int) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines)+1)
	found := false
	for _, ln := range lines {
		m := metaTagRe.FindStringSubmatch(strings.TrimSpace(ln))
		if len(m) > 0 && strings.EqualFold(m[1], "offset") {
			if !found && offsetMS != 0 {
				out = append(out, fmt.Sprintf("[offset:%d]", offsetMS))
			}
			found = true
			continue
		}
		out = append(out, ln)
	}
	if !found && offsetMS != 0 {
		insertAt := 0
		for insertAt < len(out) {
			ln := strings.TrimSpace(out[insertAt])
			if ln == "" || metaTagRe.FindStringSubmatch(ln) == nil {
				break
			}
			insertAt++
		}
		out = append(out, "")
		copy(out[insertAt+1:], out[insertAt:])
		out[insertAt] = fmt.Sprintf("[offset:%d]", offsetMS)
	}
	return normalizeText(strings.Join(out, "\n"))
}

func fmtTime(sec float64) string {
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

func enLine(s string) bool { return hasLatinWord(s) && !hasCJK(s) }

func zhLine(s string) bool {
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

func checkTimeline(p Parsed, duration float64) (string, []string) {
	if !p.HasTimeline {
		return "high", []string{"全文没有可识别的时间轴标签 [mm:ss.xx]"}
	}
	level := ""
	var problems []string
	starts := make([]float64, len(p.Entries))
	for i, e := range p.Entries {
		starts[i] = e.Start
	}
	for _, s := range starts {
		if s < 0 {
			problems = append(problems, "存在负数时间")
			level = "high"
			break
		}
	}
	if p.FirstStart > 90 {
		problems = append(problems, fmt.Sprintf("首行歌词出现于 %s，开头偏晚", fmtTime(p.FirstStart)))
		if level == "" {
			level = "mid"
		}
	}
	counts := map[float64]int{}
	for _, s := range starts {
		counts[s]++
	}
	dup := 0
	for _, v := range counts {
		if v > 2 {
			dup++
		}
	}
	if dup > maxInt(3, len(starts)/10) {
		problems = append(problems, fmt.Sprintf("时间戳重复过多（%d 处）", dup))
		if level == "" {
			level = "mid"
		}
	}
	if duration > 0 {
		over := 0
		for _, e := range p.Entries {
			if e.Start > duration+10 {
				over++
			}
		}
		if over > 0 {
			ratio := float64(over) / float64(len(p.Entries))
			if ratio < 0.6 {
				problems = append(problems, fmt.Sprintf("有 %d 行时间戳超过音频时长（%.0fs）", over, duration))
				level = "high"
			} else {
				problems = append(problems, fmt.Sprintf("整份歌词时间轴都超出音频时长（%.0fs），可能是时长信息不准或歌词版本不同", duration))
				if level == "" {
					level = "mid"
				}
			}
		}
		tailGap := duration - p.LastStart
		gapLimit := 90.0
		if p.FirstStart >= 25 {
			gapLimit = 240
		}
		if tailGap > gapLimit && len(starts) > 10 {
			problems = append(problems, fmt.Sprintf("最后一行歌词距音频结束还有 %.0fs，疑似时间轴错位", tailGap))
			if level == "" {
				level = "low"
			}
		}
	}
	var gaps []float64
	for i := 0; i+1 < len(starts); i++ {
		gaps = append(gaps, starts[i+1]-starts[i])
	}
	if len(gaps) > 0 && p.FirstStart < 25 {
		big := 0
		for _, g := range gaps {
			if g > 40 {
				big++
			}
		}
		if big >= maxInt(2, len(gaps)/6) {
			problems = append(problems, fmt.Sprintf("多处（%d 处）相邻歌词间隔超过 40 秒", big))
			if level == "" {
				level = "low"
			}
		}
		same, run := 0, 1
		for i := 1; i < len(starts); i++ {
			if starts[i]-starts[i-1] <= 0.01 {
				run++
				if run == 3 {
					same++
				}
			} else {
				run = 1
			}
		}
		if same > maxInt(2, len(gaps)/8) {
			problems = append(problems, fmt.Sprintf("存在 %d 处相同时间戳的重复行", same))
			if level == "" {
				level = "low"
			}
		}
	}
	return level, problems
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func cleanTimeline(p Parsed, duration float64) string {
	entries := p.Entries
	if duration > 0 {
		var keep []Entry
		for _, e := range entries {
			if e.Start <= duration+5 {
				keep = append(keep, e)
			}
		}
		entries = keep
	}
	type key struct {
		s float64
		t string
	}
	seen := map[key]bool{}
	var cleaned []Entry
	for _, e := range entries {
		k := key{math.Round(e.Start*100) / 100, e.Text}
		if seen[k] {
			continue
		}
		seen[k] = true
		if e.Start >= 0 {
			cleaned = append(cleaned, e)
		}
	}
	sort.Slice(cleaned, func(i, j int) bool { return cleaned[i].Start < cleaned[j].Start })
	var lines []string
	lines = append(lines, renderMetaLines(p)...)
	for _, e := range cleaned {
		lines = append(lines, fmt.Sprintf("[%s]%s", entryTimeTag(e), e.Text))
	}
	return joinLRCLines(lines, p.EOL)
}

// ---------------- 制作名单 / 干扰行 ----------------

var creditsRe = regexp.MustCompile(`(?i)^[（(【\[]?\s*(作词|作曲|编曲|制作人|监制|出品|演唱|和声|吉他|贝斯|鼓|混音|母带|录音|词曲|词|曲|翻译|校对|策划|统筹|发行|版权|人声|器乐|编配|助理|制作|后期|原唱|翻唱|来源|整理)\s*[:：]`)
var requestRe = regexp.MustCompile(`(?i)^[（(【\[]?\s*(OP|SP|OST|主题曲|片头曲|片尾曲|插曲)\s*[:：]`)
var noiseRe = regexp.MustCompile(`^(?:纯音乐|暂无歌词|请欣赏|无歌词)[，,。.、 ]*$`)
var creditWordRe = regexp.MustCompile(`(?i)作词|作曲|编曲|制作|监制|出品|录音|混音|母带|发行|版权|策划|统筹|翻译|校对|助理|后期|钢琴|贝斯|吉他|鼓|弦乐|合成器|打击|和声|合唱|音效|配唱|编写|混声|企划|Studio|Records|Publishing|Engineer|Producer|Composed|Arranger|Arrangement|Composer|Lyricist|Lyrics|Instrument|Mix(?:ing)?\s*Engineer|Mastering|Vocal|Chorus|Guitar|Bass|Drum|Piano|Keyboard|Synthes|Strings`)
var roleRe = regexp.MustCompile(`(?i)Backing|Vocals?|Recorded?\s*By|Recording|Directed|Direction|Design|Photograph|Styling|Make.?Up|Hair|Management|A&R|Marketing|Supervisor|Coordinator|Assisted|Mixed|Mastered|Executive|Producer|Lead|Chorus|Strings|Conductor|Orchestra|Programming|Guitarist|Drummer|Bassist|Keyboardist|Engineer|Editing|Editor|Promotion|Publicity|Legal|Licen`)
var dashRe = regexp.MustCompile(`[：:–—-]`)

func isCreditLine(text string) bool {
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
	if isCreditLine(latin) || isCreditLine(cjk) {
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
	if t == "" || isCreditLine(t) || noiseRe.MatchString(t) {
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
	twoLineFile := dupStarts >= maxInt(3, int(float64(n)*0.2))
	i := 0
	for i < n {
		if isCreditLine(entries[i].Text) {
			i++
			continue
		}
		a := entries[i]
		var b *Entry
		if i+1 < n {
			b = &entries[i+1]
		}
		var dt float64
		hasB := b != nil && !isCreditLine(b.Text)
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
					math.Abs(a.Start-entries[i-1].Start) <= sameTsTol && !isCreditLine(entries[i-1].Text) {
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
	cover := float64(len(out)) / float64(maxInt(1, n))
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

func bilingualProblems(entries []Entry, gap float64) []pair {
	var out []pair
	for _, p := range bilingualPairs(entries, gap) {
		if p.Kind != "ok" {
			out = append(out, p)
		}
	}
	return out
}

func standardizeBilingual(p Parsed, gap float64) (string, int) {
	return standardizeBilingualMode(p, gap, "inter")
}

// standardizeBilingualMode 支持三种写盘形态：
//
//	inter：同一时间戳，英文一行、中文一行（兼容旧行为）
//	merge：同一时间戳，英文 / 中文写在同一行
//	std  ：不整理，由调用方保留原文
func standardizeBilingualMode(p Parsed, gap float64, mode string) (string, int) {
	if normalizeBiMode(mode) == "std" {
		return renderParsed(p), 0
	}
	merge := normalizeBiMode(mode) == "merge"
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
			if pp.Kind != "ok" {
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

func normLine(text string) string {
	return strings.ToLower(normLineRe.ReplaceAllString(text, ""))
}

func duplicateLines(entries []Entry, tol float64) []Entry {
	var out []Entry
	seen := map[string]float64{}
	for _, e := range entries {
		k := normLine(e.Text)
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
		k := normLine(e.Text)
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

func safeFilename(name string) string {
	for _, ch := range []string{"/", "\\", ":", "*", "?", "\"", "<", ">", "|"} {
		name = strings.ReplaceAll(name, ch, "_")
	}
	name = strings.Join(strings.Fields(name), " ")
	name = strings.Trim(name, " .")
	if name == "" {
		return "untitled"
	}
	return name
}

func normKey(text string) string {
	text = strings.ToLower(toSimplified(strings.TrimSpace(width.Narrow.String(text))))
	text = bracketContentsRe.ReplaceAllString(text, "")
	text = nonWordRe.ReplaceAllString(text, "")
	return text
}

var trackNoPrefixRe = regexp.MustCompile(`(?i)^\s*(?:track|title|第|t)?\s*\d{1,3}\s*[.\-_、:）)]?\s*`)

func nameKey(text string) string {
	s := strings.ToLower(toSimplified(strings.TrimSpace(width.Narrow.String(text))))
	s = bracketContentsRe.ReplaceAllString(s, "")
	s = trackNoPrefixRe.ReplaceAllString(s, "")
	return nonWordRe.ReplaceAllString(s, "")
}

func sameName(a, b string) bool {
	ka, kb := nameKey(a), nameKey(b)
	na, nb := normKey(a), normKey(b)
	if ka != "" && kb != "" {
		if ka == kb {
			return true
		}
		if utf8.RuneCountInString(ka) >= 2 && utf8.RuneCountInString(kb) >= 2 &&
			(strings.Contains(ka, kb) || strings.Contains(kb, ka)) {
			return true
		}
	}
	// nameKey 会剥掉开头的音轨号（例如 "01 Hello" → "hello"），纯数字名
	// （《25》）会被整个剥空。以下几条兜底都必须只判「等价」，不能把
	// 真正不同的两张专辑判成同名，否则 tag_mismatch 会被错误清掉。
	// 1) 两边不剥音轨号的 normKey 完全相等：《25》/《25》、《1984》/《1984》。
	if na != "" && nb != "" && na == nb {
		return true
	}
	// 2) 两边 normKey 都为空：纯符号名（《!!!》/《***》），按去空白原文比较。
	if na == "" && nb == "" {
		return strings.TrimSpace(a) == strings.TrimSpace(b)
	}
	// 3) 一边被剥成空、另一边只保留剥离后的核心名：
	//    LRC [al:01 25] 与标签 25 —— 剥空侧的 normKey 等于对侧 nameKey。
	if ka == "" && kb != "" && na != "" && na == kb {
		return true
	}
	if kb == "" && ka != "" && nb != "" && nb == ka {
		return true
	}
	return false
}

var placeholderTiRe = regexp.MustCompile(`(?i)^(?:track|title|ti|song|第|t)?\d{1,3}(?:of\d{1,3})?$`)

func cleanMeta(s string) string {
	s = strings.ReplaceAll(s, "[", "")
	s = strings.ReplaceAll(s, "]", "")
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", "")
	return strings.TrimSpace(s)
}

func ensureMeta(text, title, artist string) string {
	title, artist = cleanMeta(title), cleanMeta(artist)
	if title == "" && artist == "" {
		return text
	}
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"), "\n")
	var head []string
	if title != "" {
		head = append(head, "[ti:"+title+"]")
		var keep []string
		for _, ln := range lines {
			if strings.HasPrefix(strings.ToLower(strings.TrimLeft(ln, " \t")), "[ti:") {
				continue
			}
			keep = append(keep, ln)
		}
		lines = keep
	}
	if artist != "" {
		head = append(head, "[ar:"+artist+"]")
		var keep []string
		for _, ln := range lines {
			if strings.HasPrefix(strings.ToLower(strings.TrimLeft(ln, " \t")), "[ar:") {
				continue
			}
			keep = append(keep, ln)
		}
		lines = keep
	}
	return strings.TrimSpace(strings.Join(append(head, lines...), "\n")) + "\n"
}

func metaMismatch(p Parsed, title, artist string, albums ...string) []string {
	var out []string
	mti, mar := p.Meta["ti"], p.Meta["ar"]
	if mti != "" && title != "" {
		k := normKey(mti)
		if !(k != "" && placeholderTiRe.MatchString(k)) {
			if !sameName(mti, title) {
				out = append(out, fmt.Sprintf("LRC 抬头标题「%s」与标签「%s」不一致", mti, title))
			}
		}
	}
	if mar != "" && artist != "" {
		// 先整体比一次：艺人名含 & / 、 时下面会拆开逐个比，
		// 像「A&B」「周/李」这种每段只有一个字的名字会因为
		// sameName 要求至少两个字而误判不符。整体相等时直接通过。
		ok := sameName(artist, mar)
		if !ok {
			for _, part := range regexp.MustCompile(`[&/,、]`).Split(artist, -1) {
				if strings.TrimSpace(part) != "" && sameName(strings.TrimSpace(part), mar) {
					ok = true
					break
				}
				if strings.TrimSpace(part) != "" && sameName(part, mar) {
					ok = true
					break
				}
			}
		}
		if !ok {
			out = append(out, fmt.Sprintf("LRC 抬头演唱者「%s」与标签「%s」不一致", mar, artist))
		}
	}
	if len(albums) > 0 {
		mal, album := strings.TrimSpace(p.Meta["al"]), strings.TrimSpace(albums[0])
		if mal != "" && album != "" && !sameName(mal, album) {
			out = append(out, fmt.Sprintf("LRC 抬头专辑「%s」与标签「%s」不一致", mal, album))
		}
	}
	return out
}

func md5Hex(data []byte) string {
	sum := md5.Sum(data) // #nosec G401 -- 兼容已落库的文件签名/导出指纹，不是安全校验
	return hex.EncodeToString(sum[:])
}

package core

// 文件名与元数据工具：安全文件名、归一键、同名判定、元数据完整性校验。
import (
	"crypto/md5" // #nosec G501 -- 仅用于已落库的文件指纹兼容，不是安全校验
	"encoding/hex"
	"fmt"
	"golang.org/x/text/unicode/norm"
	"golang.org/x/text/width"
	"regexp"
	"strings"
	"unicode/utf8"
)

// maxSafeFilenameBytes 是 SafeFilename 的字节上限：留出扩展名（如 .lrc）的余量，
// 让拼接后的单段文件名仍不超过常见文件系统的 255 字节限制。
const maxSafeFilenameBytes = 240

// windowsReservedNames 是 Windows 设备名（不区分大小写，带扩展名同样被占用）。
var windowsReservedNames = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true,
	"COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true,
	"LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

// IsWindowsReservedName 判断名字是否命中 Windows 保留设备名。
// 只看第一个点之前的部分，并忽略尾部空格/点；目录模板和文件名清洗共用这一份清单。
func IsWindowsReservedName(name string) bool {
	stem := name
	if i := strings.IndexByte(stem, '.'); i >= 0 {
		stem = stem[:i]
	}
	return windowsReservedNames[strings.ToUpper(strings.TrimRight(stem, " ."))]
}

// SafeFilename 把任意文本清洗成可跨平台用作单段文件名的字符串：
// 替换非法字符、去掉控制字符、折叠空白，转义 Windows 保留设备名，
// 并按 UTF-8 边界截断到字节上限。
func SafeFilename(name string) string {
	name = strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			return '_'
		}
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, name)
	name = strings.Join(strings.Fields(name), " ")
	name = strings.Trim(name, " .")
	if name == "" {
		return "untitled"
	}
	// Windows 判定设备名时只看第一个点之前、并忽略尾部空格/点的部分。
	if IsWindowsReservedName(name) {
		name = "_" + name
	}
	if len(name) > maxSafeFilenameBytes {
		cut := maxSafeFilenameBytes
		for cut > 0 && !utf8.RuneStart(name[cut]) {
			cut--
		}
		name = strings.TrimRight(name[:cut], " .")
		if name == "" {
			return "untitled"
		}
	}
	return name
}
func NormKey(text string) string {
	trimmed := strings.TrimSpace(text)
	if out, ok := normKeyASCII(trimmed); ok {
		return out
	}
	// 先做 Unicode NFC：macOS 文件名/标签常是分解形式（e + 组合重音），
	// 不合并的话 nonWordRe 会把组合附加符号删掉，和预组合形式对不上。
	text = norm.NFC.String(strings.TrimSpace(width.Narrow.String(text)))
	text = strings.ToLower(ToSimplified(text))
	text = bracketContentsRe.ReplaceAllString(text, "")
	text = nonWordRe.ReplaceAllString(text, "")
	return text
}

// normKeyASCII 是纯 ASCII 的快速路径：全角折半角/NFC/繁转简都是恒等变换，
// 直接按 bracketContentsRe + nonWordRe 的等价规则扫描，省掉 x/text 与正则开销。
func normKeyASCII(s string) (string, bool) {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return "", false
		}
	}
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '(' || c == '[' {
			end := i + 1
			for end < len(s) && s[end] != '\n' && s[end] != ')' && s[end] != ']' {
				end++
			}
			if end < len(s) && s[end] != '\n' {
				i = end
				continue
			}
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			out = append(out, c)
		}
	}
	return string(out), true
}

var trackNoPrefixRe = regexp.MustCompile(`(?i)^\s*(?:track|title|第|t)?\s*\d{1,3}\s*[.\-_、:）)]?\s*`)

func nameKey(text string) string {
	s := norm.NFC.String(strings.TrimSpace(width.Narrow.String(text)))
	s = strings.ToLower(ToSimplified(s))
	s = bracketContentsRe.ReplaceAllString(s, "")
	s = trackNoPrefixRe.ReplaceAllString(s, "")
	return nonWordRe.ReplaceAllString(s, "")
}
func SameName(a, b string) bool {
	ka, kb := nameKey(a), nameKey(b)
	na, nb := NormKey(a), NormKey(b)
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

var PlaceholderTiRe = regexp.MustCompile(`(?i)^(?:track|title|ti|song|第|t)?\d{1,3}(?:of\d{1,3})?$`)

func CleanMeta(s string) string {
	s = strings.ReplaceAll(s, "[", "")
	s = strings.ReplaceAll(s, "]", "")
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", "")
	return strings.TrimSpace(s)
}
func ensureMeta(text, title, artist string) string {
	title, artist = CleanMeta(title), CleanMeta(artist)
	if title == "" && artist == "" {
		return text
	}
	// 补抬头要保住源文件的换行风格：以前无条件用 \n 拼回，CRLF 文件被改成
	// LF，整份 diff 看起来全变了（也会让「只改了抬头」的备份失真）。
	eol := detectEOL(text)
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n"), "\n")
	var head []string
	if title != "" {
		head = append(head, "[ti:"+title+"]")
		var keep []string
		for _, ln := range lines {
			if m := MetaTagRe.FindStringSubmatch(strings.TrimSpace(ln)); m != nil && strings.EqualFold(m[1], "ti") {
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
			if m := MetaTagRe.FindStringSubmatch(strings.TrimSpace(ln)); m != nil && strings.EqualFold(m[1], "ar") {
				continue
			}
			keep = append(keep, ln)
		}
		lines = keep
	}
	body := strings.TrimSpace(strings.Join(append(head, lines...), "\n"))
	if eol == "\n" {
		return body + "\n"
	}
	return strings.ReplaceAll(body, "\n", eol) + eol
}
func MetaMismatch(p Parsed, title, artist string, albums ...string) []string {
	var out []string
	mti, mar := p.Meta["ti"], p.Meta["ar"]
	if mti != "" && title != "" {
		k := NormKey(mti)
		if !(k != "" && PlaceholderTiRe.MatchString(k)) {
			if !SameName(mti, title) {
				out = append(out, fmt.Sprintf("LRC 抬头标题「%s」与标签「%s」不一致", mti, title))
			}
		}
	}
	if mar != "" && artist != "" {
		// 先整体比一次：艺人名含 & / 、 时下面会拆开逐个比，
		// 像「A&B」「周/李」这种每段只有一个字的名字会因为
		// sameName 要求至少两个字而误判不符。整体相等时直接通过。
		ok := SameName(artist, mar)
		if !ok {
			for _, part := range regexp.MustCompile(`[&/,、]`).Split(artist, -1) {
				if strings.TrimSpace(part) != "" && SameName(strings.TrimSpace(part), mar) {
					ok = true
					break
				}
				if strings.TrimSpace(part) != "" && SameName(part, mar) {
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
		if mal != "" && album != "" && !SameName(mal, album) {
			out = append(out, fmt.Sprintf("LRC 抬头专辑「%s」与标签「%s」不一致", mal, album))
		}
	}
	return out
}
func Md5Hex(data []byte) string {
	sum := md5.Sum(data) // #nosec G401 -- 兼容已落库的文件签名/导出指纹，不是安全校验
	return hex.EncodeToString(sum[:])
}

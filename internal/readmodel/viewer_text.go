package readmodel

// 只读投影文案脱敏：把自由文本/结构化参数里的绝对路径收成文件名。
// 纯文本规则放在 app，供配置访客投影、任务快照与 HTTP 请求层共用同一口径。

import (
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// 备注自由文本里可能出现的绝对路径形态：Windows 盘符（C:\... 或 C:/...）、
// UNC（\\server\share\...）、Unix 绝对路径（/home/...）。
// 路径段允许内含空格（`/vol1/My Music/x.lrc`）：空格只出现在段内、且后面必须还有
// 非空格字符，避免把「/vol1/x 失败」里的普通文字一起吃进路径。
const notePathSeg = `[^\s\\/]+(?:[ \t][^\s\\/]+)*`

var (
	// noteURLRe 先摘掉 URL：放宽后的绝对路径正则会把 https://host/a/b 的路径部分当成本地
	// 路径，替换成 `b` 会破坏日志原文。
	noteURLRe    = regexp.MustCompile(`(?i)\b(?:https?|ftp)://[^\s]+`)
	winAbsPathRe = regexp.MustCompile(`(?i)\b[A-Za-z]:[\\/]` + notePathSeg + `(?:[\\/]` + notePathSeg + `)*|\\\\[^\s\\/]+\\[^\s\\/]+(?:\\` + notePathSeg + `)*`)
	// unixAbsPathRe 额外要求两点，避免把普通数字串当路径改写：
	//  1) 前面是开头、标点，或中日韩字符（`320/44100`、`a/b` 这类数字/拉丁字母串不能命中；
	//     但中文紧贴路径如「见/vol1/x」必须能命中，否则整段路径原样泄漏）；
	//  2) 至少两段（`/44100` 这种单段不像绝对路径，漏脱敏也只丢一个斜杠）。
	// 前导字符用捕获组带回来，替换时原样拼回。
	unixAbsPathRe = regexp.MustCompile(`(^|[^\p{L}\p{N}_/]|[\p{Han}\p{Hiragana}\p{Katakana}\p{Hangul}])((?:/` + notePathSeg + `){2,})`)
)

// PathBaseName 取跨平台路径的文件名：先统一成 `/` 再取 Base。
//
// 生产环境（Linux NAS）的 filepath.Base 不把 `\` 当分隔符，Windows 路径
// `C:\Music\x.lrc` 会被原样返回，脱敏等于没做；这里统一按 POSIX 语义取。
func PathBaseName(p string) string {
	p = strings.ReplaceAll(p, `\`, `/`)
	if p == "" || p == "/" {
		return p
	}
	p = strings.TrimRight(p, "/")
	if p == "" {
		return "/"
	}
	return path.Base(p)
}

// MaskNoteText 是纯粹的路径脱敏：把自由文本里的绝对路径收成文件名。
// hints 内已知路径优先替换，再按任意绝对路径形态兜底。
func MaskNoteText(text string, hints ...string) string {
	if text == "" {
		return text
	}
	// 先用占位符摘掉 URL 再脱敏，最后还原：否则 `https://host/a/b` 会被当成绝对路径
	// 收成 `b`，备注原文就被破坏了。
	var urls []string
	text = noteURLRe.ReplaceAllStringFunc(text, func(u string) string {
		urls = append(urls, u)
		return "\x00u" + strconv.Itoa(len(urls)-1) + "\x00"
	})
	for _, h := range hints {
		if h == "" || !strings.Contains(text, h) {
			continue
		}
		text = strings.ReplaceAll(text, h, PathBaseName(h))
	}
	text = winAbsPathRe.ReplaceAllStringFunc(text, PathBaseName)
	text = unixAbsPathRe.ReplaceAllStringFunc(text, func(m string) string {
		// 第一个 rune 是前导分隔符（非字母数字），原样保留，只脱敏其后的路径。
		r, size := utf8.DecodeRuneInString(m)
		if r == '/' {
			return PathBaseName(m)
		}
		return m[:size] + PathBaseName(m[size:])
	})
	for i, u := range urls {
		text = strings.ReplaceAll(text, "\x00u"+strconv.Itoa(i)+"\x00", u)
	}
	return text
}

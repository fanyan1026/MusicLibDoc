package core

// 文件名里的「音轨号前缀」只有一份实现：扫描阶段（还原歌名、判空名）和整理阶段
// （从文件名取标题）用的是同一条规则。以前两边各写一份，规则已经分叉——扫描侧
// 认「Track 01 / #1 / 第01 / 01、」，整理侧只认「01 - / 01. / 01 」——同一个文件名
// 在扫描和整理时剥出来的歌名可能不同，整理就会按错误的名字去匹配专辑。

import (
	"regexp"
	"strings"
	"unicode"
)

var (
	// TrackNoRe 匹配音轨号前缀（`01 - `/`04.`/`04 `/`01、`/`01/02 `），但分隔符是必须的。
	TrackNoRe = regexp.MustCompile(`^(\d{1,3})(?:\s*[/∕／]\s*\d{1,3})?\s*[.\-_、 ]\s*`)
	// TrackNoHeadRe 匹配音轨号前缀（`Track 01 `/`#1 `/`第01 `/`01 `），但要求后面必须还有内容。
	TrackNoHeadRe = regexp.MustCompile(`(?i)^\s*(?:track|#|第)?\s*(\d{1,3})(?:\s*[/∕／]\s*\d{1,3})?\s+`)
)

// StripTrackPrefix 从文件名主干里剥掉音轨号前缀，返回剩下的标题。
// 剥完没有实质内容（名字本身就是「01」「01 -」这类）时返回原串：宁可留着数字，
// 也不产出空标题或只剩标点的标题——那会拼出「/.flac」「/-」这种路径。
func StripTrackPrefix(stem string) string {
	s := strings.TrimSpace(stem)
	if TrackNoRe.MatchString(s) {
		if after := strings.TrimSpace(TrackNoRe.ReplaceAllString(s, "")); hasContent(after) {
			return after
		}
	}
	if TrackNoHeadRe.MatchString(s) {
		if after := strings.TrimSpace(TrackNoHeadRe.ReplaceAllString(s, "")); hasContent(after) {
			return after
		}
	}
	return s
}

// hasContent 判断剥完的字符串里还剩字母或数字（纯标点/空格算没内容）。
func hasContent(s string) bool {
	return strings.TrimFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	}) != ""
}

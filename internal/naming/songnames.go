package naming

// 曲目文件名、稳定 ID 与占位歌词模板：纯命名规则，供扫描、修复与读模型共用，
// 不依赖扫描/存储等流程包。

import (
	"crypto/sha1" // #nosec G505 -- 仅用于稳定曲目 ID，不是安全哈希；换算法会改库内主键
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// InstrumentalLrc 是纯音乐占位歌词模板。
const InstrumentalLrc = "[ti:%s]\n[ar:%s]\n[al:%s]\n[by:乐库医生]\n[00:00.00]纯音乐，请欣赏\n"

// TitleFromStem 在无标题标签时从文件名还原歌名。
// 命名格式是「音轨号 - 歌名 - 歌手」，最后一段常是歌手名；若最后一段与标签
// 歌手/目录推断歌手一致，就取它前面的部分当歌名。
func TitleFromStem(stem, tagArtist, dirArtist string) string {
	clean := core.StripTrackPrefix(stem)
	parts := strings.Split(clean, " - ")
	if len(parts) >= 2 {
		last := strings.TrimSpace(parts[len(parts)-1])
		if last != "" && (SameAudioName(last, tagArtist) || SameAudioName(last, dirArtist)) {
			title := strings.TrimSpace(strings.Join(parts[:len(parts)-1], " - "))
			if title != "" {
				return title
			}
		}
	}
	if clean != "" {
		return clean
	}
	return stem
}

// TrackID 由逻辑路径生成稳定曲目 ID；换算法会破坏已有曲库主键。
func TrackID(path string) string {
	h := sha1.Sum([]byte(path)) // #nosec G401 -- 稳定曲目 ID，非安全用途；换算法会破坏已有曲库
	return hex.EncodeToString(h[:])[:16]
}

var (
	trackSepRe     = regexp.MustCompile(`[/∕／\\]`)
	trackNoQuickRe = regexp.MustCompile(`\d{1,4}`)
	discTrackTagRe = regexp.MustCompile(`^\s*\d{1,2}\s*-\s*(\d{1,4})\s*$`)
)

// NormTrackNo 把标签/文件名里的音轨号归一成 3 位数字；无合法正数时返回空串。
func NormTrackNo(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	parts := trackSepRe.Split(s, -1)
	s = parts[0]
	// "1-05" 是常见的「碟号-曲号」写法，曲号应取后一段 05 而不是碟号 01。
	if m := discTrackTagRe.FindStringSubmatch(s); m != nil {
		s = m[1]
	}
	m := trackNoQuickRe.FindString(s)
	if m == "" {
		return ""
	}
	n, _ := strconv.Atoi(m)
	if n <= 0 {
		return ""
	}
	if n > 999 {
		return fmt.Sprintf("%d", n)
	}
	return fmt.Sprintf("%03d", n)
}

// ParseTrackNo 解析标签里的曲号：支持 "7"、"07"、"7/12"、"1-05" 等写法。
// 返回解析出的非负整数与是否成功；解析不出时不把未知值当成 0。
func ParseTrackNo(raw string) (int, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	if i := strings.IndexAny(s, "/／\\"); i >= 0 {
		s = s[:i]
	}
	if m := discTrackTagRe.FindStringSubmatch(s); m != nil {
		s = m[1]
	}
	m := trackNoQuickRe.FindString(s)
	if m == "" {
		return 0, false
	}
	n, err := strconv.Atoi(m)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

// DiscNo 解析碟号（支持 "2"、"2/3"、"Disc 2" 等）；解析不出返回 0。
func DiscNo(raw string) int {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0
	}
	if i := strings.IndexAny(s, "/／\\"); i >= 0 {
		s = s[:i]
	}
	m := trackNoQuickRe.FindString(s)
	if m == "" {
		return 0
	}
	n, err := strconv.Atoi(m)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

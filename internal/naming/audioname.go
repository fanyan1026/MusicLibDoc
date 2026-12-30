package naming

// 音频名、专辑展示名与兜底专辑标记的纯字符串规则。
// 不依赖扫描、存储或媒体包，供扫描流程与曲库读模型共用。

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

var (
	versionSuffixRe = regexp.MustCompile(`\s*(?:\[[^\]]*\]|\([^)]*\)|\{[^}]*\})\s*$`)
	anyBracketRe    = regexp.MustCompile(`[\[(（【]\s*[^\]）)】]*[\])）】]`)
	nameJunkRe      = regexp.MustCompile(`[^\p{L}\p{N}]`)
)

// AudioNameKey 生成用于判重的音频名归一键。
func AudioNameKey(name string) string {
	s := core.ToSimplified(strings.TrimSpace(name))
	s = anyBracketRe.ReplaceAllString(s, "")
	// core.TrackNoRe 和 core.TrackNoHeadRe 都可能把 "707 "（数字+末尾空格）当成前缀删掉。
	// 只有替换后还有实质内容时才接受，避免 "707 (伴奏)" 被删空。
	if after := core.TrackNoRe.ReplaceAllString(s, ""); strings.TrimSpace(after) != "" {
		s = after
	}
	if after := core.TrackNoHeadRe.ReplaceAllString(s, ""); strings.TrimSpace(after) != "" {
		s = after
	}
	s = nameJunkRe.ReplaceAllString(s, "")
	return strings.ToLower(s)
}

// AudioName 是一次规范化后的结果，用于批量比较。
type AudioName struct {
	key   string
	blank string // key 为空（整串都是标点等）时，退化比较用的「去音轨号原串」
}

// AudioNameOf 规范化单个音频名。
func AudioNameOf(s string) AudioName {
	if k := AudioNameKey(s); k != "" {
		return AudioName{key: k}
	}
	return AudioName{blank: strings.TrimSpace(core.TrackNoRe.ReplaceAllString(s, ""))}
}

// Same 比较两个已规范化的音频名。
func (a AudioName) Same(b AudioName) bool {
	if a.key == "" && b.key == "" {
		// 两个 key 都空（比如标题是 "-"，被 nameJunkRe 清空）：
		// 比较去掉音轨号后的原始文件名，相同则匹配。
		return a.blank != "" && a.blank == b.blank
	}
	if a.key == "" || b.key == "" {
		return false
	}
	return sameAudioKeys(a.key, b.key)
}

func sameAudioKeys(ka, kb string) bool {
	if ka == kb {
		return true
	}
	// 子串匹配：两个 key 都 ≥2 字符时才做（避免 "a" 匹配 "abc"）。
	// 但单字符数字也允许——比如 "1"（#1 的 key）是 "imaginedragons1" 的子串。
	if utf8.RuneCountInString(ka) >= 2 && utf8.RuneCountInString(kb) >= 2 {
		return strings.Contains(ka, kb) || strings.Contains(kb, ka)
	}
	// 单字符数字：只允许数字（0-9），不允许字母（避免 "a" 匹配 "abc"）
	if len(ka) == 1 && ka[0] >= '0' && ka[0] <= '9' {
		return strings.Contains(kb, ka)
	}
	if len(kb) == 1 && kb[0] >= '0' && kb[0] <= '9' {
		return strings.Contains(ka, kb)
	}
	return false
}

// SameAudioName 判断两个音频名是否指向同一首歌。
func SameAudioName(a, b string) bool {
	return AudioNameOf(a).Same(AudioNameOf(b))
}

// StripVersionSuffix 反复去掉名称末尾的版本括号后缀。
func StripVersionSuffix(name string) string {
	s := strings.TrimSpace(name)
	prev := "\x00"
	for s != "" && s != prev {
		prev = s
		s = strings.TrimSpace(versionSuffixRe.ReplaceAllString(s, ""))
	}
	return s
}

// StripAlbumFallbackMarker 把「未分类专辑（X）」/「未分类专辑 (X)」还原为 X。
func StripAlbumFallbackMarker(s string) string {
	s = strings.TrimSpace(s)
	for _, pair := range [][2]string{{"未分类专辑（", "）"}, {"未分类专辑（", ")"}, {"未分类专辑 (", ")"}, {"未分类专辑(", ")"}} {
		if strings.HasPrefix(s, pair[0]) && strings.HasSuffix(s, pair[1]) && len(s) > len(pair[0])+len(pair[1]) {
			if inner := strings.TrimSpace(s[len(pair[0]) : len(s)-len(pair[1])]); inner != "" {
				return inner
			}
		}
	}
	return s
}

// AlbumDisplayName 统一专辑显示名的优先级：专辑标签优先，目录名只做兜底。
// 目录兜底时明确标成「未分类专辑（目录名）」，避免把 /音乐/2 这类裸目录名
// 直接显示成一张叫「2」的专辑。
func AlbumDisplayName(albumTag, dirAlbum string) string {
	if name := CleanAlbumName(albumTag); name != "" {
		return name
	}
	if dir := CleanAlbumName(dirAlbum); dir != "" {
		return "未分类专辑（" + dir + "）"
	}
	return "未分类专辑"
}

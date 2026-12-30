package scan

import (
	"crypto/sha1" // #nosec G505 -- 仅用于稳定曲目/歌手 ID，不是安全哈希；换算法会改库内主键
	"encoding/hex"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/fanyan1026/MusicLibDoc/internal/artistkey"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/naming"
)

func fileExt(p string) string { return strings.ToLower(filepath.Ext(p)) }

// titleFromStem 在无标题标签时从文件名还原歌名。
// 本项目命名格式是「音轨号 - 歌名 - 歌手」，最后一段常是歌手名；直接取
// 最后一段会把整张 Taylor Swift 的曲目 title 都写成「Taylor Swift」。
// 若最后一段与标签歌手/目录推断歌手一致，就取它前面的部分当歌名。
func TitleFromStem(stem, tagArtist, dirArtist string) string {
	return titleFromStem(stem, tagArtist, dirArtist)
}

func titleFromStem(stem, tagArtist, dirArtist string) string {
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

// audioName 是一次规范化后的结果，用于批量比较。
// 判重（DuplicateLyrics）要对同一份歌词的曲目两两比较，若每比较一对就重跑
// AudioNameKey（繁简转换 + 4 条正则），几千首共用歌词时就是几秒纯 CPU；
// 先按曲目算一次、再拿结果比较，判定语义不变。
type audioName struct {
	key   string
	blank string // key 为空（整串都是标点等）时，退化比较用的「去音轨号原串」
}

func audioNameOf(s string) audioName {
	if k := AudioNameKey(s); k != "" {
		return audioName{key: k}
	}
	return audioName{blank: strings.TrimSpace(core.TrackNoRe.ReplaceAllString(s, ""))}
}

// same 是 SameAudioName 的比较部分：两个 key 都已算好，只做字符串判断。
func (a audioName) same(b audioName) bool {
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

func SameAudioName(a, b string) bool {
	return audioNameOf(a).same(audioNameOf(b))
}

func stripVersionSuffix(name string) string {
	s := strings.TrimSpace(name)
	prev := "\x00"
	for s != "" && s != prev {
		prev = s
		s = strings.TrimSpace(versionSuffixRe.ReplaceAllString(s, ""))
	}
	return s
}

func normTrackNo(raw string) string {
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

// trackTagText 优先取音频标签原值（类型化 tag_* 字段）；记录里保存过标签探测值
// 时，即使标签为空也不再回落到文件名/目录推导出来的显示值。
func trackTagText(track model.Track, rawKey, legacyKey string) string {
	switch rawKey {
	case "tag_title":
		if track.HasTagTitle() {
			return strings.TrimSpace(track.TagTitle)
		}
	case "tag_track":
		if track.HasTagTrack() {
			return strings.TrimSpace(track.TagTrack)
		}
	case "tag_artist":
		if track.HasTagArtist() {
			return strings.TrimSpace(track.TagArtist)
		}
	}
	switch legacyKey {
	case "title":
		return strings.TrimSpace(track.Title)
	case "track_no":
		return strings.TrimSpace(track.TrackNo)
	case "artist":
		return strings.TrimSpace(track.Artist)
	}
	return ""
}

// AudioRenameTarget 按音频元数据生成目标文件名：
// 音轨号 - 歌名 - 歌手，缺少音轨号时退化为 歌名 - 歌手。
func AudioRenameTarget(track model.Track) string {
	path := track.Path
	if path == "" {
		return ""
	}
	title := trackTagText(track, "tag_title", "title")
	if title == "" {
		return ""
	}
	parts := []string{}
	if trackNo := normTrackNo(trackTagText(track, "tag_track", "track_no")); trackNo != "" {
		parts = append(parts, trackNo)
	}
	parts = append(parts, title)
	if artist := trackTagText(track, "tag_artist", "artist"); artist != "" {
		parts = append(parts, artist)
	}
	ext := filepath.Ext(path)
	base := core.SafeFilename(strings.Join(parts, " - "))
	// NAS 上常见的 ext4/Btrfs 文件名上限是 255 字节；元数据里的歌名/歌手
	// 可能很长，先按 UTF-8 安全截断，避免 rename 直接 ENAMETOOLONG。
	if max := 255 - len(ext); max > 0 && len([]byte(base)) > max {
		runes := []rune(base)
		for len(runes) > 0 && len([]byte(string(runes))) > max {
			runes = runes[:len(runes)-1]
		}
		base = string(runes)
	}
	return base + ext
}

func TrackID(path string) string {
	h := sha1.Sum([]byte(path)) // #nosec G401 -- 稳定曲目 ID，非安全用途；换算法会破坏已有曲库
	return hex.EncodeToString(h[:])[:16]
}

func groupKey(s string) string {
	return artistkey.GroupKey(s)
}

func splitDisc(name string) (string, int) {
	return naming.SplitDisc(name)
}

func ParseArtistDir(path string) (artist, album string, disc int, albumRaw, discDir string) {
	d := filepath.Dir(path)
	name := filepath.Base(d)
	if naming.IsDiscDirName(name) {
		discDir = name
		digits := nonDigitRe.ReplaceAllString(name, "")
		if v, err := strconv.Atoi(digits); err == nil {
			disc = v
		}
		d = filepath.Dir(d)
		name = filepath.Base(d)
	}
	// 「歌曲 / 音乐 / 无损」这类只是容器目录，不是专辑层。
	// 跳过它再取专辑与歌手，避免把「中文歌手/张韶涵/荒芜之境/歌曲」误判成
	// 歌手=荒芜之境、专辑=歌曲，进而误报「标签不符」甚至把歌手标签改坏。
	if filepath.Dir(d) != d && naming.IsContainerDirName(name) {
		parent := filepath.Dir(d)
		if pname := filepath.Base(parent); pname != "" && pname != "." &&
			!naming.IsContainerDirName(pname) {
			d, name = parent, pname
		}
	}
	albumRaw = name
	base, disc2 := splitDisc(albumRaw)
	if disc == 0 {
		disc = disc2
	}
	artist = filepath.Base(filepath.Dir(d))
	if naming.IsDiscDirName(artist) {
		artist = filepath.Base(filepath.Dir(filepath.Dir(d)))
	}
	if base == "" {
		base = albumRaw
	}
	return artist, base, disc, albumRaw, discDir
}

func LooksLikeAlbumFolder(name string) bool { return naming.LooksLikeAlbumFolder(name) }

// looksLikeAlbumAsArtist 判断标签里的 album_artist 其实是不是「专辑目录名」。
func looksLikeAlbumAsArtist(tag, albumDir string) bool {
	return naming.LooksLikeAlbumAsArtist(tag, albumDir)
}

// inferArtistFromAlbumDir 从专辑目录层级往上找回真正的歌手目录名。
func inferArtistFromAlbumDir(albumDir string) string {
	return naming.InferArtistFromAlbumDir(albumDir)
}

// ---------------- 专辑名规范化 ----------------

// 热路径正则：以下函数在扫描 Walk 回调里每首歌都调，预编译避免每次 MustCompile 的 map 查找+锁开销。
var (
	multiSpaceRe   = regexp.MustCompile(`\s{2,}`)
	trackSepRe     = regexp.MustCompile(`[/∕／\\]`)
	trackNoQuickRe = regexp.MustCompile(`\d{1,4}`)
	discTrackTagRe = regexp.MustCompile(`^\s*\d{1,2}\s*-\s*(\d{1,4})\s*$`)
	nonDigitRe     = regexp.MustCompile(`\D`)
)

// stripAlbumFallbackMarker 把「未分类专辑（X）」/「未分类专辑 (X)」还原为 X。
// album_name 在缺 album 标签时会被写成兜底显示名，它只适合未匹配时当专辑名用；
// 一旦匹配成功，再拿它当「文件夹名」展示会让人误以为还没匹配。
func stripAlbumFallbackMarker(s string) string {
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

// 纯字符串规则已下沉到 internal/naming；保留导出包装供扫描内部与旧测试调用，
// provider/albummeta 等非扫描调用方应直接依赖 naming，避免反向依赖 scan。
func CleanAlbumName(name string) string { return naming.CleanAlbumName(name) }
func NumeralToDigits(s string) string   { return naming.NumeralToDigits(s) }

// ---------------- 歌手归一化 ----------------

var (
	// feat/ft 前必须有词边界或分隔符，避免把 Taylor Swift 结尾的 "ft" 当成
	// feat 缩写切掉（实测把歌手显示成 "Taylor Swi"）。\b 只覆盖 ASCII 边界，
	// 中文歌手后直接跟 ft 的场景（周杰伦ft.）也允许。
	featCutRe   = regexp.MustCompile(`(?i)(?:\s*[,，]?\s*\b(?:feat\.?|ft\.?|featuring|with)\b\s*)|(?:[,，]?\s*(?:合唱|伴唱|和声|助唱))`)
	artistSepRe = regexp.MustCompile(`(?i)[&/、,;＋+]\s*|\s+x\s+`)
	instRe      = regexp.MustCompile(`(?i)(instrumental|纯音乐|纯伴奏|无人声|无vocal|no\s+vocals?|\binst\.?\b|\bbgm\b|演奏版|背景音乐)`)
)

var variousNames = map[string]bool{}
var otherNames = map[string]bool{}

func shortHash(s string) string {
	h := sha1.Sum([]byte(s)) // #nosec G401 -- 稳定歌手/专辑 ID，非安全用途；换算法会破坏已有曲库关联
	return hex.EncodeToString(h[:])[:12]
}

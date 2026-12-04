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

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func fileExt(p string) string { return strings.ToLower(filepath.Ext(p)) }

func stripTrackPrefix(stem string) string {
	s := strings.TrimSpace(stem)
	if trackNoRe.MatchString(s) {
		if after := strings.TrimSpace(trackNoRe.ReplaceAllString(s, "")); after != "" {
			return after
		}
	}
	if trackNoHeadRe.MatchString(s) {
		if after := strings.TrimSpace(trackNoHeadRe.ReplaceAllString(s, "")); after != "" {
			return after
		}
	}
	return s
}

func AudioNameKey(name string) string {
	s := core.ToSimplified(strings.TrimSpace(name))
	s = anyBracketRe.ReplaceAllString(s, "")
	// trackNoRe 和 trackNoHeadRe 都可能把 "707 "（数字+末尾空格）当成前缀删掉。
	// 只有替换后还有实质内容时才接受，避免 "707 (伴奏)" 被删空。
	if after := trackNoRe.ReplaceAllString(s, ""); strings.TrimSpace(after) != "" {
		s = after
	}
	if after := trackNoHeadRe.ReplaceAllString(s, ""); strings.TrimSpace(after) != "" {
		s = after
	}
	s = nameJunkRe.ReplaceAllString(s, "")
	return strings.ToLower(s)
}

func SameAudioName(a, b string) bool {
	ka, kb := AudioNameKey(a), AudioNameKey(b)
	if ka == "" && kb == "" {
		// 两个 key 都空（比如标题是 "-"，被 nameJunkRe 清空）：
		// 比较去掉音轨号后的原始文件名，相同则匹配。
		sa := strings.TrimSpace(trackNoRe.ReplaceAllString(a, ""))
		sb := strings.TrimSpace(trackNoRe.ReplaceAllString(b, ""))
		return sa != "" && sa == sb
	}
	if ka == "" || kb == "" {
		return false
	}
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

// tagText 优先取音频标签原值；记录里已有 tag_* 字段时，
// 即使标签为空也不再回落到文件名/目录推导出来的显示值。
func tagText(track Obj, rawKey, legacyKey string) string {
	if v, ok := track[rawKey]; ok {
		return strings.TrimSpace(core.Str(v))
	}
	return strings.TrimSpace(core.Str(track[legacyKey]))
}

// AudioRenameTarget 按音频元数据生成目标文件名：
// 音轨号 - 歌名 - 歌手，缺少音轨号时退化为 歌名 - 歌手。
func AudioRenameTarget(track Obj) string {
	path := core.Str(track["path"])
	if path == "" {
		return ""
	}
	title := tagText(track, "tag_title", "title")
	if title == "" {
		return ""
	}
	parts := []string{}
	if trackNo := normTrackNo(tagText(track, "tag_track", "track_no")); trackNo != "" {
		parts = append(parts, trackNo)
	}
	parts = append(parts, title)
	if artist := tagText(track, "tag_artist", "artist"); artist != "" {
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
	return groupKeyRe.ReplaceAllString(strings.ToLower(s), "")
}

func splitDisc(name string) (string, int) {
	s := strings.TrimSpace(name)
	loc := discInNameRe.FindStringSubmatchIndex(s)
	if loc == nil {
		return s, 0
	}
	base := strings.Trim(s[:loc[0]]+s[loc[1]:], " -_[]()（）")
	base = multiSpaceRe.ReplaceAllString(base, " ")
	disc := 0
	if v, err := strconv.Atoi(s[loc[2]:loc[3]]); err == nil {
		disc = v
	}
	return base, disc
}

func ParseArtistDir(path string) (artist, album string, disc int, albumRaw, discDir string) {
	d := filepath.Dir(path)
	name := filepath.Base(d)
	if discDirRe.MatchString(strings.TrimSpace(name)) {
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
	if filepath.Dir(d) != d && rootDirNames[strings.ToLower(strings.TrimSpace(name))] {
		parent := filepath.Dir(d)
		if pname := filepath.Base(parent); pname != "" && pname != "." &&
			!rootDirNames[strings.ToLower(strings.TrimSpace(pname))] {
			d, name = parent, pname
		}
	}
	albumRaw = name
	base, disc2 := splitDisc(albumRaw)
	if disc == 0 {
		disc = disc2
	}
	artist = filepath.Base(filepath.Dir(d))
	if discDirRe.MatchString(strings.TrimSpace(artist)) {
		artist = filepath.Base(filepath.Dir(filepath.Dir(d)))
	}
	if base == "" {
		base = albumRaw
	}
	return artist, base, disc, albumRaw, discDir
}

var rootDirNames = map[string]bool{
	"music": true, "musics": true, "音乐": true, "歌曲": true, "audio": true, "audios": true,
	"下载": true, "无损": true, "mp3": true, "flac": true, "media": true, "媒体库": true,
	"music library": true, "library": true,
	// 常见按语种/类型分类的容器目录，也不是「歌手文件夹」
	"中文歌手": true, "华语歌手": true, "英文歌手": true, "日语歌手": true, "韩语歌手": true,
	"国语": true, "粤语": true, "华语": true, "中文": true, "英语": true, "日语": true, "韩语": true,
	"欧美": true, "大陆": true, "港台": true, "内地": true, "外文": true, "外语": true,
	"群星": true, "Various Artists": true, "various artists": true, "artists": true, "artist": true,
	"singer": true, "singers": true, "单曲": true, "合辑": true, "专辑": true, "album": true, "albums": true,
}

// IsVariousArtist 识别「群星 / Various Artists」这类合辑占位歌手。
// 合辑里单曲标签写群星是常态，不应用文件夹名去判它「不符」。
func IsVariousArtist(name string) bool {
	return parseArtist(name).Kind == "various"
}

func LooksLikeAlbumFolder(name string) bool {
	s := strings.TrimSpace(name)
	if s == "" {
		return true
	}
	if rootDirNames[strings.ToLower(s)] {
		return true
	}
	if discDirRe.MatchString(s) {
		return true
	}
	if albumYearFolderRe.MatchString(s) {
		return true
	}
	if albumDiskFolderRe.MatchString(s) {
		return true
	}
	if base, _ := splitDisc(s); base != s {
		return true
	}
	return false
}

// ---------------- 专辑名规范化 ----------------

var noiseWords = []string{"flac", "ape", "wav", "mp3", "320k", "128k", "无损", "分轨", "整轨", "原抓",
	"cd", "disc", "disk", "dvd", "remaster", "remastered", "deluxe", "edition",
	"首版", "再版", "复刻", "高音质", "完整版", "典藏版", "收藏版", "官方版",
	"专辑", "album", "ost", "ep", "豪华版", "限定版", "特别版", "纪念版"}

// 热路径正则：以下函数在扫描 Walk 回调里每首歌都调，预编译避免每次 MustCompile 的 map 查找+锁开销。
var (
	trackSepRe        = regexp.MustCompile(`[/∕／\\]`)
	trackNoQuickRe    = regexp.MustCompile(`\d{1,4}`)
	nonDigitRe        = regexp.MustCompile(`\D`)
	albumYearFolderRe = regexp.MustCompile(`^\s*[\[(]?\s*\d{4}\s*[\])]?\s*[-–—_.\s]`)
	albumDiskFolderRe = regexp.MustCompile(`(?i)(^|[\s._-])(cd|disc|disk|dvd|vol|part)\s*\d*($|[\s._-])`)
	oneTwoDigitRe     = regexp.MustCompile(`^\d{1,2}$`)
)

var (
	bracketNoiseRe = regexp.MustCompile(`[\[(（【]([^\[\]【】]{1,24})[\])）】]`)
	trailDigitsRe  = regexp.MustCompile(`[\s\-_·]+(?:19|20)\d{2}(?:\s*年)?\s*$`)
	leadDigitsRe   = regexp.MustCompile(`^\s*(?:(?:19|20)\d{2}\s*年\s*[\-_.·、]?|(?:19|20)\d{2}\s*[\-_.·、])\s*`)
	trailNoiseRe   = regexp.MustCompile(`(?i)[\s\-_·\[(（【]+(?:` + strings.Join(quoteAll(noiseWords), "|") + `)[\s\])）】]*$`)
	multiSpaceRe   = regexp.MustCompile(`\s{2,}`)
)

func quoteAll(ws []string) []string {
	out := make([]string, len(ws))
	for i, w := range ws {
		out[i] = regexp.QuoteMeta(w)
	}
	return out
}

func CleanAlbumName(name string) string {
	s := strings.TrimSpace(name)
	prev := "\x00"
	for prev != s {
		prev = s
		s = leadDigitsRe.ReplaceAllString(s, "")
		s = bracketNoiseRe.ReplaceAllStringFunc(s, func(m string) string {
			inner := strings.TrimSpace(bracketNoiseRe.FindStringSubmatch(m)[1])
			low := strings.ToLower(inner)
			if yearInBracket.MatchString(inner) {
				return " "
			}
			for _, w := range noiseWords {
				if strings.Contains(low, w) {
					return " "
				}
			}
			if oneTwoDigitRe.MatchString(inner) {
				return " "
			}
			return m
		})
		s = trailNoiseRe.ReplaceAllString(s, "")
		s = trailDigitsRe.ReplaceAllString(s, "")
	}
	s = multiSpaceRe.ReplaceAllString(s, " ")
	return strings.TrimSpace(strings.Trim(s, " -_·[]()（）【】"))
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

var cjkDigits = map[string]int{"零": 0, "一": 1, "二": 2, "三": 3, "四": 4, "五": 5, "六": 6, "七": 7, "八": 8, "九": 9}
var cjkSeqRe = regexp.MustCompile(`[零一二三四五六七八九十]{1,4}`)

func NumeralToDigits(s string) string {
	return cjkSeqRe.ReplaceAllStringFunc(s, func(m string) string {
		if !strings.Contains(m, "十") {
			return m
		}
		left, right, _ := strings.Cut(m, "十")
		tens := 1
		if left != "" {
			v, ok := cjkDigits[left]
			if !ok {
				return m
			}
			tens = v
		}
		ones := 0
		if right != "" {
			v, ok := cjkDigits[right]
			if !ok {
				return m
			}
			ones = v
		}
		return fmt.Sprintf("%d", tens*10+ones)
	})
}

func albumKey(s string) string {
	base := NumeralToDigits(CleanAlbumName(s))
	return groupKeyRe.ReplaceAllString(strings.ToLower(base), "")
}

func sameAlbumName(a, b string) bool {
	ka, kb := albumKey(a), albumKey(b)
	if ka == "" || kb == "" {
		return false
	}
	if ka == kb || strings.Contains(ka, kb) || strings.Contains(kb, ka) {
		return true
	}
	if utf8.RuneCountInString(ka) < 4 || utf8.RuneCountInString(kb) < 4 {
		return false
	}
	return simRatio(ka, kb) >= 0.8
}

// simRatio 近似 difflib.SequenceMatcher.ratio：2*LCS/(len(a)+len(b))。
func simRatio(a, b string) float64 {
	ra, rb := []rune(a), []rune(b)
	if len(ra) == 0 || len(rb) == 0 {
		return 0
	}
	la, lb := len(ra), len(rb)
	dp := make([][]int, la+1)
	for i := range dp {
		dp[i] = make([]int, lb+1)
	}
	for i := 1; i <= la; i++ {
		for j := 1; j <= lb; j++ {
			if ra[i-1] == rb[j-1] {
				dp[i][j] = dp[i-1][j-1] + 1
			} else if dp[i-1][j] >= dp[i][j-1] {
				dp[i][j] = dp[i-1][j]
			} else {
				dp[i][j] = dp[i][j-1]
			}
		}
	}
	return 2 * float64(dp[la][lb]) / float64(la+lb)
}

// ---------------- 歌手归一化 ----------------

var (
	featCutRe   = regexp.MustCompile(`(?i)(?:\s*[,，]?\s*(?:feat\.?|ft\.?|featuring|with)\s*)|(?:[,，]?\s*(?:合唱|伴唱|和声|助唱))`)
	artistSepRe = regexp.MustCompile(`(?i)[&/、,;＋+]\s*|\s+x\s+`)
	instRe      = regexp.MustCompile(`(?i)(instrumental|纯音乐|纯伴奏|无人声|无vocal|no\s+vocals?|\binst\.?\b|\bbgm\b|演奏版|背景音乐)`)
)

var variousNames = map[string]bool{}
var otherNames = map[string]bool{}

func shortHash(s string) string {
	h := sha1.Sum([]byte(s)) // #nosec G401 -- 稳定歌手/专辑 ID，非安全用途；换算法会破坏已有曲库关联
	return hex.EncodeToString(h[:])[:12]
}

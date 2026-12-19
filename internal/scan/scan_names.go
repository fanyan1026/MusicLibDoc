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

// titleFromStem 在无标题标签时从文件名还原歌名。
// 本项目命名格式是「音轨号 - 歌名 - 歌手」，最后一段常是歌手名；直接取
// 最后一段会把整张 Taylor Swift 的曲目 title 都写成「Taylor Swift」。
// 若最后一段与标签歌手/目录推断歌手一致，就取它前面的部分当歌名。
func TitleFromStem(stem, tagArtist, dirArtist string) string {
	return titleFromStem(stem, tagArtist, dirArtist)
}

func titleFromStem(stem, tagArtist, dirArtist string) string {
	clean := stripTrackPrefix(stem)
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
	return audioName{blank: strings.TrimSpace(trackNoRe.ReplaceAllString(s, ""))}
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
	if discDirRe.MatchString(s) || discDirNumFirstRe.MatchString(s) {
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

// looksLikeAlbumAsArtist 判断标签里的 album_artist 其实是不是「专辑目录名」。
// 老库里有些文件的演唱者被写成了带年份或分盘的目录名（如
// 「2006 - Forever 新歌+精选 2CD」「2019 - The Fame Monster」），若直接当歌手，
// 左树就会出现一堆以年份开头的假歌手节点。
// albumDir 是该曲目实际所在的专辑目录；标签名恰好等于该目录名（或其去掉分盘
// 后缀的名字）时更确定，但带年份前缀本身就足以判为专辑名。
func looksLikeAlbumAsArtist(tag, albumDir string) bool {
	s := strings.TrimSpace(tag)
	if s == "" {
		return false
	}
	// 「2006 - xxx」「[2019] xxx」这类年份 + 分隔符是典型的专辑目录。
	if albumYearFolderRe.MatchString(s) {
		return true
	}
	// 「xxx 2CD」「xxx Disc 2」结尾带分盘标记的不是歌手名。
	if base, disc := splitDisc(s); disc > 0 && base != s {
		return true
	}
	if albumDiskFolderRe.MatchString(s) {
		return true
	}
	// 标签名与所在专辑目录一致 => 它是目录名而不是歌手名。
	if d := strings.TrimSpace(albumDir); d != "" {
		if base := filepath.Base(d); base != "" && groupKey(base) == groupKey(s) {
			return true
		}
	}
	return false
}

// inferArtistFromAlbumDir 从专辑目录层级往上找回真正的歌手目录名。
// 典型结构：音乐/中文歌单/S.H.E/2006 - Forever 新歌+精选/2CD/S.H.E_Forever 新歌+精选/CD2
// 一路往上跳过容器目录（音乐/中文歌单）、分盘目录（CD2/2CD）和专辑目录
// （带年份、含歌手_专辑），剩下的第一层就是歌手目录。
func inferArtistFromAlbumDir(albumDir string) string {
	d := strings.TrimSpace(albumDir)
	if d == "" {
		return ""
	}
	d = filepath.Clean(d)
	for i := 0; i < 8 && d != "" && d != "." && d != string(filepath.Separator); i++ {
		base := strings.TrimSpace(filepath.Base(d))
		parent := filepath.Dir(d)
		if base == "" || parent == d {
			break
		}
		if !LooksLikeAlbumFolder(base) {
			// 「S.H.E_Forever 新歌+精选」这类「歌手_专辑」混合目录：取下划线前
			// 若能读出一个更短的歌手名就返回它，否则返回整段。
			if cut := artistBeforeAlbumUnderscore(base); cut != "" {
				return cut
			}
			return base
		}
		d = parent
	}
	return ""
}

// artistBeforeAlbumUnderscore 拆「歌手_专辑」目录名：下划线前一段若是合理的
// 歌手名（2-40 字符、不像专辑），就返回它。仅处理单个下划线，避免误拆艺人名。
func artistBeforeAlbumUnderscore(dirName string) string {
	parts := strings.Split(dirName, "_")
	if len(parts) < 2 || len(parts) > 3 {
		return ""
	}
	head := strings.TrimSpace(parts[0])
	if utf8.RuneCountInString(head) < 2 || utf8.RuneCountInString(head) > 40 || LooksLikeAlbumFolder(head) {
		return ""
	}
	return head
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
	s = strings.TrimSpace(strings.Trim(s, " -_·[]【】"))
	// 结尾 Trim 不能无条件吃掉圆括号：版本名 "1989 (Taylor's Version)"
	// 的右括号一旦被削掉就变成 "1989 (Taylor's Version"，平台检索会失配。
	// 只有当右括号落单（没有配对的左括号）时才当作噪声去掉。
	for strings.HasSuffix(s, ")") && strings.Count(s, ")") > strings.Count(s, "(") {
		s = strings.TrimSpace(strings.TrimSuffix(s, ")"))
	}
	for strings.HasSuffix(s, "）") && strings.Count(s, "）") > strings.Count(s, "（") {
		s = strings.TrimSpace(strings.TrimSuffix(s, "）"))
	}
	return s
}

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

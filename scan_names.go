package main

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

func fileExt(p string) string { return strings.ToLower(filepath.Ext(p)) }

func stripTrackPrefix(stem string) string {
	s := strings.TrimSpace(stem)
	if trackNoRe.MatchString(s) {
		return strings.TrimSpace(trackNoRe.ReplaceAllString(s, ""))
	}
	if trackNoHeadRe.MatchString(s) {
		return strings.TrimSpace(trackNoHeadRe.ReplaceAllString(s, ""))
	}
	return s
}

func audioNameKey(name string) string {
	s := toSimplified(strings.TrimSpace(name))
	s = anyBracketRe.ReplaceAllString(s, "")
	s = trackNoRe.ReplaceAllString(s, "")
	s = trackNoHeadRe.ReplaceAllString(s, "")
	s = nameJunkRe.ReplaceAllString(s, "")
	return strings.ToLower(s)
}

func sameAudioName(a, b string) bool {
	ka, kb := audioNameKey(a), audioNameKey(b)
	if ka == "" || kb == "" {
		return false
	}
	if ka == kb {
		return true
	}
	return utf8.RuneCountInString(ka) >= 2 && utf8.RuneCountInString(kb) >= 2 &&
		(strings.Contains(ka, kb) || strings.Contains(kb, ka))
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

func trackID(path string) string {
	h := sha1.Sum([]byte(path))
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

func parseArtistDir(path string) (artist, album string, disc int, albumRaw, discDir string) {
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

// isVariousArtist 识别「群星 / Various Artists」这类合辑占位歌手。
// 合辑里单曲标签写群星是常态，不应用文件夹名去判它「不符」。
func isVariousArtist(name string) bool {
	s := strings.ToLower(strings.TrimSpace(name))
	switch s {
	case "群星", "various artists", "va", "合辑", "各种艺术家", "众艺人":
		return true
	}
	return false
}

func looksLikeAlbumFolder(name string) bool {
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

func cleanAlbumName(name string) string {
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

var cjkDigits = map[string]int{"零": 0, "一": 1, "二": 2, "三": 3, "四": 4, "五": 5, "六": 6, "七": 7, "八": 8, "九": 9}
var cjkSeqRe = regexp.MustCompile(`[零一二三四五六七八九十]{1,4}`)

func numeralToDigits(s string) string {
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
	base := numeralToDigits(cleanAlbumName(s))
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
	h := sha1.Sum([]byte(s))
	return hex.EncodeToString(h[:])[:12]
}

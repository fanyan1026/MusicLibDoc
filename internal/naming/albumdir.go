package naming

// 专辑目录、分盘目录与「专辑名被误当作歌手」的纯命名判断。
// 不依赖扫描、存储或媒体包，扫描流程与曲库读模型共用同一口径。

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/fanyan1026/MusicLibDoc/internal/artistkey"
)

var (
	discDirRe         = regexp.MustCompile(`(?i)^(?:cd|disc|disk|dvd)\s*[-_.]?\s*\d{0,2}$`)
	discDirNumFirstRe = regexp.MustCompile(`(?i)^\s*\d{1,2}\s*(?:cd|disc|disk|dvd)\s*$`)
	discInNameRe      = regexp.MustCompile(`(?i)(?:[\s\-_\[\(（]|^)(?:cd|disc|disk|dvd)\s*[-_.]?\s*(\d{1,2})(?:[\s\-_\]\)）]|$)`)
	albumYearFolderRe = regexp.MustCompile(`^\s*[\[(]?\s*\d{4}\s*[\])]?\s*[-–—_.\s]`)
	albumDiskFolderRe = regexp.MustCompile(`(?i)(^|[\s._-])(cd|disc|disk|dvd|vol|part)\s*\d*($|[\s._-])`)
)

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

// IsDiscDirName 判断目录名是否为分盘目录（CD2 / Disc 1 / 2CD）。
func IsDiscDirName(name string) bool {
	s := strings.TrimSpace(name)
	return discDirRe.MatchString(s) || discDirNumFirstRe.MatchString(s)
}

// IsContainerDirName 判断目录名是否为曲库容器目录（音乐/歌曲/无损等）。
func IsContainerDirName(name string) bool {
	return rootDirNames[strings.ToLower(strings.TrimSpace(name))]
}

// SplitDisc 从专辑目录名中去掉分盘后缀，返回基础名与盘号。
func SplitDisc(name string) (string, int) {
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

// LooksLikeAlbumFolder 判断目录名是否像专辑层，而不是歌手层或容器层。
func LooksLikeAlbumFolder(name string) bool {
	s := strings.TrimSpace(name)
	if s == "" {
		return true
	}
	if IsContainerDirName(s) {
		return true
	}
	if IsDiscDirName(s) {
		return true
	}
	if albumYearFolderRe.MatchString(s) {
		return true
	}
	if albumDiskFolderRe.MatchString(s) {
		return true
	}
	if base, _ := SplitDisc(s); base != s {
		return true
	}
	return false
}

// LooksLikeAlbumAsArtist 判断标签里的 album_artist 是否其实是专辑目录名。
func LooksLikeAlbumAsArtist(tag, albumDir string) bool {
	s := strings.TrimSpace(tag)
	if s == "" {
		return false
	}
	if albumYearFolderRe.MatchString(s) {
		return true
	}
	if base, disc := SplitDisc(s); disc > 0 && base != s {
		return true
	}
	if albumDiskFolderRe.MatchString(s) {
		return true
	}
	if d := strings.TrimSpace(albumDir); d != "" {
		if base := filepath.Base(d); base != "" && artistkey.GroupKey(base) == artistkey.GroupKey(s) {
			return true
		}
	}
	return false
}

// InferArtistFromAlbumDir 从专辑目录层级往上跳过容器/分盘/专辑目录，找回歌手目录名。
func InferArtistFromAlbumDir(albumDir string) string {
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

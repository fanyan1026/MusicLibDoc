package scan

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/artistkey"
	"github.com/fanyan1026/MusicLibDoc/internal/artistmeta"
	"github.com/fanyan1026/MusicLibDoc/internal/naming"
)

func fileExt(p string) string { return strings.ToLower(filepath.Ext(p)) }

func titleFromStem(stem, tagArtist, dirArtist string) string {
	return naming.TitleFromStem(stem, tagArtist, dirArtist)
}

func AudioNameKey(name string) string { return naming.AudioNameKey(name) }

type audioName = naming.AudioName

func audioNameOf(s string) audioName { return naming.AudioNameOf(s) }

func SameAudioName(a, b string) bool { return naming.SameAudioName(a, b) }

func stripVersionSuffix(name string) string { return naming.StripVersionSuffix(name) }

func normTrackNo(raw string) string { return naming.NormTrackNo(raw) }

func TrackID(path string) string { return naming.TrackID(path) }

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
	multiSpaceRe = regexp.MustCompile(`\s{2,}`)
	nonDigitRe   = regexp.MustCompile(`\D`)
)

// stripAlbumFallbackMarker 把「未分类专辑（X）」/「未分类专辑 (X)」还原为 X。
// album_name 在缺 album 标签时会被写成兜底显示名，它只适合未匹配时当专辑名用；
// 一旦匹配成功，再拿它当「文件夹名」展示会让人误以为还没匹配。
func AlbumDisplayName(albumTag, dirAlbum string) string {
	return naming.AlbumDisplayName(albumTag, dirAlbum)
}

// ---------------- 歌手归一化 ----------------

var (
	instRe = regexp.MustCompile(`(?i)(instrumental|纯音乐|纯伴奏|无人声|无vocal|no\s+vocals?|\binst\.?\b|\bbgm\b|演奏版|背景音乐)`)
)

func shortHash(s string) string { return artistmeta.ShortHash(s) }

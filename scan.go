package main

// 扫描：音频与 LRC 配对、逐曲检测、专辑艺人裁定、离线判重。
// 检测规则版本与 Python 1.8.38 保持一致，旧曲库缓存可以直接复用。

import (
	"regexp"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

const rulesVer = "1.8.38"

const instrumentalLrc = "[ti:%s]\n[ar:%s]\n[al:%s]\n[by:乐库医生]\n[00:00.00]纯音乐，请欣赏\n"

var issueLabels = map[string]string{
	"lyric_missing":      "缺歌词",
	"lrc_orphan":         "歌词待配对",
	"lrc_wrong":          "歌词疑似错配",
	"lrc_axis_doubt":     "时间轴存疑",
	"encoding_bad":       "编码乱码",
	"no_timeline":        "无时间轴",
	"timeline_invalid":   "时间轴异常",
	"filename_mismatch":  "文件名不符",
	"tag_mismatch":       "标签不符",
	"lrc_no_title":       "歌词缺歌名",
	"bilingual_unmerged": "双语未整理",
	"lyric_duplicated":   "歌词重复行",
	"traditional_text":   "繁体歌词",
	"instrumental":       "纯音乐",
	"inline_mismatch":    "内嵌歌词不一致",
	"inline_only":        "内嵌歌词待导出",
}

var (
	trackNoRe       = regexp.MustCompile(`^(\d{1,3})(?:\s*[/∕／]\s*\d{1,3})?\s*[.\-_、 ]?\s*`)
	trackNoHeadRe   = regexp.MustCompile(`(?i)^\s*(?:track|#|第)?\s*(\d{1,3})(?:\s*[/∕／]\s*\d{1,3})?`)
	versionSuffixRe = regexp.MustCompile(`\s*(?:\[[^\]]*\]|\([^)]*\)|\{[^}]*\})\s*$`)
	anyBracketRe    = regexp.MustCompile(`[\[(（【]\s*[^\]）)】]*[\])）】]`)
	nameJunkRe      = regexp.MustCompile(`[^\p{L}\p{N}]`)
	discDirRe       = regexp.MustCompile(`(?i)^(?:cd|disc|disk|dvd)\s*[-_.]?\s*\d{0,2}$`)
	discInNameRe    = regexp.MustCompile(`(?i)(?:[\s\-_\[\(（]|^)(?:cd|disc|disk|dvd)\s*[-_.]?\s*(\d{1,2})(?:[\s\-_\]\)）]|$)`)
	groupKeyRe      = regexp.MustCompile(`[^0-9a-z\p{Han}]+`)
	yearInBracket   = regexp.MustCompile(`(?:19|20)\d{2}`)
)

func init() {
	for _, x := range []string{"various artists", "variousartist", "va", "群星", "合辑", "精选集",
		"multiple artists", "群星演唱", "various", "群星合辑"} {
		variousNames[normKey(x)] = true
	}
	for _, x := range []string{"", "unknown", "未知", "未知歌手", "佚名", "anonymous", "n/a", "none", "无", "其他"} {
		otherNames[normKey(x)] = true
	}
}

type ArtistInfo struct {
	Main  string   `json:"main"`
	Key   string   `json:"key"`
	Raw   string   `json:"raw"`
	Feat  []string `json:"feat"`
	Kind  string   `json:"Kind"`
	Share float64  `json:"share"`
}

func isInstrumentalName(texts ...string) (bool, string) {
	for _, t := range texts {
		if t == "" {
			continue
		}
		if m := instRe.FindStringSubmatch(t); m != nil {
			return true, m[1]
		}
	}
	return false, ""
}

// ---------------- 状态与问题 ----------------

func orDefault(s, def string) string { return core.OrDefault(s, def) }

func str(v interface{}) string { return core.Str(v) }

// ---------------- 遍历与扫描 ----------------

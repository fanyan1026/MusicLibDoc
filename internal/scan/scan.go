package scan

// 扫描：音频与 LRC 配对、逐曲检测、专辑艺人裁定、离线判重。
// 检测规则版本保持稳定，旧曲库缓存可以直接复用。

import (
	"regexp"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

type Entry = core.Entry
type pair = core.Pair

const RulesVer = "1.8.38"

const InstrumentalLrc = "[ti:%s]\n[ar:%s]\n[al:%s]\n[by:乐库医生]\n[00:00.00]纯音乐，请欣赏\n"

// 以下回调由 main 在启动时注入：扫描包不反向依赖 cmd/musiclibdoc 的实现。
var (
	// Logf 写入运行日志。默认空实现：单测直接调用扫描逻辑时不会因为没注入
	// 回调而空指针 panic；main 启动时再替换成真实日志。
	Logf = func(level, msg string) {}
	// CloneObj 深拷贝曲目记录。
	CloneObj func(src map[string]any) map[string]any
	// ManualOf 读取曲目上的人工标记。
	ManualOf func(rec map[string]any) map[string]any
	// ApplyManual 把人工标记重新挂回扫描结果。
	ApplyManual func(rec map[string]any, manual, recManual map[string]any) map[string]any
	// ApplyVerdict 把联网核对结论重新挂回 issues。
	ApplyVerdict func(rec map[string]any, rules string) bool
	// ApplyCompare 把歌词比对结论重新挂回 issues。
	ApplyCompare func(rec map[string]any, rules string) bool
	// TrackList 读取完整曲目列表（曲库存取仍在 main）。
	TrackList func() []map[string]any
	// TrackListReadOnly 与 TrackList 字段一致，但返回的嵌套容器共享曲库只读数据。
	// 只给曲库视图构建使用；未注入时回退 TrackList。
	TrackListReadOnly func() []map[string]any
	// LoadAlbumMeta 读取专辑规范名表。
	LoadAlbumMeta func() map[string]any
)

// scanLogf 把日志发给本次调用注入的日志钩子；未注入时回退包级 Logf。
func scanLogf(hook func(level, msg string), level, msg string) {
	if hook != nil {
		hook(level, msg)
		return
	}
	Logf(level, msg)
}

func pickScanLogf(hooks []func(level, msg string)) func(level, msg string) {
	if len(hooks) > 0 && hooks[0] != nil {
		return hooks[0]
	}
	return Logf
}

var issueLabels = map[string]string{
	"lyric_missing":       "缺歌词",
	"lrc_orphan":          "歌词待配对",
	"lrc_wrong":           "歌词疑似错配",
	"lrc_axis_doubt":      "时间轴存疑",
	"encoding_bad":        "编码乱码",
	"no_timeline":         "无时间轴",
	"timeline_invalid":    "时间轴异常",
	"filename_mismatch":   "歌词文件名与音频不一致",
	"tag_mismatch":        "标签不符",
	"lrc_no_title":        "歌词缺歌名",
	"lrc_meta_missing":    "歌词缺抬头",
	"bilingual_unmerged":  "双语未整理",
	"bilingual_suspect":   "疑似双语（同行混排）",
	"lyric_duplicated":    "歌词重复行",
	"traditional_text":    "繁体歌词",
	"instrumental":        "纯音乐",
	"inline_mismatch":     "内嵌歌词不一致",
	"inline_only":         "内嵌歌词待导出",
	"fake_lossless":       "疑似假无损",
	"audio_read_failed":   "音频读取失败",
	"ext_format_mismatch": "疑似扩展名与实际格式不符",
}

var (
	// 音轨号前缀的两条正则改由 core 统一持有：扫描与整理必须用同一套规则，
	// 否则同一个文件名在两处剥出来的歌名不同（见 core/trackname.go）。
	versionSuffixRe = regexp.MustCompile(`\s*(?:\[[^\]]*\]|\([^)]*\)|\{[^}]*\})\s*$`)
	anyBracketRe    = regexp.MustCompile(`[\[(（【]\s*[^\]）)】]*[\])）】]`)
	nameJunkRe      = regexp.MustCompile(`[^\p{L}\p{N}]`)
	discDirRe       = regexp.MustCompile(`(?i)^(?:cd|disc|disk|dvd)\s*[-_.]?\s*\d{0,2}$`)
	// 数字在前的分盘目录（2CD / 1Disc / 3DVD），老库常见。
	discDirNumFirstRe = regexp.MustCompile(`(?i)^\s*\d{1,2}\s*(?:cd|disc|disk|dvd)\s*$`)
	discInNameRe      = regexp.MustCompile(`(?i)(?:[\s\-_\[\(（]|^)(?:cd|disc|disk|dvd)\s*[-_.]?\s*(\d{1,2})(?:[\s\-_\]\)）]|$)`)
	// 分组键只留「字母 + ASCII 数字」，不能写死 a-z/汉字：俄、韩、假名、泰文的
	// 专辑/歌手名会被整段清空，key 恒为空就全部塌进同一个分组（「其他」歌手、
	// 一张「同名专辑」），这类用户看到的是全部曲目糊在一起。
	groupKeyRe = regexp.MustCompile(`[^\p{L}0-9]+`)
)

func init() {
	for _, x := range []string{"various artists", "variousartist", "va", "群星", "合辑", "精选集",
		"multiple artists", "群星演唱", "various", "群星合辑", "各种艺术家", "众艺人"} {
		variousNames[core.NormKey(x)] = true
	}
	for _, x := range []string{"", "unknown", "未知", "未知歌手", "佚名", "anonymous", "n/a", "none", "无", "其他"} {
		otherNames[core.NormKey(x)] = true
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

// ---------------- 遍历与扫描 ----------------

package organize

// 自动整理入库的第一步：只算「这首文件该放到哪」，不碰磁盘。
//
// 这里的全部函数都是纯函数：给同样的标签、规则和目标根，结果一定相同。
// 真正搬文件在后续阶段（P2/P3）才会出现，规划阶段连目标目录都不创建，
// 这样规则对不对可以在测试里穷举，不用拿真实曲库去试。
//
// 设计参照 MoviePilot 的 plan_transfer：路径先冻结成计划，执行阶段只照着做。
// 差别是它还要多账号、远端存储、重启探测，我们单机本地盘用不上，简化为
// 「规划（只读）→ 执行（记账）→ 校验」三段。

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/fanyan1026/MusicLibDoc/internal/media"
)

// DefaultTemplate 默认命名规则，贴合用户现有库的形状：
// 音乐/中文歌手/飞儿乐团/2011 - 亚特兰提斯/01 - 亚特兰提斯.flac
// 分类层没有规则命中时会自动略过，不会硬塞一个猜出来的目录。
const DefaultTemplate = "{分类}/{专辑艺人}/{年} - {专辑}/{碟盘}/{曲号:02} - {歌名}"

// 未识别时的兜底值。用中文而不是 Unknown，是因为这些名字会真的出现在目录上。
const (
	fallbackArtist = "未知艺人"
	fallbackAlbum  = "未知专辑"
	fallbackTitle  = "未知标题"
)

// CategoryRule 是「分类层」规则：命中第一条就把目录名塞进 {分类}。
// 分类独立于命名模板，改分类不影响命名，改命名也不影响分类。
type CategoryRule struct {
	Dir      string
	Keywords []string // 匹配流派 / 语种 / 注释里的关键词（不区分大小写）
	CJK      bool     // 艺人名含中日韩字符时命中（老配置，兼容保留）
	// Script 按艺人名的字形判地区，比 CJK 精确：han（只有汉字）、
	// kana（含平假名/片假名）、hangul（含韩文）。空表示不按字形判。
	Script string
	// Other 标记「其它」这一类：谁都对不上时落这里，兜底用。
	Other bool
}

// Rule 是一次整理要用的全部规则。
type Rule struct {
	Template   string
	Root       string // 目标根目录（音乐库目录之一）
	Inbox      string // 待整理目录
	Categories []CategoryRule
	Overwrite  string // quality（默认）/ never / always
	// ArtistRegions 是「艺人 → 分类目录」的已知映射，来自库内已有目录与
	// 联网识别结果的缓存。命中就直接归类，不再猜。
	ArtistRegions map[string]string
}

// Item 是一首文件的规划结果。Conflict 为空表示可以放。
type Item struct {
	Src      string
	Ext      string
	DstDir   string
	DstName  string
	Dst      string
	Conflict string // "" / exists / dup / unknown
	// Verdict 只对 Conflict==exists 有意义：replace / skip / skip_lower / skip_unknown。
	// 判定参照 MoviePilot：先比音质，比不出来才保守跳过，绝不无证据覆盖。
	Verdict       string
	TargetQuality int
	// DirHint 由调用方（扫盘的 API 层）填入：目标专辑目录可能和库里已有目录重复。
	DirHint string
	// ReusedDir 非空表示目标目录复用了库里已有的同名专辑目录（只差年份写法）。
	// 这时不会新建兄弟目录，同一张专辑不会被拆成两个。
	ReusedDir string
	// Blocked 表示路径依赖了「未知艺人 / 未知专辑 / 未知标题」这类兜底值。
	// 这种路径落进库里只会多出垃圾目录，所以执行阶段一律不落库，先让用户补标签。
	// 缺音轨号、缺年份、分类未命中都不算 blocked：路径仍然是确定的。
	Blocked     bool
	Notes       []string
	Quality     int
	Reason      string // 冲突的可读原因
	Title       string
	Artist      string
	AlbumArtist string
	Album       string
	Track       string
	Disc        string
	Year        string
	Category    string
	// Lyric / Cover 是随行文件（同名 .lrc、专辑封面图）的源路径。
	// 空表示没有。落位时一起复制，但不参与路径计算。
	Lyric    string
	Cover    string
	Size     int64
	Duration float64
}

// PlanSummary 给前端做总量提示。
type PlanSummary struct {
	Total      int `json:"total"`
	Ready      int `json:"ready"`  // 干净可直接入库
	Warned     int `json:"warned"` // 能入库但有瑕疵（缺音轨号/年份/分类，或专辑取自目录名）
	Conflicts  int `json:"conflicts"`
	Uncertain  int `json:"uncertain"`
	NoCategory int `json:"no_category"`
}

// TempNameRe 非法文件名/目录名字符。斜杠单独处理（模板用它分层）。
var unsafeRe = regexp.MustCompile(`[\\/:*?"<>|\x00-\x1f]`)

// normalizeRule 给规则补默认值，避免空模板把文件放进根目录。
func normalizeRule(r Rule) Rule {
	if strings.TrimSpace(r.Template) == "" {
		r.Template = DefaultTemplate
	}
	if r.Overwrite == "" {
		r.Overwrite = "quality"
	}
	return r
}

// Probe 查询目标路径是否已存在，并返回目标的音质分（0 表示无法判断）。
// 批内已规划过的目标也应当返回 true，这样同一批里的重名会被识别成 dup，
// 而不是留到执行期才撞名。
type Probe func(dst string) (exists bool, targetQuality int)

// PlanFile 计算一首文件的目标路径。
func PlanFile(info *media.AudioInfo, r Rule, probe Probe) Item {
	r = normalizeRule(r)
	it := Item{
		Src:      info.Path,
		Ext:      strings.ToLower(filepath.Ext(info.Path)),
		Size:     info.Size,
		Duration: info.Duration,
		Quality:  QualityScore(info),
	}

	// ---- 字段取值：标签优先，其次文件名/父目录，最后才用兜底值 ----
	title := strings.TrimSpace(info.Title)
	it.AlbumArtist = strings.TrimSpace(info.AlbumArtist)
	artist := it.AlbumArtist
	if artist == "" {
		artist = strings.TrimSpace(info.Artist)
	}
	album := strings.TrimSpace(info.Album)
	year := normalizeYear(tagValue(info, "date", "year", "originaldate"))
	if year == "" {
		year = yearFromAlbum(album)
	}
	track := normalizeTrack(info.Track)
	// 当前碟号只认 discnumber/disc；disctotal 是「共几张碟」，拿来当曲目所在
	// 碟号会让只有 DISCTOTAL=2、没有 DISCNUMBER 的整张专辑全被塞进 Disc 2。
	disc := tagValue(info, "discnumber", "disc")
	// Opus/Vorbis 有时把音轨号写成 "3/12"，只取前面的部分。
	if i := strings.Index(disc, "/"); i > 0 {
		disc = disc[:i]
	}
	disc = strings.TrimSpace(disc)

	base := strings.TrimSuffix(filepath.Base(info.Path), filepath.Ext(info.Path))
	if title == "" {
		// 文件名常见形状 "01 - 歌名" / "01.歌名" / "01 歌名"，剥掉前缀。
		title = stripTrackPrefix(base)
		it.Notes = append(it.Notes, "标签无标题，取自文件名")
	}
	if album == "" {
		// 父目录是专辑目录时，父目录名是最可信的兜底。
		// 但如果文件就躺在「待整理」目录里（还没被分过目录），父目录名是
		// 「inbox / 待整理」这种容器名，拿它当专辑会造出一堆 "艺人/inbox/" 目录。
		parent := filepath.Dir(info.Path)
		isInboxRoot := r.Inbox != "" && filepath.Clean(parent) == filepath.Clean(r.Inbox)
		if d := filepath.Base(parent); d != "" && d != "." && !isInboxRoot {
			album = stripAlbumYear(d)
			it.Notes = append(it.Notes, "标签无专辑，取自目录名")
		} else {
			// 连目录名都借不到：这一首会落到「未知专辑」。备注里必须写出
			// 缺的是哪一项，否则预览只给一个「需先修正」，用户不知道去改什么。
			it.Notes = append(it.Notes, "标签无专辑")
		}
	}
	if artist == "" {
		it.Notes = append(it.Notes, "标签无艺人")
	}
	if track == "" {
		it.Notes = append(it.Notes, "标签无音轨号")
	}

	if title == "" {
		title = fallbackTitle
	}
	if album == "" {
		album = fallbackAlbum
	}
	if artist == "" {
		artist = fallbackArtist
	}
	// 用了兜底名字就是路径不确定：这三样会直接变成目录/文件名。
	if title == fallbackTitle || album == fallbackAlbum || artist == fallbackArtist {
		it.Blocked = true
	}

	category, catOK := pickCategoryFor(r, info, artist)
	if !catOK {
		it.Notes = append(it.Notes, "无法判定分类，已略过该层")
	}

	// 碟盘层：单碟专辑这一层整体消失，多碟才出现 "Disc 2"。
	// 不能直接把数字塞进去，否则单碟也会多一层 "Disc 1" 目录。
	discLayer := ""
	if n, ok := toInt(disc); ok && n >= 2 {
		discLayer = fmt.Sprintf("Disc %d", n)
	}

	vars := map[string]string{
		"碟盘":   discLayer,
		"分类":   category,
		"艺人":   artist,
		"专辑艺人": artist,
		"专辑":   album,
		"年":    year,
		"曲号":   track,
		"碟号":   disc,
		"歌名":   title,
		"扩展名":  strings.TrimPrefix(it.Ext, "."),
	}

	layers := RenderPath(r.Template, vars)
	if len(layers) == 0 {
		layers = []string{artist, album, title}
	}
	// 最后一层是文件名；前面都是目录。
	dirs := layers[:len(layers)-1]
	name := layers[len(layers)-1]
	if name == "" {
		name = title
	}
	name = SafeName(name)
	if it.Ext != "" {
		name += it.Ext
	}

	it.DstDir = filepath.Join(append([]string{r.Root}, dirs...)...)
	it.DstName = name
	it.Dst = filepath.Join(it.DstDir, name)
	it.Title, it.Artist, it.Album = title, artist, album
	it.Track, it.Disc, it.Year = track, disc, year
	it.Category = category

	if probe != nil {
		if existed, tq := probe(it.Dst); existed {
			it.Conflict = "exists"
			it.TargetQuality = tq
			it.Reason = "目标已存在同名文件"
			it.Verdict = decideOverwrite(r.Overwrite, it.Quality, tq)
		}
	}
	// 只有真不确定的才挡；「标签无音轨号」「取自目录名」这类是信息，不是障碍。
	if it.Blocked && it.Conflict == "" {
		it.Conflict = "unknown"
		it.Reason = "标签缺专辑/艺人/标题，路径会落到「未知…」目录"
		if len(it.Notes) > 0 {
			it.Reason += "（" + strings.Join(it.Notes, "；") + "）"
		}
	}
	return it
}

// RenderPath 渲染模板并按 "/" 分层。空层（字段缺失）直接丢掉，
// 不会留下 "//" 或者一个名为 "" 的目录。
func RenderPath(tpl string, vars map[string]string) []string {
	var out []string
	for _, layer := range strings.Split(tpl, "/") {
		s := trimLayerEdges(renderLayer(layer, vars))
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		// 变量值里可能自带层级：{分类} 渲染成「华语/女歌手」时按 / 再拆成两层，
		// 这样「地区 → 性别」这种固定细分不必改动用户的模板。
		for _, part := range strings.Split(s, "/") {
			if part = strings.TrimSpace(part); part != "" {
				out = append(out, part)
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	// 目录层最后才清洗，文件名由调用方清洗（要保留扩展名判断）。
	for i := 0; i < len(out)-1; i++ {
		out[i] = SafeName(out[i])
	}
	return out
}

var placeholderRe = regexp.MustCompile(`\{([^{}:]+)(?::([0-9]+))?\}`)

func renderLayer(layer string, vars map[string]string) string {
	// 先处理 {曲号:02} 这类补零写法，其余占位符直接替换。
	return placeholderRe.ReplaceAllStringFunc(layer, func(m string) string {
		sub := placeholderRe.FindStringSubmatch(m)
		name := strings.TrimSpace(sub[1])
		v := vars[name]
		if len(sub) >= 3 && sub[2] != "" {
			n, err := strconv.Atoi(sub[2])
			if err == nil {
				if num, ok := toInt(v); ok {
					return fmt.Sprintf("%0*d", n, num)
				}
			}
		}
		return v
	})
}

// trimLayerEdges 收掉因字段缺失而残留的分隔符。
// "{年} - {专辑}" 在年为空时应得到 "专辑"，而不是 " - 专辑" 这种畸形目录名；
// 同理 "{曲号} - {歌名}" 在无音轨号时得到 "歌名"。
var leadSepRe = regexp.MustCompile(`^[-–—._]+\s*`)

// 空括号：模板写成 "{专辑} ({年})" 时，年份缺失会留下 "专辑 ()"。
// 括号里什么都没剩，就把整段括号连同前面的空格一起去掉。
var emptyBracketRe = regexp.MustCompile(`\s*(?:\[\s*\]|\(\s*\)|（\s*）|【\s*】)`)
var tailSepRe = regexp.MustCompile(`\s*[-–—]+$`)

func trimLayerEdges(s string) string {
	s = emptyBracketRe.ReplaceAllString(s, "")
	s = strings.TrimSpace(s)
	s = leadSepRe.ReplaceAllString(s, "")
	s = tailSepRe.ReplaceAllString(s, "")
	s = regexp.MustCompile(`\s{2,}`).ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

func toInt(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, false
	}
	return n, true
}

// SafeName 清洗单个目录层或文件名主体。
// NAS 上这些字符在 SMB / 回收站 / Windows 客户端上都会出问题，宁可提前换掉。
func SafeName(s string) string {
	s = unsafeRe.ReplaceAllString(s, "_")
	// 连续空白压成一个，避免 "  A  -  B" 这种由空标签拼出来的畸形名。
	s = regexp.MustCompile(`\s+`).ReplaceAllString(s, " ")
	s = strings.TrimSpace(s)
	s = strings.Trim(s, ".")
	// 目录层限长：Linux 单层 255 字节，中文一个字 3 字节，按字节截而不是按字数。
	s = truncateBytes(s, 180)
	if s == "" {
		return "_"
	}
	return s
}

func truncateBytes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	var b strings.Builder
	n := 0
	for _, r := range s {
		// 留一个字符的余量，避免刚好卡在 UTF-8 边界。
		if n+len(string(r)) > max {
			break
		}
		b.WriteRune(r)
		n += len(string(r))
	}
	return b.String()
}

// normalizeTrack 把 "03" / "3/12" / "03.05" 归一到十进制数字的字符串。
func normalizeTrack(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if i := strings.Index(s, "/"); i > 0 {
		s = s[:i]
	}
	if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && n >= 0 {
		return strconv.Itoa(n)
	}
	return strings.TrimSpace(s)
}

// tagValue 按优先级从注释里取第一个非空值（不区分大小写）。
func tagValue(info *media.AudioInfo, keys ...string) string {
	if info == nil {
		return ""
	}
	for _, k := range keys {
		for _, c := range info.Comments {
			if strings.EqualFold(strings.TrimSpace(c.Key), k) && strings.TrimSpace(c.Value) != "" {
				return strings.TrimSpace(c.Value)
			}
		}
		for kk, v := range info.Mp3Text {
			if strings.EqualFold(strings.TrimSpace(kk), k) && strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
	}
	return ""
}

// stripTrackPrefix 从文件名里剥掉音轨号前缀，返回剩下的标题。
func stripTrackPrefix(base string) string {
	s := strings.TrimSpace(base)
	re := regexp.MustCompile(`^[0-9]{1,3}\s*(?:[-._]\s*|\s+)`)
	if loc := re.FindStringIndex(s); loc != nil {
		s = strings.TrimSpace(s[loc[1]:])
	}
	return s
}

// stripAlbumYear 从目录名里剥掉 "2011 - " 前缀，用于从专辑目录名反推专辑名。
func stripAlbumYear(s string) string {
	re := regexp.MustCompile(`^\(?(?:19|20)[0-9]{2}\)?\s*[-–—]\s*`)
	if loc := re.FindStringIndex(s); loc != nil {
		return strings.TrimSpace(s[loc[1]:])
	}
	re2 := regexp.MustCompile(`\s*\((?:19|20)[0-9]{2}\)\s*$`)
	return strings.TrimSpace(re2.ReplaceAllString(s, ""))
}

// normalizeYear 把完整日期（FLAC DATE=2011-05-06、ID3 TDRC=2011-05-06T…）
// 归一成四位年份。{年} 直接进目录名时，带月日会让目录变成「2011-05-06 - 专辑」，
// 而 stripAlbumYear / AlbumDirKey 只认四位年份，同专辑复用与去重全部失效。
func normalizeYear(s string) string {
	re := regexp.MustCompile(`(?:19|20)[0-9]{2}`)
	if m := re.FindString(strings.TrimSpace(s)); m != "" {
		return m
	}
	return ""
}

func yearFromAlbum(album string) string {
	re := regexp.MustCompile(`\(?(?:19|20)[0-9]{2}\)?`)
	if m := re.FindString(album); m != "" {
		return strings.Trim(m, "()")
	}
	return ""
}

// pickCategoryFor 按「已知映射 → 标签关键词 → 字形」的顺序判定分类。
//
// 顺序不是随便定的：
//  1. 库里已有这个艺人的分类目录——用户自己分过，最可信，零网络；
//  2. 流派/语种标签明确写了「华语」这类词——标签自己说的；
//  3. 艺人名字的字形——韩文必是韩语，假名必是日语，纯汉字按中文；
//  4. 以上都没有（英文名/乐队、且库里没有）→ 留给联网识别补进映射表。
//
// 这里的映射表（ArtistRegions）同时装着「库里已有的目录」和「识别缓存」，
// 两者都排在字形之前：确知是谁，就不该靠名字长什么样去猜。
// 字形只在都查不到时才用，它在「日本人名全是汉字」（如 坂井泉水）上会误判成中文，
// 这是字形法的固有短板——点一次「识别歌手地区」就能把它纠正过来。
func pickCategoryFor(r Rule, info *media.AudioInfo, artist string) (string, bool) {
	if len(r.Categories) == 0 {
		return "", false
	}
	if reg := r.ArtistRegions[normArtistKey(artist)]; reg != "" {
		return reg, true
	}
	return pickCategory(r.Categories, info, artist)
}

// pickCategory 按规则表判定分类层。命中不了就返回空串，让模板里的
// {分类}/ 这一层整体消失——宁可少一层目录，也不要瞎猜一个分类。
func pickCategory(rules []CategoryRule, info *media.AudioInfo, artist string) (string, bool) {
	if len(rules) == 0 {
		return "", false
	}
	genre := strings.ToLower(tagValue(info, "genre", "language", "lang", "comment"))
	// 第一轮：标签关键词。标签里写明的语种/流派，比名字字形可靠。
	for _, r := range rules {
		for _, kw := range r.Keywords {
			if kw != "" && genre != "" && strings.Contains(genre, strings.ToLower(kw)) {
				return r.Dir, true
			}
		}
	}
	// 第二轮：字形规则（韩文 → 韩语，假名 → 日语，纯汉字 → 中文，纯拉丁 → 欧美）。
	// 拉丁只认规则里显式写了 latin 的那条；名字里连一个拉丁字母都没有（例如乱码、
	// 纯符号）就不往欧美塞，留给最后的「其它」兜底。
	script := detectScript(artist)
	if script != "" && !(script == "latin" && !hasLatinLetter(artist)) {
		for _, r := range rules {
			if r.Script != "" && strings.EqualFold(r.Script, script) {
				return r.Dir, true
			}
		}
	}
	// 第三轮：老配置的 CJK 布尔，两种都认。
	for _, r := range rules {
		if r.CJK && (script == "han" || script == "kana" || script == "hangul") {
			return r.Dir, true
		}
	}
	// 最后一档：标了「其它」的那一类，认不出的艺人落这里，别摊在库根。
	for _, r := range rules {
		if r.Other {
			return r.Dir, true
		}
	}
	return "", false
}

// detectScript 判艺人名的字形。返回 han / kana / hangul / latin。
// 只要出现假名或韩文就优先判为对应文字：日本人名常混汉字，韩团名常混拉丁。
func detectScript(s string) string {
	for _, r := range s {
		switch {
		case unicode.In(r, unicode.Hangul):
			return "hangul"
		case unicode.In(r, unicode.Hiragana, unicode.Katakana):
			return "kana"
		}
	}
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return "han"
		}
	}
	return "latin"
}

// hasLatinLetter 判断名字里有没有真正的拉丁字母，用来区分「英文名」和「乱码/符号」。
func hasLatinLetter(s string) bool {
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			return true
		}
	}
	return false
}

// normArtistKey 给艺人名做归一，用于映射表查找：忽略大小写、空格与常见标点。
func normArtistKey(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	for _, r := range s {
		switch r {
		case ' ', '\t', '-', '–', '—', '.', '·', '\'', '"', '(', ')', '[', ']':
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// decideOverwrite 决定「目标已存在」时该不该覆盖。
func decideOverwrite(mode string, src, dst int) string {
	switch mode {
	case "always":
		return "replace"
	case "never":
		return "skip"
	}
	// 默认 quality：只有确认源更好才覆盖。
	if dst <= 0 {
		return "skip_unknown"
	}
	if BetterThan(src, dst) {
		return "replace"
	}
	return "skip_lower"
}

// AlbumDirKey 把专辑目录名归一成"去掉年份"的形式，用来判断两个目录名
// 指的是不是同一张专辑。库里已经有「十一月的萧邦」，模板却算出
// 「2005 - 十一月的萧邦」时，这两者必须能对上——否则同一张专辑会被拆成两个目录，
// 这是用户最不能接受的一种脏数据。
func AlbumDirKey(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(stripAlbumYear(name)))
}

// SameAlbumDir 判断两个目录名是否是同一张专辑（允许年份写法不同）。
func SameAlbumDir(a, b string) bool {
	ka, kb := AlbumDirKey(a), AlbumDirKey(b)
	return ka != "" && ka == kb
}

// Summarize 统计规划结果，供前端显示总量。
func Summarize(items []Item) PlanSummary {
	var s PlanSummary
	for _, it := range items {
		s.Total++
		switch it.Conflict {
		case "":
			// 有备注 = 标签或目录不全，但仍然落得下来；这类不是错，只是需要知道。
			// 库里已有同专辑目录时也算「有小瑕疵」：照这个路径落下去，
			// 同一张专辑会被拆成两个目录，虽然不是错，但值得在入库前看一眼。
			if len(it.Notes) > 0 || it.DirHint != "" {
				s.Warned++
			} else {
				s.Ready++
			}
		case "unknown":
			s.Uncertain++
		case "exists", "dup":
			s.Conflicts++
		}
	}
	return s
}

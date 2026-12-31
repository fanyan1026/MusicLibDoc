package organize

// 适配各种库的格式。
//
// 每个 NAS、每个人的库长得都不一样：有的「年份 - 专辑」，有的「专辑 (年份)」，
// 有的干脆没有分类层。硬编码一种模板等于逼用户改库。这里提供三件事：
//
//	1. Presets —— 内置几套常见形状，选一个再微调，不用背 {变量} 语法。
//	2. DetectTemplate —— 拿库里已有路径反推「现在是什么形状」，直接给出能复现
//	   它的模板。库里历史再乱，也至少能挑出占多数的那一种，并说明占多少。
//	3. 复用已有专辑目录（逻辑在 Collect）—— 模板算出的目录名若与库里已有的是
//	   同一张专辑（只差年份写法），就落进已有目录，而不是新建一个兄弟目录。
//
// 反推是启发式的。猜不准的地方（哪一层是分类、哪一层是年份）会写进 Note
// 让用户核对，不装成"很确定"的样子。

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/pathguard"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// TemplatePreset 是一套可选命名风格。
type TemplatePreset struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	Template string `json:"template"`
	Note     string `json:"note"`
}

// Presets 返回内置命名风格。都是「分类在前」这一族的变体，附一个不带分类的、
// 一个最扁平的、一个年份独立成层的——覆盖实测中见到的四类库形状。
func Presets() []TemplatePreset {
	return []TemplatePreset{
		{
			Key:      "year-first",
			Name:     "年份在前",
			Template: "{分类}/{专辑艺人}/{年} - {专辑}/{碟盘}/{曲号:02} - {歌名}",
			Note:     "华语/周杰伦/2005 - 十一月的萧邦/01 - 夜曲.flac。当前默认，贴合「年份在前」的库。",
		},
		{
			Key:      "album-paren-year",
			Name:     "专辑 (年份)",
			Template: "{分类}/{专辑艺人}/{专辑} ({年})/{碟盘}/{曲号:02} - {歌名}",
			Note:     "华语/周杰伦/十一月的萧邦 (2005)/01 - 夜曲.flac。MoviePilot 默认形状，从 MP 搬来的库多是这种。缺年份时括号整段消失，不会留下「专辑 ()」。",
		},
		{
			Key:      "album-only",
			Name:     "专辑不带年份",
			Template: "{分类}/{专辑艺人}/{专辑}/{碟盘}/{曲号:02} - {歌名}",
			Note:     "华语/周杰伦/十一月的萧邦/01 - 夜曲.flac。年份不参与目录，完全靠标签和刮削管理。",
		},
		{
			Key:      "no-category",
			Name:     "不带分类层",
			Template: "{专辑艺人}/{年} - {专辑}/{碟盘}/{曲号:02} - {歌名}",
			Note:     "周杰伦/2005 - 十一月的萧邦/01 - 夜曲.flac。库根下直接按艺人分，没有华语/欧美这种分类层。",
		},
		{
			Key:      "flat-artist",
			Name:     "艺人/专辑/曲号",
			Template: "{艺人}/{专辑}/{碟盘}/{曲号:02}. {歌名}",
			Note:     "周杰伦/十一月的萧邦/01. 夜曲.flac。最扁平：不带年份、不带分类、曲号后用点。",
		},
		{
			Key:      "artist-year-album",
			Name:     "艺人/年份/专辑",
			Template: "{艺人}/{年}/{专辑}/{碟盘}/{曲号:02} - {歌名}",
			Note:     "周杰伦/2005/十一月的萧邦/01 - 夜曲.flac。年份单独一层，常见于 foobar / iTunes 早期的整理结果。",
		},
	}
}

// StyleGuess 是「从现有库反推模板」的结果。
type StyleGuess struct {
	Template string   `json:"template"`
	Ratio    float64  `json:"ratio"`   // 命中最常见形状的路径占比
	Matched  int      `json:"matched"` // 命中条数
	Total    int      `json:"total"`   // 参与统计的条数
	Note     string   `json:"note"`    // 猜测不确定的地方
	Samples  []string `json:"samples"` // 几段真实的相对路径，给用户核对
}

// pathShape 是一条相对路径的结构特征。
type pathShape struct {
	layers    int    // 总层数（含文件名）
	yearPos   string // none / prefix / paren / bracket / separate
	nameStyle string // dash / dot / space / plain
	hasDisc   bool
}

var (
	yearRe       = regexp.MustCompile(`(?:19|20)[0-9]{2}`)
	yearPrefixRe = regexp.MustCompile(`^\d{4}\s*[-–—]\s*`)
	yearParenRe  = regexp.MustCompile(`\(\s*\d{4}\s*\)`)
	yearBrackRe  = regexp.MustCompile(`\[\s*\d{4}\s*\]`)
	yearAloneRe  = regexp.MustCompile(`^\d{4}$`)
	discLayerRe  = regexp.MustCompile(`(?i)^disc\s*\d+$`)
	nameDashRe   = regexp.MustCompile(`^\d{1,3}\s*-\s*`)
	nameDotRe    = regexp.MustCompile(`^\d{1,3}\.\s*`)
	nameSpaceRe  = regexp.MustCompile(`^\d{1,3}\s+`)
	catWordRe    = regexp.MustCompile(`^(华语|国语|粤语|闽南语|欧美|日韩|日语|韩语|古典|民乐|摇滚|流行|爵士|电子|原声|影视|动漫|游戏|有声|其他|中文|英文|Chinese|Western|Japanese|Korean|Classical|Pop|Rock|Jazz|OST)$`)
)

// DetectTemplate 从库里已有路径反推命名形状。
// root 是目标音乐库根；为空时按绝对路径本身分层（适合调用方已切成相对路径的场景）。
func DetectTemplate(paths []string, root string) (StyleGuess, bool) {
	root = strings.TrimSpace(root)
	var rel []string
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		cp := filepath.Clean(p)
		// 先尝试切成 root 之下的相对路径。注意不能先判 filepath.IsAbs：
		// Windows 上 "/vol2/1000/music/..." 这种没有盘符的根路径 IsAbs 返回 false，
		// 会把整条路径当相对路径分层，算出来的层数全错。
		if root != "" {
			if inner, ok := trimUnder(root, cp); ok {
				rel = append(rel, inner)
				continue
			}
		}
		if !filepath.IsAbs(cp) {
			rel = append(rel, filepath.ToSlash(cp))
		}
	}
	if len(rel) == 0 {
		return StyleGuess{}, false
	}

	counts := map[pathShape]int{}
	sampleByShape := map[pathShape]string{}
	for _, r := range rel {
		sh := describeShape(r)
		// 只有「目录 + 文件名」及以上的路径才参与统计：直接躺在根下的散文件
		// 说明库还没成形，用它反推会得到一条不存在的模板。
		if sh.layers < 2 {
			continue
		}
		counts[sh]++
		if _, ok := sampleByShape[sh]; !ok {
			sampleByShape[sh] = r
		}
	}
	if len(counts) == 0 {
		return StyleGuess{}, false
	}

	var best pathShape
	bestN := 0
	for sh, n := range counts {
		// 条数优先；同样多时取层数少的（更通用的模板）。
		if n > bestN || (n == bestN && sh.layers < best.layers) {
			best, bestN = sh, n
		}
	}
	total := 0
	for _, n := range counts {
		total += n
	}

	firstSet := map[string]bool{}
	for _, r := range rel {
		parts := splitRel(r)
		if len(parts) >= 2 {
			firstSet[parts[0]] = true
		}
	}
	firstIsCategory := looksLikeCategory(firstSet)

	tpl, note := shapeToTemplate(best, firstIsCategory)
	g := StyleGuess{
		Template: tpl,
		Ratio:    float64(bestN) / float64(total),
		Matched:  bestN,
		Total:    total,
		Note:     note,
		Samples:  []string{},
	}
	for sh, s := range sampleByShape {
		if sh == best {
			g.Samples = append(g.Samples, s)
		}
	}
	sort.Strings(g.Samples)
	if len(g.Samples) > 3 {
		g.Samples = g.Samples[:3]
	}
	return g, true
}

func trimUnder(root, p string) (string, bool) {
	root = filepath.Clean(root)
	pp := filepath.Clean(p)
	// 先走字面相对路径：大小写、分隔符一致时最快也最准确。
	if rel, err := filepath.Rel(root, pp); err == nil && rel != "." && rel != ".." &&
		!strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return filepath.ToSlash(rel), true
	}
	// 字面前缀不匹配时（大小写不敏感文件系统、软链根/子目录），按统一路径关系
	// 判断是否仍在库内，再用祖先目录的 os.SameFile 身份剥出逻辑相对路径。
	if store.Relate(pp, root) != store.PathInside {
		return "", false
	}
	if rr, rerr := pathguard.ResolveSymlinks(root); rerr == nil {
		if rp, perr := pathguard.ResolveSymlinks(pp); perr == nil {
			if rel, err := filepath.Rel(rr, rp); err == nil && rel != "." && rel != ".." &&
				!strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
				return filepath.ToSlash(rel), true
			}
		}
	}
	rootAbs, rerr := filepath.Abs(root)
	pAbs, perr := filepath.Abs(pp)
	if rerr != nil || perr != nil {
		return "", false
	}
	rParts, pParts := splitPathComponents(rootAbs), splitPathComponents(pAbs)
	if len(pParts) <= len(rParts) {
		return "", false
	}
	pVol := filepath.VolumeName(pAbs)
	ancestor := string(os.PathSeparator)
	if pVol != "" {
		ancestor = pVol + string(os.PathSeparator)
	}
	ancestor = filepath.Join(append([]string{ancestor}, pParts[:len(rParts)]...)...)
	ri, err1 := os.Stat(rootAbs)
	ai, err2 := os.Stat(ancestor)
	if err1 != nil || err2 != nil || !os.SameFile(ri, ai) {
		return "", false
	}
	return filepath.ToSlash(filepath.Join(pParts[len(rParts):]...)), true
}

func splitPathComponents(p string) []string {
	vol := filepath.VolumeName(p)
	rest := strings.TrimPrefix(p, vol)
	rest = strings.TrimLeft(rest, string(os.PathSeparator))
	if os.PathSeparator == '\\' {
		rest = strings.TrimLeft(rest, `/\`)
	}
	if rest == "" {
		return nil
	}
	return strings.FieldsFunc(rest, func(r rune) bool {
		return r == '/' || r == os.PathSeparator
	})
}

func splitRel(rel string) []string {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// describeShape 判断一条相对路径的结构。
// 年份只看紧邻文件的那层目录（专辑层），再看它上面一层是不是单独的年份目录。
func describeShape(rel string) pathShape {
	parts := splitRel(rel)
	sh := pathShape{layers: len(parts)}
	if len(parts) < 2 {
		return sh
	}
	base := strings.TrimSuffix(parts[len(parts)-1], filepath.Ext(parts[len(parts)-1]))

	albumLayer := parts[len(parts)-2]
	switch {
	case yearPrefixRe.MatchString(albumLayer):
		sh.yearPos = "prefix"
	case yearParenRe.MatchString(albumLayer):
		sh.yearPos = "paren"
	case yearBrackRe.MatchString(albumLayer):
		sh.yearPos = "bracket"
	case yearRe.MatchString(albumLayer):
		sh.yearPos = "inline"
	}
	if sh.yearPos == "" && len(parts) >= 3 && yearAloneRe.MatchString(strings.TrimSpace(parts[len(parts)-3])) {
		sh.yearPos = "separate"
	}

	for _, p := range parts[:len(parts)-1] {
		if discLayerRe.MatchString(strings.TrimSpace(p)) {
			sh.hasDisc = true
			break
		}
	}

	switch {
	case nameDashRe.MatchString(base):
		sh.nameStyle = "dash"
	case nameDotRe.MatchString(base):
		sh.nameStyle = "dot"
	case nameSpaceRe.MatchString(base):
		sh.nameStyle = "space"
	default:
		sh.nameStyle = "plain"
	}
	return sh
}

// shapeToTemplate 把结构特征翻成模板。
//
// 分配方式：先按「紧邻文件 → 根」的顺序排出目录层（碟盘、专辑、年份、艺人、
// 分类），再整体反转成模板的书写顺序。这样无论目录有几层，专辑层都不会被
// 错放到中间去——那是模板一错、整个库都跟着错的一步。
func shapeToTemplate(sh pathShape, firstIsCategory bool) (string, string) {
	var notes []string
	nDirs := sh.layers - 1

	albumLayer := "{专辑}"
	switch sh.yearPos {
	case "prefix":
		albumLayer = "{年} - {专辑}"
	case "paren":
		albumLayer = "{专辑} ({年})"
	case "bracket":
		albumLayer = "{专辑} [{年}]"
	case "inline":
		notes = append(notes, "库中年份写法不统一（既不是「年 - 专辑」也不是「专辑 (年)」），专辑层按 {专辑} 处理，年份请按实际写法手改")
	}

	// near：从「紧邻文件」向根方向排。
	var near []string
	if sh.hasDisc && nDirs >= 2 {
		near = append(near, "{碟盘}")
	}
	near = append(near, albumLayer)
	rest := nDirs - len(near)

	// 剩余的层按 年份（独立成层时）→ 艺人 → 分类 的顺序补，不够就补分类。
	cand := []string{}
	if sh.yearPos == "separate" {
		cand = append(cand, "{年}")
	}
	cand = append(cand, "{专辑艺人}")
	if firstIsCategory {
		cand = append(cand, "{分类}")
	}
	extra := 0
	for i := 0; i < rest; i++ {
		if i < len(cand) {
			near = append(near, cand[i])
			continue
		}
		// 角色用尽后不能再补 {分类}：cand 里可能已经有分类层，再补一个
		// 会让模板出现两层 {分类}，整理后生成「华语/华语/…」。
		// 多出来的层直接省略，模板仍可用，只在 notes 里提醒手改。
		extra++
	}
	if extra > 0 {
		notes = append(notes, fmt.Sprintf("目录层数比能识别的角色多 %d 层，最外层已省略未写进模板，请对照实际目录手改", extra))
	}
	if sh.yearPos == "separate" && rest >= 2 {
		notes = append(notes, "年份在专辑之上单独一层，已用 {年}")
	}

	// 反转成从根到文件。
	for i, j := 0, len(near)-1; i < j; i, j = i+1, j-1 {
		near[i], near[j] = near[j], near[i]
	}

	switch sh.nameStyle {
	case "dash":
		near = append(near, "{曲号:02} - {歌名}")
	case "dot":
		near = append(near, "{曲号:02}. {歌名}")
	case "space":
		near = append(near, "{曲号:02} {歌名}")
	default:
		near = append(near, "{歌名}")
	}

	if firstIsCategory {
		notes = append(notes, "第一层看起来是分类（华语/欧美这类），已用 {分类}")
	} else if nDirs >= 2 {
		notes = append(notes, "第一层不像语种/流派分类（取值多或不在常见词表），按艺人处理；若它其实是分类，把最外层换成 {分类}")
	}
	return strings.Join(near, "/"), strings.Join(notes, "；")
}

// looksLikeCategory 判断第一层目录名是否像「语种/流派分类」：
// 取值集合很小、大部分能对上常见分类词、名字短。艺人目录会多得多。
func looksLikeCategory(set map[string]bool) bool {
	if len(set) == 0 || len(set) > 12 {
		return false
	}
	hit := 0
	for name := range set {
		if catWordRe.MatchString(strings.TrimSpace(name)) {
			hit++
		}
	}
	return hit*2 >= len(set)
}

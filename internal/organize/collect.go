package organize

// 扫盘 + 规划。预览接口和执行任务都用这一份，避免「预览看到的」和「执行做的」
// 变成两套逻辑。

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/cue"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// ErrBadConfig 表示配置缺失或不合法（对应 HTTP 400）。
var ErrBadConfig = errors.New("整理配置不完整")

// DefaultLimit 一次最多规划多少首。
const DefaultLimit = 500

// skipDirs 待整理目录里常见的系统/垃圾目录，直接跳过。
var skipDirs = map[string]bool{
	"@eaDir": true, ".@__thumb": true, "#recycle": true, "@Recycle": true, "lost+found": true,
}

// CollectResult 是一次扫盘规划的全部产出。
type CollectResult struct {
	Inbox     string
	Root      string
	Template  string
	Overwrite string
	Rule      Rule
	Warnings  []string
	Items     []Item
	Total     int // 待整理目录里的音频总数（可能大于 len(Items)）
	Limit     int
}

// Truncated 报告是否因为上限而只规划了一部分。
func (c *CollectResult) Truncated() bool { return c.Total > len(c.Items) }

// Collect 读配置、遍历待整理目录、逐首规划目标路径。全程只读。
func Collect(cfg core.Obj, limit int) (*CollectResult, error) {
	if limit <= 0 {
		limit = DefaultLimit
	}
	org, _ := cfg["organize"].(core.Obj)
	inbox := strings.TrimSpace(core.Str(org["inbox"]))
	root := strings.TrimSpace(core.Str(org["root"]))
	tpl := strings.TrimSpace(core.Str(org["template"]))
	overwrite := strings.ToLower(strings.TrimSpace(core.Str(org["overwrite"])))
	if overwrite == "" {
		overwrite = "quality"
	}
	if tpl == "" {
		tpl = DefaultTemplate
	}
	if inbox == "" {
		return nil, ErrBadConfig
	}
	if root == "" {
		return nil, ErrBadConfig
	}
	if !store.ValidMusicDir(inbox) {
		return nil, ErrBadConfig
	}
	if !store.ValidMusicDir(root) {
		return nil, ErrBadConfig
	}

	res := &CollectResult{
		Inbox: inbox, Root: root, Template: tpl, Overwrite: overwrite, Limit: limit,
		Rule: Rule{
			Template: tpl,
			Root:     root,
			Inbox:    inbox,
			// 与地区层共用一套规则：内置华语/日韩/欧美/其它兜底、目录改名都在里面，
			// 不能只 ParseCategoryRules，否则配置里少写几类就没有兜底了。
			Categories: CategoryRulesFromConfig(cfg),
			Overwrite:  overwrite,
		},
	}
	// 待整理放在音乐库内部会很自然，但扫描会先把这些文件收进库（标签可能全空），
	// 整理完的目录又会被 watcher 当成外部新增。这里只提示，不阻止。
	if insideDir(root, inbox) {
		res.Warnings = append(res.Warnings,
			"「待整理」目录在目标音乐库内部：扫描会先把这里的文件当成正式曲目收录，建议放到音乐库之外")
	}

	// 先收全量再做过滤和截断：如果先按 limit 截前 500 个音频、再过滤 CUE 整轨，
	// 候选项全是整轨时这一批会被全部丢掉，后面的普通文件永远轮不到，每次预览
	// 都重复处理同一批。过滤后在合格文件里取前 limit 个，总数按合格文件算。
	files, err := collectAudio(inbox)
	if err != nil {
		return nil, err
	}
	// 被 .cue 指向的整轨不进整理：它是切分对象，跟着一起入库会让同一张专辑
	// 既有整轨又有分轨。分轨切出来后再走预览，整轨自己就能被跳过。
	kept, skipped := dropCueWholeTracks(files)
	if skipped > 0 {
		res.Warnings = append(res.Warnings, "跳过 "+strconv.Itoa(skipped)+
			" 首被 .cue 指向的整轨音频（它们是切分对象；切出分轨后再入库）")
	}
	res.Total = len(kept)
	if len(kept) > limit {
		kept = kept[:limit]
	}
	files = kept

	// 父目录列表缓存：500 首通常只落在十几个艺人目录里。
	dirEntries := map[string][]string{}
	readDirNames := func(dir string) []string {
		if v, ok := dirEntries[dir]; ok {
			return v
		}
		var names []string
		if ents, err := os.ReadDir(dir); err == nil {
			for _, e := range ents {
				if e.IsDir() {
					names = append(names, e.Name())
				}
			}
		}
		dirEntries[dir] = names
		return names
	}

	seen := map[string]bool{}
	probe := func(dst string) (bool, int) {
		if seen[dst] {
			// 同批重名：目标还不存在，但已被这一批的另一首占了。
			return true, 0
		}
		st, err := os.Stat(dst)
		if err != nil || st.IsDir() {
			return false, 0
		}
		target, err := media.ReadAudio(dst) // #nosec G304 -- dst 由规划器在音乐库根目录下拼出
		if err != nil {
			return true, 0
		}
		return true, QualityScore(target)
	}

	// 复用已有专辑目录：库里已经有「2005 - 十一月的萧邦」，模板算出
	// 「十一月的萧邦」（缺年份）时，落进已有目录而不是新建兄弟目录。
	// 这是「适配各种库格式」的关键一环——模板可以换，存量库的风格不该被拆碎。
	reuseDir := true
	if b, ok := org["reuse_album_dir"].(bool); ok {
		reuseDir = b
	}

	// 从库里已有的目录反推「艺人 → 分类」，再用地区缓存补新艺人、按库形状
	// 决定细分层：整理落位必须沿用库里已有的结构，不能各算各的。
	EnrichRuleRegions(cfg, &res.Rule)

	res.Items = make([]Item, 0, len(files))
	for _, p := range files {
		info, err := media.ReadAudio(p)
		if err != nil {
			// 读不出标签不等于不能整理：文件名和父目录往往还在。
			info = &media.AudioInfo{Path: p}
			if st, e := os.Stat(p); e == nil {
				info.Size = st.Size()
				info.MTime = st.ModTime().Unix()
			}
		}

		it := PlanFile(info, res.Rule, probe)
		it.Lyric, it.Cover = SidecarsFor(p)
		if err != nil {
			it.Notes = append(it.Notes, "读取标签失败："+err.Error())
		}

		// 复用库里已有的同专辑目录。只在「能落库」的项上做；已冲突的项保持
		// 原有判定，不要因为换目录把冲突藏掉。
		if reuseDir && it.Conflict == "" && it.DstDir != "" {
			if alt, ok := pickReusedAlbumDir(it.DstDir, readDirNames); ok {
				it.DstDir = filepath.Join(filepath.Dir(it.DstDir), alt)
				it.Dst = filepath.Join(it.DstDir, it.DstName)
				it.ReusedDir = alt
				// 换目录之后的目标要重新查一遍：可能已存在同名文件，
				// 也可能被本批别的文件先占了。
				if seen[it.Dst] {
					it.Conflict = "dup"
					it.Reason = "同一批里有两首文件算出同一个目标"
				} else if st, statErr := os.Stat(it.Dst); statErr == nil && !st.IsDir() {
					it.Conflict = "exists"
					it.Reason = "目标已存在同名文件"
					if target, rErr := media.ReadAudio(it.Dst); rErr == nil {
						it.TargetQuality = QualityScore(target)
					}
					it.Verdict = decideOverwrite(res.Rule.Overwrite, it.Quality, it.TargetQuality)
				}
			}
		}

		// 批内重复要在规划之后判：probe 只能说「存在」，分不清是磁盘上真有
		// 还是这一批先算出来的。
		if seen[it.Dst] && (it.Conflict == "exists" || it.Conflict == "") {
			it.Conflict = "dup"
			it.Reason = "同一批里有两首文件算出同一个目标"
		}
		seen[it.Dst] = true

		// 同专辑但目录名不同：库里叫「十一月的萧邦」，模板算出
		// 「2005 - 十一月的萧邦」。不提示的话，一次整理就把一张专辑拆成两个目录。
		if it.DstDir != "" {
			base := filepath.Base(it.DstDir)
			for _, name := range readDirNames(filepath.Dir(it.DstDir)) {
				if name != base && SameAlbumDir(name, base) {
					it.DirHint = "库里已有同专辑目录「" + name + "」，本次会新建「" + base + "」"
					break
				}
			}
		}

		res.Items = append(res.Items, it)
	}
	return res, nil
}

// scanArtistRegions 从库里已有的目录反推「艺人 → 分类」。
//
// 只认第一层目录名恰好是某个分类规则目录的（root/华语/周杰伦/…），
// 这样不会把某个艺人的目录误当成分类。第二层视为艺人目录；
// 名字里带四位年份的直接跳过——那更像专辑目录，不是艺人。
func scanArtistRegions(root string, rules []CategoryRule) map[string]string {
	lib := libraryAlbumDirs()
	return scanArtistRegionsFrom(root, rules, lib)
}

// libraryAlbumDirs 从曲库里取全部专辑目录（路径的权威来源）。
// 用曲库而不是重新读盘，好处是「用户当下看到的库」和「判定用的结构」永远一致，
// 而且不用把 2000 多个目录再遍历一遍。
func libraryAlbumDirs() []string {
	var out []string
	store.DbRead(func(db core.Obj) {
		for _, raw := range store.DbTracks(db) {
			t, _ := raw.(core.Obj)
			if t == nil {
				continue
			}
			d := strings.TrimSpace(core.Str(t["album_dir"]))
			if d == "" {
				d = filepath.Dir(core.Str(t["path"]))
			}
			if d != "" {
				out = append(out, filepath.Clean(d))
			}
		}
	})
	return out
}

// scanArtistRegionsFrom 按「曲目实际落在哪个目录」推出艺人 → 分类，不数层数。
//
// 判断依据只有一条：直接放音频文件的目录是专辑目录，它的父目录是艺人目录，
// 艺人目录之上（直到库根）的每一层都只是分类层。这样无论库是
//
//	华语 / 周杰伦 / 专辑
//	华语 / 女歌手 / 周杰伦 / 专辑
//	日韩 / 组合 / 五月天 / 专辑
//
// 都能认对，也不会把「女歌手」「组合」这种中间层当成艺人。
//
// 分类判定取「艺人目录之上的所有层」：任意一层命中配置里的分类目录名就算这个分类，
// 因此多层分类（地区 + 性别）只要有一层是地区就能落到地区。
func scanArtistRegionsFrom(root string, rules []CategoryRule, albumDirs []string) map[string]string {
	out := map[string]string{}
	root = filepath.Clean(strings.TrimSpace(root))
	if root == "" || root == "." || len(albumDirs) == 0 {
		return out
	}
	catOf := map[string]string{}
	for _, r := range rules {
		if d := strings.TrimSpace(r.Dir); d != "" {
			catOf[normDirName(d)] = r.Dir
		}
	}
	if len(catOf) == 0 {
		return out
	}
	for _, albumDir := range albumDirs {
		albumDir = filepath.Clean(albumDir)
		if !withinRoot(albumDir, root) {
			continue
		}
		artistDir := filepath.Dir(albumDir)
		// 歌直接放在艺人目录里（没有单独的专辑目录）：专辑目录本身就是艺人目录，
		// 否则会把上级的「华语」当成艺人名记进映射。
		if _, isCat := catOf[normDirName(filepath.Base(artistDir))]; isCat || artistDir == root {
			artistDir = albumDir
		}
		if artistDir == root {
			continue
		}
		catName := ""
		for p := filepath.Dir(artistDir); withinRoot(p, root) || p == root; p = filepath.Dir(p) {
			if c, ok := catOf[normDirName(filepath.Base(p))]; ok {
				catName = c
				break
			}
			if p == root {
				break
			}
		}
		if catName == "" {
			continue
		}
		base := filepath.Base(artistDir)
		if yearRe.MatchString(base) {
			continue
		}
		key := normArtistKey(base)
		if key == "" {
			continue
		}
		if _, dup := out[key]; !dup {
			out[key] = catName
		}
	}
	return out
}

func normDirName(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// withinRoot 判断 p 是否在 root 之下（不含 root 本身）。
func withinRoot(p, root string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// pickReusedAlbumDir 在专辑目录的父目录里找同一张专辑的已有目录。
//
// 只在「目标目录的最后一级就是专辑层」时才有意义（默认模板与内置预设都满足）。
// 精确同名不算复用——那本来就是同一个目录，路径不用改。
func pickReusedAlbumDir(dstDir string, readDir func(string) []string) (string, bool) {
	base := filepath.Base(dstDir)
	parent := filepath.Dir(dstDir)
	if base == "" || base == "." || parent == dstDir || parent == "." {
		return "", false
	}
	for _, name := range readDir(parent) {
		if name == base {
			return "", false
		}
	}
	for _, name := range readDir(parent) {
		if SameAlbumDir(name, base) {
			return name, true
		}
	}
	return "", false
}

// collectAudio 递归收集待整理目录下的全部音频文件（只记路径，不截断）。
// 截断交给调用方在过滤 CUE 整轨之后做，避免「先截后滤」把合格文件饿死。
func collectAudio(dir string) ([]string, error) {
	logicalRoot := filepath.Clean(dir)
	walkRoot, err := store.ResolveWalkRoot(dir)
	if err != nil {
		return nil, err
	}
	var files []string
	err = filepath.WalkDir(walkRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			// 单个子目录读不了不该让整次预览失败。
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if filepath.Clean(p) == walkRoot {
				return nil
			}
			name := d.Name()
			if strings.HasPrefix(name, ".") || skipDirs[name] {
				return fs.SkipDir
			}
			return nil
		}
		if !store.IsAudioExt(strings.ToLower(filepath.Ext(p))) {
			return nil
		}
		// 软链根按真实路径遍历，但对外仍返回用户配置的逻辑前缀，后续
		// insideDir/整理落位才不会把整批文件判成“库外”。
		if walkRoot != logicalRoot && strings.HasPrefix(p, walkRoot+string(os.PathSeparator)) {
			p = logicalRoot + p[len(walkRoot):]
		}
		files = append(files, p)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

// insideDir 判断 child 是否在 parent 内部（含 parent 自身）。
func insideDir(parent, child string) bool {
	parent = filepath.Clean(parent)
	child = filepath.Clean(child)
	if parent == child {
		return true
	}
	return strings.HasPrefix(child, parent+string(os.PathSeparator))
}

// ParseCategoryRules 把配置里的分类表还原成 CategoryRule。
// 配置损坏时返回空表（分类层整体消失），不带着半条规则去猜目录。
func ParseCategoryRules(raw interface{}) []CategoryRule {
	list, ok := raw.([]interface{})
	if !ok {
		return nil
	}
	rules := make([]CategoryRule, 0, len(list))
	for _, x := range list {
		m, ok := x.(core.Obj)
		if !ok {
			continue
		}
		dir := strings.TrimSpace(core.Str(m["dir"]))
		if dir == "" {
			continue
		}
		var kws []string
		if k, ok := m["keywords"].([]interface{}); ok {
			for _, s := range k {
				if v := strings.TrimSpace(core.Str(s)); v != "" {
					kws = append(kws, v)
				}
			}
		}
		cjk, _ := m["cjk"].(bool)
		script := strings.ToLower(strings.TrimSpace(core.Str(m["script"])))
		switch script {
		case "han", "kana", "hangul", "latin":
		default:
			script = ""
		}
		rules = append(rules, CategoryRule{Dir: dir, Keywords: kws, CJK: cjk, Script: script})
	}
	return rules
}

// CategoryRulesFromConfig 从整份配置里取分类规则（供后台任务复用）。
// 和整理时一样先把标准分类名换成用户固定的库内目录名，避免后台统计
// 按「华语」去库里找、而库里的那一层其实叫「国语」。
func CategoryRulesFromConfig(cfg core.Obj) []CategoryRule {
	if !RegionLayerEnabled(cfg) {
		return nil
	}
	org, _ := cfg["organize"].(core.Obj)
	rules := ParseCategoryRules(org["categories"])
	// 华语 / 日韩 / 欧美 内置兜底规则：老配置没写这三类时也能按名字形判个大概，
	// 免得没识别到国家码的新艺人只能落「其它」。用户自己写的规则永远排在前面。
	rules = appendBuiltinCategoryRules(rules)
	dirs := CategoryDirsFromConfig(cfg)
	RenameCategoryDirs(rules, dirs)
	// 「其它」那一类打上兜底标记：改名成库里的「其他」之后仍然认得出来。
	otherDir := strings.TrimSpace(core.Str(dirs["其它"]))
	if otherDir == "" {
		otherDir = "其它"
	}
	for i := range rules {
		if strings.TrimSpace(rules[i].Dir) == otherDir {
			rules[i].Other = true
			break
		}
	}
	return rules
}

// builtinCategoryRules 是内置于程序的三个地区判据，用户可在设置里覆盖。
var builtinCategoryRules = []CategoryRule{
	{Dir: "华语", Keywords: []string{"mandopop", "cantopop", "国语", "华语", "粤语", "中文"}, Script: "han"},
	{Dir: "日韩", Keywords: []string{"jpop", "kpop", "j-rock", "k-rock"}, Script: "kana"},
	{Dir: "欧美", Keywords: []string{"pop", "rock", "jazz", "classical", "electronic", "country", "folk", "hiphop", "rnb"}, Script: "latin"},
	// 「其它」不按关键词也不按字形，只当兜底：认不出的都归它。
	{Dir: "其它", Other: true},
}

func appendBuiltinCategoryRules(rules []CategoryRule) []CategoryRule {
	// 分类表被用户清空时也要补回内置四类：修复前这里直接 return，
	// 清空后新艺人既没有地区兜底，也没有「其它」兜底，会悬空在库根。
	if len(rules) == 0 {
		return append([]CategoryRule(nil), builtinCategoryRules...)
	}
	has := map[string]bool{}
	for _, r := range rules {
		has[strings.TrimSpace(r.Dir)] = true
	}
	for _, b := range builtinCategoryRules {
		if has[b.Dir] {
			continue
		}
		rules = append(rules, b)
	}
	return rules
}

// LibraryAlbumDirs 从当前曲库读出所有专辑目录，供后台做结构统计
// （例如判断某个分类下已有专辑是平三层还是细分四层）。
func LibraryAlbumDirs() []string { return libraryAlbumDirs() }

// ScanArtistRegions 是从库里反推「艺人 → 分类」的导出版，供后台任务复用。
func ScanArtistRegions(root string, rules []CategoryRule) map[string]string {
	return scanArtistRegions(root, rules)
}

// NormArtistKey 是艺人名归一的导出版，判断两处写的名字是否同一个人用。
func NormArtistKey(s string) string { return normArtistKey(s) }

// dropCueWholeTracks 剔除「同目录有 .cue 且被 cue 的 FILE 行指向」的整轨文件。
// 只按目录缓存一次解析结果：500 首通常只落在十几个目录里，不需要每首都读 cue。
func dropCueWholeTracks(files []string) ([]string, int) {
	byDir := map[string]map[string]bool{}
	out := make([]string, 0, len(files))
	skipped := 0
	for _, f := range files {
		dir := filepath.Dir(f)
		set, ok := byDir[dir]
		if !ok {
			set = map[string]bool{}
			if ents, err := os.ReadDir(dir); err == nil {
				for _, e := range ents {
					if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".cue") {
						continue
					}
					sh, err := cue.ParseFile(filepath.Join(dir, e.Name()))
					if err != nil || strings.TrimSpace(sh.File) == "" {
						continue
					}
					// 单 FILE 整轨：它自己就是切分对象。
					// 多 FILE：只有挂了多轨的 FILE 才是整轨；一轨一文件的 cue 每首
					// 都是正常曲目，只补标签不改结构，不能跳过。
					if !sh.MultiFile() {
						base := filepath.Base(strings.ReplaceAll(sh.File, "\\", "/"))
						set[strings.ToLower(base)] = true
						continue
					}
					for _, g := range sh.Groups {
						if g.Count > 1 && strings.TrimSpace(g.File) != "" {
							base := filepath.Base(strings.ReplaceAll(g.File, "\\", "/"))
							set[strings.ToLower(base)] = true
						}
					}
				}
			}
			byDir[dir] = set
		}
		if set[strings.ToLower(filepath.Base(f))] {
			skipped++
			continue
		}
		out = append(out, f)
	}
	return out, skipped
}

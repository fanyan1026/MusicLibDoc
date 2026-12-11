package organize

// 歌手地区缓存与「国家码 → 分类目录」映射。
//
// 分工：
//   - 库里已有目录（scanArtistRegions）最可信，优先用；
//   - 库里没有的新艺人，用这里缓存的国家码映射到分类目录；
//   - 缓存由「识别歌手地区」任务填充，任务只在用户点按钮时跑，不自动联网。
//
// 缓存是普通的 JSON 文件（data/artist_region.json），可以手工改、可以删。
// 识别错了的直接改掉即可，不会影响已经在库里的目录。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// ArtistRegionFile 是缓存文件名，和曲库、账本同目录。
const ArtistRegionFile = "artist_region.json"

// RegionEntry 是一个艺人的地区识别结果。
type RegionEntry struct {
	Name   string `json:"name,omitempty"`   // 展示用的原始艺人名；键是归一化后的，不能直接给用户看
	Code   string `json:"code"`             // ISO 3166-1 国家码，可能为空（查不到）
	Area   string `json:"area"`             // 地区名，如 United Kingdom
	Gender string `json:"gender,omitempty"` // MusicBrainz 的 gender：male / female / 其他
	Type   string `json:"type,omitempty"`   // MusicBrainz 的 type：Person / Group …
	At     int64  `json:"at"`               // 识别时间
	Source string `json:"source"`           // musicbrainz（目前唯一来源）
}

// RegionCachePath 返回缓存文件绝对路径。
func RegionCachePath() string { return filepath.Join(store.DataDir(), ArtistRegionFile) }

// regionMu 保护地区缓存的「读—改—写」。识别任务与「忘记某位艺人」会并发
// 改同一份文件；没有互斥时后者删掉的条目会被前者用启动时的旧快照写回去。
var regionMu sync.Mutex

// LoadRegionCache 读缓存。文件不存在或损坏都返回空表，不阻断整理。
func LoadRegionCache() map[string]RegionEntry {
	regionMu.Lock()
	defer regionMu.Unlock()
	return loadRegionCacheLocked()
}

func loadRegionCacheLocked() map[string]RegionEntry {
	// 先铺内置本地清单：常见歌手不用联网就能定类，识别任务也会跳过他们。
	out := SeedArtists()
	// 用户点过「忘记」的清单条目不再回来（配置 regions.skip 里记着归一后的名字）。
	for _, k := range RegionsSkip(store.LoadConfig()) {
		delete(out, normArtistKey(k))
	}
	// 联网结果覆盖本地清单：查到的更准，用户「忘记」后重查的也以磁盘为准。
	for k, v := range loadRegionDisk() {
		out[normArtistKey(k)] = v
	}
	return out
}

// loadRegionDisk 只读磁盘缓存文件，不含内置清单。写回时要用这个，
// 否则每次保存都会把几百条清单条目固化进用户文件，之后清单更新也覆盖不掉。
func loadRegionDisk() map[string]RegionEntry {
	out := map[string]RegionEntry{}
	b, err := os.ReadFile(RegionCachePath())
	if err != nil {
		return out
	}
	var raw map[string]RegionEntry
	if err := json.Unmarshal(b, &raw); err != nil {
		return out
	}
	for k, v := range raw {
		out[normArtistKey(k)] = v
	}
	return out
}

// RegionsSkip 读配置里的 regions.skip（用户点过「忘记」的清单艺人）。
func RegionsSkip(cfg core.Obj) []string {
	org, _ := cfg["organize"].(core.Obj)
	reg, _ := org["regions"].(core.Obj)
	if reg == nil {
		return nil
	}
	list := core.ParseStringList(reg["skip"])
	out := make([]string, 0, len(list))
	for _, s := range list {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// SaveRegionCache 原子写回缓存（临时文件 + 改名），避免断电留下半个文件。
func SaveRegionCache(m map[string]RegionEntry) error {
	regionMu.Lock()
	defer regionMu.Unlock()
	return saveRegionCacheLocked(m)
}

// MergeRegionCache 只把本次真正查到的条目合并进磁盘上的最新缓存，不会用
// 任务启动时的整份快照覆盖别人（例如用户刚点的「忘记」）的改动。
func MergeRegionCache(delta map[string]RegionEntry) (int, error) {
	regionMu.Lock()
	defer regionMu.Unlock()
	cur := loadRegionDisk()
	for k, v := range delta {
		cur[normArtistKey(k)] = v
	}
	if err := saveRegionCacheLocked(cur); err != nil {
		return 0, err
	}
	return len(cur), nil
}

// UpdateRegionCache 在锁内做一次 load-modify-save，供「忘记某位艺人」使用。
func UpdateRegionCache(fn func(map[string]RegionEntry)) (int, error) {
	regionMu.Lock()
	defer regionMu.Unlock()
	cur := loadRegionDisk()
	fn(cur)
	if err := saveRegionCacheLocked(cur); err != nil {
		return 0, err
	}
	return len(cur), nil
}

func saveRegionCacheLocked(m map[string]RegionEntry) error {
	b, err := json.MarshalIndent(m, "", " ")
	if err != nil {
		return err
	}
	path := RegionCachePath()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// 临时文件名必须唯一：固定 ".tmp" 时两个写者会互相踩，写出半个/交错 JSON，
	// 加载失败又会被当成空表，表现为地区分类整体失效。
	f, err := os.CreateTemp(dir, ArtistRegionFile+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(b); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// RegionLayerEnabled 返回「地区 / 语种分类层」的总开关。默认开，
// 只有明确写成 regions.enabled=false 才关。
func RegionLayerEnabled(cfg core.Obj) bool {
	org, _ := cfg["organize"].(core.Obj)
	reg, _ := org["regions"].(core.Obj)
	if b, ok := reg["enabled"].(bool); ok {
		return b
	}
	return true
}

// CategoryDirsFromConfig 读「标准分类名 → 库里实际目录名」的固定映射。
//
// 有的库把华语那层叫「国语」「中文歌手」，靠 regionAliases 猜只能覆盖常见叫法；
// 用户在设置里固定下来以后，规则里的「华语」直接换成那个目录名，不再走猜测。
func CategoryDirsFromConfig(cfg core.Obj) map[string]string {
	org, _ := cfg["organize"].(core.Obj)
	reg, _ := org["regions"].(core.Obj)
	src, _ := reg["dirs"].(core.Obj)
	if len(src) == 0 {
		return nil
	}
	out := map[string]string{}
	for k, v := range src {
		std := strings.TrimSpace(k)
		dir := strings.TrimSpace(core.Str(v))
		if std != "" && dir != "" {
			out[std] = dir
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// RenameCategoryDirs 把一条规则里的标准分类名换成用户固定的目录名。
func RenameCategoryDirs(cats []CategoryRule, dirs map[string]string) {
	if len(dirs) == 0 {
		return
	}
	for i := range cats {
		if d, ok := dirs[cats[i].Dir]; ok && d != "" {
			cats[i].Dir = d
		}
	}
}

// RenameRegionMap 同一套固定映射，作用在「国家码 → 分类目录」和兜底目录上。
func RenameRegionMap(m map[string]string, def string, dirs map[string]string) (map[string]string, string) {
	if len(dirs) == 0 {
		return m, def
	}
	for k, v := range m {
		if d, ok := dirs[v]; ok && d != "" {
			m[k] = d
		}
	}
	if d, ok := dirs[def]; ok && d != "" {
		def = d
	}
	return m, def
}

// RegionMapFromConfig 取配置里的「国家码 → 分类目录」映射与兜底目录。
//
// 默认值覆盖中文音乐库最常见的三档：大中华区 → 华语，日韩 → 日韩，
// 其他有国家码的一律 → 欧美（只在用户没删掉默认时才生效）。
func RegionMapFromConfig(cfg core.Obj) (map[string]string, string, bool) {
	org, _ := cfg["organize"].(core.Obj)
	reg, _ := org["regions"].(core.Obj)
	enabled := true
	if b, ok := reg["enabled"].(bool); ok {
		enabled = b
	}
	out := map[string]string{}
	if m, ok := reg["map"].(core.Obj); ok {
		for k, v := range m {
			code := strings.ToUpper(strings.TrimSpace(k))
			dir := strings.TrimSpace(core.Str(v))
			if code != "" && dir != "" {
				out[code] = dir
			}
		}
	}
	def := strings.TrimSpace(core.Str(reg["default"]))
	return out, def, enabled
}

// ManualRegionsFromConfig 读「手工归类」：艺人生成到类别，优先级高于识别结果。
func ManualRegionsFromConfig(cfg core.Obj) map[string]string {
	out := map[string]string{}
	org, _ := cfg["organize"].(core.Obj)
	reg, _ := org["regions"].(core.Obj)
	if raw, ok := reg["manual"].(core.Obj); ok {
		dirs := CategoryDirsFromConfig(cfg)
		// 早期界面把「库里文件夹名」（如 2）写进了手工归类；这里转回类别名，
		// 否则预览时按类别找不到规则，会落到意料之外的目录。
		dirToCat := map[string]string{}
		for c, d := range dirs {
			if d = strings.TrimSpace(d); d != "" {
				dirToCat[d] = c
			}
		}
		for k, v := range raw {
			key := normArtistKey(k)
			cat := strings.TrimSpace(core.Str(v))
			if key == "" || cat == "" {
				continue
			}
			if _, isCat := dirs[cat]; !isCat {
				if c, ok := dirToCat[cat]; ok {
					cat = c
				}
			}
			out[key] = cat
		}
	}
	return out
}

// ImplicitOtherFallback 没配兜底类时，把「其它」这一类当兜底。
//
// 用户的预期是「识别不出地区的直接进其它」。只要分类规则或地区类别表里
// 有「其它」这一类，就让空国家码、没映射的码都落到它的目录名上。
func ImplicitOtherFallback(cfg core.Obj) string {
	dirs := CategoryDirsFromConfig(cfg)
	if d := strings.TrimSpace(dirs["其它"]); d != "" {
		return d
	}
	for _, r := range CategoryRulesFromConfig(cfg) {
		if strings.TrimSpace(r.Dir) == "其它" {
			return "其它"
		}
	}
	return ""
}

// CategoryForCountry 把国家码换成分类目录名。
//
// 没识别出国家码（空码）或码没映射时，都落到 def（「其它」这类兜底类）：
// 以前空码直接返回空串，导致识别不出来的艺人哪一层都不进，
// 用户还得手工再分一次。
func CategoryForCountry(code string, m map[string]string, def string) string {
	code = strings.ToUpper(strings.TrimSpace(code))
	if code == "" {
		return def
	}
	if dir, ok := m[code]; ok {
		return dir
	}
	// 内置口径：中东、拉美、俄罗斯、澳洲都算欧美。只在用户确实用了「欧美」
	// 这一类（映射里出现过）时才补，避免把用户删掉的类别又变出来；
	// 用户自己往别的类别里加同一个码，永远优先。
	if builtinCat, ok := builtinCodeGroups[code]; ok && usesCategory(m, builtinCat) {
		return builtinCat
	}
	return def
}

// builtinCodeGroups 是程序内置的「国家码 → 标准类别」口径。
var builtinCodeGroups = map[string]string{}

func init() {
	west := []string{
		// 俄罗斯 / 澳洲
		"RU", "AU", "NZ",
		// 中东
		"TR", "IL", "SA", "AE", "QA", "KW", "BH", "OM", "JO", "LB", "IQ", "IR", "EG", "MA", "DZ", "TN",
		// 拉美
		"BR", "MX", "AR", "CL", "CO", "PE", "VE", "UY", "EC", "BO", "PY", "CR", "CU", "DO", "PA",
		"GT", "SV", "HN", "NI", "TT",
	}
	for _, c := range west {
		builtinCodeGroups[c] = "欧美"
	}
}

// CategoryForArtistRegion 给「多语种地区」的艺人定类：新加坡、马来西亚、
// 印尼、泰国等地本地也出中文歌手，汉字名算华语，其他按兜底，
// 不能像 CN/US 那样按国家一刀切。其他地区直接按国家码映射。
// name 应当是展示用的原始艺人名，不能用归一化后的 key（会丢掉汉字）。
func CategoryForArtistRegion(name, code string, m map[string]string, def string) string {
	if MultiLanguageRegion(code) {
		if detectScript(name) == "han" {
			return chineseCategoryDir(m)
		}
		return def
	}
	return CategoryForCountry(code, m, def)
}

// multiLanguageRegions 是「本地也出中文歌手」的国家/地区：新加坡、马来西亚、
// 印尼、泰国、菲律宾、越南、缅甸、柬埔寨、老挝、文莱。这些地方不能按国家一刀切，
// 要按歌手名字形再判：汉字名算华语，其余按兜底。
var multiLanguageRegions = map[string]bool{
	"SG": true, "MY": true, "ID": true, "TH": true, "PH": true,
	"VN": true, "MM": true, "KH": true, "LA": true, "BN": true,
}

// MultiLanguageRegion 报告这个国家码是否属于「多语种、需按字形再判」的地区。
func MultiLanguageRegion(code string) bool {
	return multiLanguageRegions[strings.ToUpper(strings.TrimSpace(code))]
}

// chineseCategoryDir 返回「华语」这一类在库里的真实目录名。
func chineseCategoryDir(m map[string]string) string {
	if dir, ok := m["CN"]; ok && dir != "" {
		return dir
	}
	return "华语"
}

func usesCategory(m map[string]string, cat string) bool {
	for _, v := range m {
		if v == cat {
			return true
		}
	}
	return false
}

// MergeCachedRegions 把缓存里已识别的地区补进「艺人 → 分类」映射。
//
// 库里已有目录的映射优先：同一艺人在库里已经有分类目录时，不去改它。
// 这样用户手工调整过的分类不会被联网结果覆盖。
// useSplit 决定某个分类要不要细分（nil 表示细分层不可用）。
func MergeCachedRegions(regions map[string]string, cache map[string]RegionEntry, m map[string]string, def string, sp RegionSplit, useSplit func(cat string) bool) {
	for key, e := range cache {
		if _, exists := regions[key]; exists {
			continue
		}
		var cat string
		if MultiLanguageRegion(e.Code) {
			// 缓存键是归一化后的写法（英文名会变成 ericmoo），不能拿它判字形：
			// 巫启贤这类「中文主名 + 英文别名」会被误判成 latin。优先用展示名，
			// 没有展示名时才退回 key。
			name := strings.TrimSpace(e.Name)
			if name == "" {
				name = key
			}
			cat = CategoryForArtistRegion(name, e.Code, m, def)
		} else {
			cat = CategoryForCountry(e.Code, m, def)
		}
		if cat == "" {
			continue
		}
		if useSplit == nil || !useSplit(cat) {
			regions[key] = cat
			continue
		}
		regions[key] = JoinCategory(cat, SubDirForEntry(e, sp))
	}
}

// regionAliases 是「标准分类名 → 库里实际可能叫的名字」。
//
// 同一个意思各家库叫法不同：华语 / 中文歌手 / 国语，日韩 / 日本韩国，欧美 / 西方。
// 映射表里写的是标准名，落到路径时再对齐成你库里用的那个目录名。
var regionAliases = map[string][]string{
	"华语": {"华语", "中文歌手", "中文", "国语", "华语歌手", "华语音乐"},
	"日韩": {"日韩", "日韩歌手", "日韩音乐"},
	// 日本/韩国单独成条目：只服务各自的语种，不再让「日韩」在两者里
	// 按 ReadDir 顺序挑第一个，否则韩国歌手会被搬进日本目录。
	"日本": {"日本", "日本歌手"},
	"韩国": {"韩国", "韩国歌手"},
	"欧美": {"欧美", "西方", "欧美歌手", "西乐", "外文", "其他"},
}

// AlignRegionMap 把「国家码 → 分类目录」里的标准名，换成库里真正在用的目录名；
// 没配兜底目录时，用库里已有的「欧美」类目录兜底（因为剩下的是剩下的）。
//
// 例：库里只有「华语 / 欧美 / 日韩」三类，映射写 CN→华语 会原样命中；
// 库里叫「中文歌手」时，CN→华语 会被改成 CN→中文歌手，不会新建一个「华语」。
// 库里压根没有某一类（比如没有「欧美」目录）时不动它——那说明确实要新建。
func AlignRegionMap(root string, m map[string]string, def string) (map[string]string, string) {
	stdToDir := map[string]string{}
	if ents, err := os.ReadDir(root); err == nil {
		for _, e := range ents {
			if !e.IsDir() {
				continue
			}
			name := strings.TrimSpace(e.Name())
			if name == "" {
				continue
			}
			for std, aliases := range regionAliases {
				if _, done := stdToDir[std]; done {
					continue
				}
				for _, a := range aliases {
					if normArtistKey(name) == normArtistKey(a) {
						stdToDir[std] = name
						break
					}
				}
			}
		}
	}
	if len(stdToDir) == 0 {
		return m, def
	}
	jpDir, jpOK := stdToDir["日本"]
	krDir, krOK := stdToDir["韩国"]
	out := make(map[string]string, len(m))
	for k, v := range m {
		// 日韩分开建目录时按国家码选目录：JP 只认「日本」，KR/KP 只认
		// 「韩国」，两边都存在时也不会串。
		if v == "日韩" {
			switch strings.ToUpper(strings.TrimSpace(k)) {
			case "JP":
				if jpOK {
					out[k] = jpDir
					continue
				}
			case "KR", "KP":
				if krOK {
					out[k] = krDir
					continue
				}
			}
		}
		if d, ok := stdToDir[v]; ok {
			out[k] = d
		} else {
			out[k] = v
		}
	}
	if def != "" {
		if d, ok := stdToDir[def]; ok {
			def = d
		}
	} else if d, ok := stdToDir["欧美"]; ok {
		// 三类库里「其余都是欧美」，指定兜底才算真的分得进去。
		def = d
	}
	return out, def
}

// RegionStamp 是给前端看的「识别于」时间。
func RegionStamp() int64 { return time.Now().Unix() }

// ---- 地区层下面的「性别 / 组合」细分 ----
//
// 库结构常见两种：平的三层（华语 / 周杰伦 / 专辑）和细的四层
// （华语 / 男歌手 / 周杰伦 / 专辑）。这里只解决「库里没有的新艺人」该落到哪，
// 库里已有的目录一律以库里为准——用户挪过、改过的目录不该被规则拉回来。

// RegionSplit 是细分层的三个目录名；留空表示该档不分（例如只分男女、不单列组合）。
type RegionSplit struct {
	Male   string
	Female string
	Group  string
}

// 细分层的三种用法：自动跟库、一直细分、关掉。
const (
	SplitAuto = "auto"
	SplitOn   = "on"
	SplitOff  = "off"
)

// RegionSplitFromConfig 读细分配置，缺省用「男歌手 / 女歌手 / 组合」。
//
// 默认 auto：跟着库里现有结构走——库是平三层（华语/周杰伦/专辑）时新艺人也平，
// 库里已经有「华语/女歌手/蔡依林/专辑」这种四层时新艺人才细分成四层。
// 强制细分 / 强制关掉各是一个显式选择。
func RegionSplitFromConfig(cfg core.Obj) (RegionSplit, string) {
	org, _ := cfg["organize"].(core.Obj)
	reg, _ := org["regions"].(core.Obj)
	split, _ := reg["split"].(core.Obj)
	mode := SplitAuto
	if m, ok := split["mode"].(string); ok {
		switch strings.ToLower(strings.TrimSpace(m)) {
		case SplitOn:
			mode = SplitOn
		case SplitOff:
			mode = SplitOff
		}
	} else if b, ok := split["enabled"].(bool); ok {
		// 老配置只有 enabled：真用细分过的库才保留「强制开」，
		// 默认值 true 不代表用户想细分，按 auto 处理更稳。
		if !b {
			mode = SplitOff
		} else if _, explicit := split["male"]; explicit {
			mode = SplitOn
		}
	}
	name := func(k, def string) string {
		if v := strings.TrimSpace(core.Str(split[k])); v != "" {
			return v
		}
		return def
	}
	sp := RegionSplit{
		Male:   name("male", "男歌手"),
		Female: name("female", "女歌手"),
		Group:  name("group", "组合"),
	}
	if sp.Male == "" && sp.Female == "" && sp.Group == "" {
		mode = SplitOff
	}
	return sp, mode
}

// SplitShape 记录某个分类目录下「已有专辑」的层数分布。
type SplitShape struct {
	Flat int // 分类/艺人/专辑
	Deep int // 分类/…/艺人/专辑（艺人上面还有一层）
}

// DetectSplitShape 统计库里每个分类实际用了几层。
//
// 判断和 scanArtistRegionsFrom 一致：直接放音频的目录是专辑，父是艺人，
// 艺人之上直到分类层之间的层就是「细分层」。不认名字、只数层数，
// 所以库里叫「男声 / 女声 / 乐队」也照样认得出来。
func DetectSplitShape(root string, rules []CategoryRule, albumDirs []string) map[string]SplitShape {
	out := map[string]SplitShape{}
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
		if _, isCat := catOf[normDirName(filepath.Base(artistDir))]; isCat || artistDir == root {
			artistDir = albumDir
		}
		// 往上找分类层，同时数中间隔了几层。
		catName, middle := "", 0
		p := filepath.Dir(artistDir)
		for withinRoot(p, root) || p == root {
			if c, ok := catOf[normDirName(filepath.Base(p))]; ok {
				catName = c
				break
			}
			middle++
			if p == root {
				break
			}
			p = filepath.Dir(p)
		}
		if catName == "" {
			continue
		}
		sh := out[catName]
		if middle > 0 {
			sh.Deep++
		} else {
			sh.Flat++
		}
		out[catName] = sh
	}
	return out
}

// SplitWanted 决定某个分类要不要落细分层。
//
// auto 下只在「库里多数已有专辑已经细分」时才细分：一半以上的专辑是四层，
// 说明这个分类本来就那么组织。库里一条细分痕迹都没有（全新库、平三层库）
// 就保持平——不会因为默认值悄悄多造一层目录。
func SplitWanted(mode string, sp RegionSplit, cat string, shape map[string]SplitShape) bool {
	if mode == SplitOff || cat == "" {
		return false
	}
	if sp.Male == "" && sp.Female == "" && sp.Group == "" {
		return false
	}
	if mode == SplitOn {
		return true
	}
	sh := shape[cat]
	return sh.Deep > 0 && sh.Deep >= sh.Flat
}

// SubDirForEntry 按 type/gender 选细分目录名。
//
// Group 优先：乐团/组合没有性别意义，MusicBrainz 也不会给 Group 填 gender。
// 性别只认 male / female；non-binary / agender / 空值一律不细分——
// 宁可少一层目录，也不要凭猜测造出一个不存在的档。
func SubDirForEntry(e RegionEntry, sp RegionSplit) string {
	if strings.EqualFold(strings.TrimSpace(e.Type), "Group") {
		return sp.Group
	}
	switch strings.ToLower(strings.TrimSpace(e.Gender)) {
	case "male":
		return sp.Male
	case "female":
		return sp.Female
	}
	return ""
}

// JoinCategory 把地区层和细分层拼成「华语/女歌手」。
// 渲染模板时值里的 / 会被拆成两层目录，所以用户模板不用改。
func JoinCategory(cat, sub string) string {
	cat = strings.TrimSpace(cat)
	if cat == "" {
		return ""
	}
	if sub = strings.TrimSpace(sub); sub == "" {
		return cat
	}
	return cat + "/" + sub
}

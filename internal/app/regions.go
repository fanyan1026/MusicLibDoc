package app

// 歌手地区用例：地区分配表读取、手工归类和缓存忘记。
// 识别任务本身由 jobs 调度，这里只负责缓存/配置和视图口径。

import (
	"sort"
	"strings"
	"unicode"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/seed"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

type RegionCatView struct {
	Dir  string `json:"dir"`
	Name string `json:"name"`
}

// RegionRow 是地区分配表的一行，保持旧 JSON 字段。
type RegionRow struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	Code     string `json:"code"`
	Area     string `json:"area"`
	Gender   string `json:"gender"`
	Type     string `json:"type"`
	At       int64  `json:"at"`
	Category string `json:"category"`
	Base     string `json:"base"`
	Manual   bool   `json:"manual"`
	Source   string `json:"source"`
	Fallback bool   `json:"fallback"`
}

type RegionList struct {
	Enabled     bool              `json:"enabled"`
	Total       int               `json:"total"`
	Unmapped    int               `json:"unmapped"`
	Builtin     int               `json:"builtin"`
	Online      int               `json:"online"`
	OnlineMiss  int               `json:"onlineMiss"`
	BuiltinMiss int               `json:"builtinMiss"`
	Manual      int               `json:"manual"`
	Fallback    int               `json:"fallback"`
	Cats        []RegionCatView   `json:"cats"`
	Shown       int               `json:"shown"`
	Truncated   bool              `json:"truncated"`
	Default     string            `json:"default"`
	Map         map[string]string `json:"map"`
	Items       []RegionRow       `json:"items"`
}

// RegionFailure 是用例失败的结构化结果，HTTP 只做状态码/错误码映射。
type RegionFailure struct {
	Status  int
	Code    string
	Message string
	Params  model.NoteParams
}

type RegionManualCommand struct {
	Artist   string
	Category string
}

type ForgetRegionCommand struct {
	Artist string
}

type ForgetRegionOutcome struct {
	Left int
}

// regionView 是地区页要展示的全部口径：映射、兜底、细分配置与手工归类。
type regionView struct {
	enabled bool
	def     string
	m       map[string]string
	sp      organize.RegionSplit
	mode    string
	shape   map[string]organize.SplitShape
	manual  map[string]string
	dirs    map[string]string
	choices []RegionCatView
}

// Regions 返回地区缓存与映射统计。
func (s *ConfigService) Regions() RegionList {
	cache := organize.LoadRegionCache()
	v := newRegionView(organize.ConfigFromSnapshot(store.LoadConfigSnapshot()))
	keys := make([]string, 0, len(cache))
	for k := range cache {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	list, st := v.rows(cache, keys)
	relevant := len(list)
	truncated := false
	if len(list) > 500 {
		list = list[:500]
		truncated = true
	}
	return RegionList{
		Enabled: v.enabled, Total: relevant, Unmapped: st.unmapped,
		Builtin: st.builtin, Online: st.online, OnlineMiss: st.onlineMiss,
		BuiltinMiss: st.builtinMiss, Manual: st.manual, Fallback: st.fallback, Cats: v.choices,
		Shown: len(list), Truncated: truncated,
		Default: v.def, Map: v.m, Items: list,
	}
}

func newRegionView(orgCfg organize.Config) *regionView {
	v := &regionView{}
	rc := orgCfg.Regions
	v.m, v.def, v.enabled = rc.CountryMap, rc.Default, rc.Enabled
	// 和整理时同一套兜底：识别不出国家码的会进「其它」。
	if strings.TrimSpace(v.def) == "" {
		v.def = rc.ImplicitOtherFallback()
	}
	root := orgCfg.Root
	// 展示的必须和整理时用的是同一套映射：库里叫「中文歌手」就显示中文歌手，
	// 否则页面上写着「未映射」, got 入库时又分得进去，对不上。
	if root != "" {
		v.m, v.def = organize.AlignRegionMap(root, v.m, v.def)
	}
	// 页面展示的分类必须带上细分层（华语/女歌手），否则「显示被分到华语、
	// 实际落成华语/女歌手」两边对不上。细分关掉时 sp 为空，展示退回地区层。
	v.sp, v.mode = rc.Split, rc.SplitMode
	v.shape = organize.DetectSplitShape(root, rc.Categories,
		organize.LibraryAlbumDirs())
	// 手工归类与整理时同样先换成库里的目录名，页面显示才不会和实际落位对不上。
	v.manual = rc.Manual
	v.dirs = rc.Dirs
	// 下拉里给人看的标签：目录名 + 类别名（华语（1）），值仍然是库里真实目录名，
	// 这样手工归类写进去的就是能直接落位的名字。
	v.choices = make([]RegionCatView, 0, len(v.dirs)+1)
	hasDef := false
	for cat, d := range v.dirs {
		if d = strings.TrimSpace(d); d != "" {
			v.choices = append(v.choices, RegionCatView{Dir: d, Name: cat})
			if cat == v.def || d == v.def {
				hasDef = true
			}
		}
	}
	// 兜底类别（如「其它」）如果没出现在目录映射里，也放进下拉，避免表格显示
	// 某个兜底类别但手工指定里找不到它。
	if v.def != "" && !hasDef {
		v.choices = append(v.choices, RegionCatView{Dir: v.def, Name: v.def})
	}
	sort.Slice(v.choices, func(i, j int) bool { return v.choices[i].Name < v.choices[j].Name })
	return v
}

// regionStats 是地区分配表的统计口径。
type regionStats struct {
	unmapped    int
	builtin     int
	online      int
	onlineMiss  int
	builtinMiss int
	manual      int
	fallback    int
}

// rows 逐条组装展示行，同时统计未映射、内置清单与来源分布。
func (v *regionView) rows(cache map[string]seed.RegionEntry, keys []string) ([]RegionRow, regionStats) {
	list := make([]RegionRow, 0, len(keys))
	var st regionStats
	for _, k := range keys {
		manCat := ""
		if mc, ok := v.manual[k]; ok {
			manCat = mc
		}
		e := cache[k]
		// 内置清单条目只用来「离线兜底定类」，不参与人工纠错：它们会自己落对，
		// 库里也未必有这个人，全列出来只会淹没真正需要处理的行。
		if e.Source == "local" && manCat == "" {
			st.builtin++
			continue
		}
		name := strings.TrimSpace(e.Name)
		if name == "" {
			name = k
		}
		base, cat, catOK := v.category(name, e, manCat)
		if !catOK {
			st.unmapped++
		}
		manual := v.manual[k] != ""
		// 兜底：没有国家码、也没手工指定，最终落到默认兜底类别（如「群星」），
		// 不能算作「已识别地区」。
		fallback := !manual && strings.TrimSpace(e.Code) == "" && base != "" && base == v.def
		if fallback {
			st.fallback++
		}
		switch {
		case manual:
			st.manual++
		case e.Source == organize.RegionSourceOnlineMiss:
			st.builtinMiss++
		case e.Source == "musicbrainz" && strings.TrimSpace(e.Code) != "":
			st.online++
		case e.Source == "musicbrainz":
			st.onlineMiss++
		}
		list = append(list, RegionRow{
			Key: k, Name: name, Code: e.Code, Area: e.Area,
			Gender: e.Gender, Type: e.Type,
			At: e.At, Category: cat, Base: base,
			Manual: manual, Source: e.Source, Fallback: fallback,
		})
	}
	return list, st
}

// category 算这一行的类别与展示名：返回 base 与展示用 category，catOK=false
// 表示没归进任何类别。
func (v *regionView) category(name string, e seed.RegionEntry, manCat string) (string, string, bool) {
	base := manCat
	if base == "" {
		// 字形判据是给展示名用的：东南亚歌手常是「巫启贤|MY|Eric Moo」，
		// 用归一化 key 判会丢掉汉字，落到「其它」。这里和落位侧保持一致。
		base = organize.CategoryForArtistRegion(name, e.Code, v.m, v.def)
	}
	if base == "" {
		return "", "", false
	}
	cat := base
	if organize.SplitWanted(v.mode, v.sp, cat, v.shape) {
		cat = organize.JoinCategory(cat, organize.SubDirForEntry(e, v.sp))
	}
	// 展示用「类别名（库里文件夹）」：库里叫 1/2/3/4 时，只看类别名不知道落哪。
	if dir := strings.TrimSpace(v.dirs[base]); dir != "" && dir != base {
		cat = cat + "（" + dir + "）"
	}
	return base, cat, true
}

// parseRegionManual 校验手工归类请求并返回归一化键。
// 艺人名只作为配置里的 map 键保存，不参与拼路径；名字里的「/」「&」等
// 是合作歌手的常见写法（如 Edward Maya/Violet Light），不能当非法字符拒绝。
func parseRegionManual(cmd RegionManualCommand) (artist, cat, key string, fail *RegionFailure) {
	artist = strings.TrimSpace(cmd.Artist)
	cat = strings.TrimSpace(cmd.Category)
	if artist == "" || len([]rune(artist)) > 120 || strings.ContainsAny(artist, "\r\n\t") {
		return "", "", "", &RegionFailure{Status: 400, Code: "region_artist_invalid", Message: "艺人名为空、含控制字符或超过 120 字"}
	}
	if len([]rune(cat)) > 40 || strings.ContainsAny(cat, `/\`) ||
		cat == "." || cat == ".." || strings.IndexFunc(cat, unicode.IsControl) >= 0 {
		return "", "", "", &RegionFailure{Status: 400, Code: "region_category_invalid", Message: "类别名不能带斜杠或控制字符，也不能是 . / ..，且不要超过 40 字", Params: model.NoteParams{"max": 40}}
	}
	key = organize.NormArtistKey(artist)
	// NormArtistKey 会删掉空格和部分符号（例如 "---" 归一成空串）；
	// 这类名字既没法稳定写回 manual map，也会让后续归一化碰撞，直接拒绝。
	if key == "" {
		return "", "", "", &RegionFailure{Status: 400, Code: "region_artist_invalid", Message: "艺人名无效：归一化后为空"}
	}
	return artist, cat, key, nil
}

// SetRegionManual 手工把某位艺人归到某个类别（或清空恢复自动判定）。
func (s *ConfigService) SetRegionManual(cmd RegionManualCommand) *RegionFailure {
	artist, cat, key, fail := parseRegionManual(cmd)
	if fail != nil {
		return fail
	}
	err := store.UpdateConfig(func(cfg map[string]any) error {
		org, _ := cfg["organize"].(map[string]any)
		if org == nil {
			org = map[string]any{}
		}
		reg, _ := org["regions"].(map[string]any)
		if reg == nil {
			reg = map[string]any{}
		}
		man, _ := reg["manual"].(map[string]any)
		if man == nil {
			man = map[string]any{}
		}
		// 先按归一化后的名字清一遍，避免「周杰伦 / 周杰倫」两条互相打架。
		for k := range man {
			if organize.NormArtistKey(core.Str(k)) == key {
				delete(man, k)
			}
		}
		if cat != "" {
			man[artist] = cat
		}
		reg["manual"] = man
		org["regions"] = reg
		cfg["organize"] = org
		return nil
	})
	if err != nil {
		return &RegionFailure{Status: 500, Code: "regions_save_failed", Message: "保存失败：" + err.Error(),
			Params: model.NoteParams{"detail": err.Error()}}
	}
	return nil
}

// ForgetRegion 删掉缓存里的一条，下次识别会重新查。
func (s *ConfigService) ForgetRegion(cmd ForgetRegionCommand) (ForgetRegionOutcome, *RegionFailure) {
	key := organize.NormArtistKey(cmd.Artist)
	if key == "" {
		return ForgetRegionOutcome{}, &RegionFailure{Status: 400, Code: "region_artist_missing", Message: "缺少艺人名"}
	}
	cache := organize.LoadRegionCache()
	if _, ok := cache[key]; !ok {
		artist := strings.TrimSpace(cmd.Artist)
		return ForgetRegionOutcome{}, &RegionFailure{Status: 404, Code: "region_artist_not_cached",
			Message: "缓存里没有这位艺人：" + artist, Params: model.NoteParams{"artist": artist}}
	}
	// 在锁内删，避免识别任务结束时用旧快照把刚删掉的条目写回来。
	left, err := organize.UpdateRegionCache(func(cur map[string]seed.RegionEntry) {
		delete(cur, key)
	})
	if err != nil {
		return ForgetRegionOutcome{}, &RegionFailure{Status: 500, Code: "regions_save_failed", Message: "保存失败：" + err.Error(),
			Params: model.NoteParams{"detail": err.Error()}}
	}
	// 本地清单里的艺人不在磁盘缓存里，删缓存不会让它消失：记进 regions.skip，
	// 下次读缓存就不再回补这一条。联网重查未命中后保留内置的条目同样源自
	// 本地清单，忘记它也必须写入 skip，否则内置兜底会重新冒出来。
	if entry, ok := cache[key]; ok && (entry.Source == "local" || entry.Source == organize.RegionSourceOnlineMiss) {
		if err := recordRegionSkip(key); err != nil {
			return ForgetRegionOutcome{}, &RegionFailure{Status: 500, Code: "regions_save_failed", Message: "保存失败：" + err.Error(),
				Params: model.NoteParams{"detail": err.Error()}}
		}
	}
	return ForgetRegionOutcome{Left: left}, nil
}

// recordRegionSkip 把「忘记」的本地/联网未命中条目记进 regions.skip，
// 防止下次读缓存时由内置清单重新回补。
func recordRegionSkip(key string) error {
	return store.UpdateConfig(func(cfg map[string]any) error {
		org, _ := cfg["organize"].(map[string]any)
		if org == nil {
			org = map[string]any{}
		}
		reg, _ := org["regions"].(map[string]any)
		if reg == nil {
			reg = map[string]any{}
		}
		list := core.ParseStringList(reg["skip"])
		for _, s := range list {
			if organize.NormArtistKey(s) == key {
				return nil
			}
		}
		out := make([]interface{}, 0, len(list)+1)
		for _, s := range list {
			out = append(out, s)
		}
		reg["skip"] = append(out, key)
		org["regions"] = reg
		cfg["organize"] = org
		return nil
	})
}

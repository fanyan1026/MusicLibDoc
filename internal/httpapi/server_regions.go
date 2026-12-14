package httpapi

// 歌手地区：识别任务 + 缓存查看。
//
// 识别只在用户点按钮时跑，不自动联网。缓存里的结果只决定「新艺人」落到
// 哪个分类目录，库里已有的分类目录永远优先。

import (
	"net/http"
	"os"
	"sort"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// handleRegionCheck 启动歌手地区识别任务。
func handleRegionCheck(w http.ResponseWriter, r *http.Request) {
	if !RequireWrite(w, r) {
		return
	}
	job := jobs.StartRegionCheck()
	if job == nil {
		WriteErrC(w, 409, "region_check_busy", "识别任务已在运行，等它跑完再点", nil)
		return
	}
	WriteJSON(w, 200, core.Obj{"ok": true, "job": job.Snapshot()})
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
	choices []regionCat
}

type regionCat struct{ dir, name string }

// handleRegions 返回地区缓存与映射统计。
//
// 返回的是「识别到了什么」和「会落到哪个目录」，方便用户核对：
// 识别错的一条，直接改 data/artist_region.json 里的 code 即可。
func handleRegions(w http.ResponseWriter, r *http.Request) {
	cache := organize.LoadRegionCache()
	v := newRegionView(store.LoadConfig())
	keys := make([]string, 0, len(cache))
	for k := range cache {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	list, unmapped, builtin := v.rows(cache, keys)
	relevant := len(list)
	truncated := false
	if len(list) > 500 {
		list = list[:500]
		truncated = true
	}
	cats := make([]core.Obj, 0, len(v.choices))
	for _, c := range v.choices {
		cats = append(cats, core.Obj{"dir": c.dir, "name": c.name})
	}
	WriteJSON(w, 200, core.Obj{
		"enabled": v.enabled, "total": relevant, "unmapped": unmapped,
		"builtin": builtin, "cats": cats,
		"shown": len(list), "truncated": truncated,
		"default": v.def, "map": v.m, "items": list,
	})
}

func newRegionView(cfg core.Obj) *regionView {
	v := &regionView{}
	v.m, v.def, v.enabled = organize.RegionMapFromConfig(cfg)
	// 和整理时同一套兜底：识别不出国家码的会进「其它」。
	if strings.TrimSpace(v.def) == "" {
		v.def = organize.ImplicitOtherFallback(cfg)
	}
	root := ""
	if org, ok := cfg["organize"].(core.Obj); ok {
		root = strings.TrimSpace(core.Str(org["root"]))
	}
	// 展示的必须和整理时用的是同一套映射：库里叫「中文歌手」就显示中文歌手，
	// 否则页面上写着「未映射」, got 入库时又分得进去，对不上。
	if root != "" {
		v.m, v.def = organize.AlignRegionMap(root, v.m, v.def)
	}
	// 页面展示的分类必须带上细分层（华语/女歌手），否则「显示被分到华语、
	// 实际落成华语/女歌手」两边对不上。细分关掉时 sp 为空，展示退回地区层。
	v.sp, v.mode = organize.RegionSplitFromConfig(cfg)
	v.shape = organize.DetectSplitShape(root, organize.CategoryRulesFromConfig(cfg),
		organize.LibraryAlbumDirs())
	// 手工归类与整理时同样先换成库里的目录名，页面显示才不会和实际落位对不上。
	v.manual = organize.ManualRegionsFromConfig(cfg)
	v.dirs = organize.CategoryDirsFromConfig(cfg)
	// 下拉里给人看的标签：目录名 + 类别名（华语（1）），值仍然是库里真实目录名，
	// 这样手工归类写进去的就是能直接落位的名字。
	v.choices = make([]regionCat, 0, len(v.dirs))
	for cat, d := range v.dirs {
		if d = strings.TrimSpace(d); d != "" {
			v.choices = append(v.choices, regionCat{dir: d, name: cat})
		}
	}
	sort.Slice(v.choices, func(i, j int) bool { return v.choices[i].name < v.choices[j].name })
	return v
}

// rows 逐条组装展示行，同时统计未映射与内置清单条目。
func (v *regionView) rows(cache map[string]organize.RegionEntry, keys []string) ([]core.Obj, int, int) {
	list := make([]core.Obj, 0, len(keys))
	unmapped, builtin := 0, 0
	for _, k := range keys {
		manCat := ""
		if mc, ok := v.manual[k]; ok {
			manCat = mc
		}
		e := cache[k]
		// 内置清单条目只用来「命中即定类」，不参与人工纠错：它们会自己落对，
		// 库里也未必有这个人，全列出来只会淹没真正需要处理的行。
		if e.Source == "local" && manCat == "" {
			builtin++
			continue
		}
		name := strings.TrimSpace(e.Name)
		if name == "" {
			name = k
		}
		base, cat, catOK := v.category(name, e, manCat)
		if !catOK {
			unmapped++
		}
		list = append(list, core.Obj{
			"key": k, "name": name, "code": e.Code, "area": e.Area,
			"gender": e.Gender, "type": e.Type,
			"at": e.At, "category": cat, "base": base,
			"manual": v.manual[k] != "",
		})
	}
	return list, unmapped, builtin
}

// category 算这一行的类别与展示名：返回 base 与展示用 category，catOK=false
// 表示没归进任何类别。
func (v *regionView) category(name string, e organize.RegionEntry, manCat string) (string, string, bool) {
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

// handleRegionManual 手工把某位艺人归到某个类别（或清空恢复自动判定）。
//
// 识别结果只写缓存，这里写的是配置里的 regions.manual：用户在「地区分配表」
// 里对某一行改了归类，就固定按他写的来，不再被下次识别覆盖。
func handleRegionManual(w http.ResponseWriter, r *http.Request) {
	if !RequireWrite(w, r) {
		return
	}
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	artist := strings.TrimSpace(core.Str(body["artist"]))
	cat := strings.TrimSpace(core.Str(body["category"]))
	if artist == "" || len([]rune(artist)) > 80 || strings.ContainsAny(artist, `/\`) {
		WriteErrC(w, 400, "region_artist_invalid", "艺人名不合法", nil)
		return
	}
	if len([]rune(cat)) > 40 || strings.ContainsAny(cat, `/\`) {
		WriteErrC(w, 400, "region_category_invalid", "类别名不能带斜杠，也不要超过 40 字", core.Obj{"max": 40})
		return
	}
	key := organize.NormArtistKey(artist)
	err := store.UpdateConfig(func(cfg core.Obj) error {
		org, _ := cfg["organize"].(core.Obj)
		if org == nil {
			org = core.Obj{}
		}
		reg, _ := org["regions"].(core.Obj)
		if reg == nil {
			reg = core.Obj{}
		}
		man, _ := reg["manual"].(core.Obj)
		if man == nil {
			man = core.Obj{}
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
		WriteErrC(w, 500, "regions_save_failed", "保存失败："+err.Error(), core.Obj{"detail": err.Error()})
		return
	}
	WriteJSON(w, 200, core.Obj{"ok": true})
}

// handleRegionForget 删掉缓存里的一条，下次识别会重新查。
func handleRegionForget(w http.ResponseWriter, r *http.Request) {
	if !RequireWrite(w, r) {
		return
	}
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	key := organize.NormArtistKey(core.Str(body["artist"]))
	if key == "" {
		WriteErrC(w, 400, "region_artist_missing", "缺少艺人名", nil)
		return
	}
	cache := organize.LoadRegionCache()
	if _, ok := cache[key]; !ok {
		WriteErrC(w, 404, "region_artist_not_cached", "缓存里没有这位艺人："+strings.TrimSpace(core.Str(body["artist"])), core.Obj{"artist": strings.TrimSpace(core.Str(body["artist"]))})
		return
	}
	// 在锁内删，避免识别任务结束时用旧快照把刚删掉的条目写回来。
	left, err := organize.UpdateRegionCache(func(cur map[string]organize.RegionEntry) {
		delete(cur, key)
	})
	if err != nil {
		WriteErrC(w, 500, "regions_save_failed", "保存失败："+err.Error(), core.Obj{"detail": err.Error()})
		return
	}
	// 本地清单里的艺人不在磁盘缓存里，删缓存不会让它消失：记进 regions.skip，
	// 下次读缓存就不再回补这一条。用户手工再归类时 manual 优先级更高，不受影响。
	if entry, ok := cache[key]; ok && entry.Source == "local" {
		if err := store.UpdateConfig(func(cfg core.Obj) error {
			org, _ := cfg["organize"].(core.Obj)
			if org == nil {
				org = core.Obj{}
			}
			reg, _ := org["regions"].(core.Obj)
			if reg == nil {
				reg = core.Obj{}
			}
			list := core.ParseStringList(reg["skip"])
			has := false
			for _, s := range list {
				if organize.NormArtistKey(s) == key {
					has = true
					break
				}
			}
			if !has {
				out := make([]interface{}, 0, len(list)+1)
				for _, s := range list {
					out = append(out, s)
				}
				out = append(out, key)
				reg["skip"] = out
			}
			org["regions"] = reg
			cfg["organize"] = org
			return nil
		}); err != nil {
			WriteErrC(w, 500, "regions_save_failed", "保存失败："+err.Error(), core.Obj{"detail": err.Error()})
			return
		}
	}
	WriteJSON(w, 200, core.Obj{"ok": true, "left": left})
}

// handleLibraryTopDirs 列出库根下的第一层文件夹名。
//
// 用户库里那层可能叫「中文」「1」「A」这种完全看不出地区的名字，
// 光靠猜猜不出来。设置里的「地区类别表」拿这张表当候选，由用户指定
// 「哪个文件夹代表华语」，而不是让程序去猜。
func handleLibraryTopDirs(w http.ResponseWriter, r *http.Request) {
	cfg := store.LoadConfig()
	roots := make([]string, 0, 4)
	if org, ok := cfg["organize"].(core.Obj); ok {
		if root := strings.TrimSpace(core.Str(org["root"])); root != "" {
			roots = append(roots, root)
		}
	}
	for _, d := range core.ParseStringList(cfg["music_dirs"]) {
		if d = strings.TrimSpace(d); d != "" {
			roots = append(roots, d)
		}
	}
	excl := map[string]bool{}
	for _, x := range core.ParseStringList(cfg["exclude_dirs"]) {
		excl[strings.TrimSpace(x)] = true
	}
	names := []string{}
	seen := map[string]bool{}
	used := []string{}
	for _, root := range roots {
		ents, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		used = append(used, root)
		for _, e := range ents {
			if !e.IsDir() {
				continue
			}
			name := e.Name()
			if name == "" || strings.HasPrefix(name, ".") || excl[name] {
				continue
			}
			if seen[name] {
				continue
			}
			seen[name] = true
			names = append(names, name)
			if len(names) >= 500 {
				break
			}
		}
	}
	sort.Strings(names)
	WriteJSON(w, 200, core.Obj{"names": names, "roots": used})
}

// registerRegionRoutes routes: 歌手地区标记与别名建议。
func registerRegionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/artist-aliases/suggest", RequireAuth(handleArtistAliasSuggest))
	mux.HandleFunc("/api/artist-regions", RequireAuth(handleRegions))
	mux.HandleFunc("/api/artist-regions/check", RequireAuth(handleRegionCheck))
	mux.HandleFunc("/api/artist-regions/forget", RequireAuth(handleRegionForget))
	mux.HandleFunc("/api/artist-regions/manual", RequireAuth(handleRegionManual))
}

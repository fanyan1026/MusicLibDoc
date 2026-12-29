package httpapi

// 歌手地区：识别任务 + 缓存查看。
//
// 识别只在用户点按钮时跑，不自动联网。缓存里的结果只决定「新艺人」落到
// 哪个分类目录，库里已有的分类目录永远优先。

import (
	"net/http"
	"sort"
	"strings"
	"unicode"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/seed"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

type regionCheckResponse struct {
	OK  bool              `json:"ok"`
	Job model.JobSnapshot `json:"job"`
}

type regionForgetResponse struct {
	OK   bool `json:"ok"`
	Left int  `json:"left"`
}

type libraryTopDirsResponse struct {
	Names []string `json:"names"`
	Roots []string `json:"roots"`
}

// regionCheck 启动歌手地区识别任务。请求体 {"force":true} 时强制联网
// 重查内置清单和此前没查到的艺人。
func (s *Server) regionCheck(r *http.Request) (httpkit.Response, error) {
	if err := requireWriteError(r); err != nil {
		return httpkit.Response{}, err
	}
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	if err := boolFieldsError(body, "force"); err != nil {
		return httpkit.Response{}, err
	}
	force, _ := body["force"].(bool)
	job := s.manager().StartRegionCheckWithOptions(jobs.RegionOptions{Force: force})
	if job == nil {
		return httpkit.Response{}, httpkit.NewHandlerError(409, "region_check_busy", "识别任务已在运行，等它跑完再点", nil)
	}
	return httpkit.Response{Body: regionCheckResponse{OK: true, Job: job.Snapshot()}}, nil
}

type regionCatView struct {
	Dir  string `json:"dir"`
	Name string `json:"name"`
}

// regionRow 是地区分配表的一行，保持旧 JSON 字段。
type regionRow struct {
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

type regionListResponse struct {
	Enabled     bool              `json:"enabled"`
	Total       int               `json:"total"`
	Unmapped    int               `json:"unmapped"`
	Builtin     int               `json:"builtin"`
	Online      int               `json:"online"`
	OnlineMiss  int               `json:"onlineMiss"`
	BuiltinMiss int               `json:"builtinMiss"`
	Manual      int               `json:"manual"`
	Fallback    int               `json:"fallback"`
	Cats        []regionCatView   `json:"cats"`
	Shown       int               `json:"shown"`
	Truncated   bool              `json:"truncated"`
	Default     string            `json:"default"`
	Map         map[string]string `json:"map"`
	Items       []regionRow       `json:"items"`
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
	choices []regionCatView
}

// regions 返回地区缓存与映射统计。
//
// 返回的是「识别到了什么」和「会落到哪个目录」，方便用户核对：
// 识别错的一条，直接改 data/artist_region.json 里的 code 即可。
func (s *Server) regions(r *http.Request) (httpkit.Response, error) {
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
	return httpkit.Response{Body: regionListResponse{
		Enabled: v.enabled, Total: relevant, Unmapped: st.unmapped,
		Builtin: st.builtin, Online: st.online, OnlineMiss: st.onlineMiss,
		BuiltinMiss: st.builtinMiss, Manual: st.manual, Fallback: st.fallback, Cats: v.choices,
		Shown: len(list), Truncated: truncated,
		Default: v.def, Map: v.m, Items: list,
	}}, nil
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
	v.choices = make([]regionCatView, 0, len(v.dirs)+1)
	hasDef := false
	for cat, d := range v.dirs {
		if d = strings.TrimSpace(d); d != "" {
			v.choices = append(v.choices, regionCatView{Dir: d, Name: cat})
			if cat == v.def || d == v.def {
				hasDef = true
			}
		}
	}
	// 兜底类别（如「其它」）如果没出现在目录映射里，也放进下拉，避免表格显示
	// 某个兜底类别但手工指定里找不到它。
	if v.def != "" && !hasDef {
		v.choices = append(v.choices, regionCatView{Dir: v.def, Name: v.def})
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
func (v *regionView) rows(cache map[string]seed.RegionEntry, keys []string) ([]regionRow, regionStats) {
	list := make([]regionRow, 0, len(keys))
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
		list = append(list, regionRow{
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
func parseRegionManual(body RequestBody) (artist, cat, key, code, msg string) {
	artist = strings.TrimSpace(core.Str(body["artist"]))
	cat = strings.TrimSpace(core.Str(body["category"]))
	if artist == "" || len([]rune(artist)) > 120 || strings.ContainsAny(artist, "\r\n\t") {
		return "", "", "", "region_artist_invalid", "艺人名为空、含控制字符或超过 120 字"
	}
	if len([]rune(cat)) > 40 || strings.ContainsAny(cat, `/\`) ||
		cat == "." || cat == ".." || strings.IndexFunc(cat, unicode.IsControl) >= 0 {
		return "", "", "", "region_category_invalid", "类别名不能带斜杠或控制字符，也不能是 . / ..，且不要超过 40 字"
	}
	key = organize.NormArtistKey(artist)
	// NormArtistKey 会删掉空格和部分符号（例如 "---" 归一成空串）；
	// 这类名字既没法稳定写回 manual map，也会让后续归一化碰撞，直接拒绝。
	if key == "" {
		return "", "", "", "region_artist_invalid", "艺人名无效：归一化后为空"
	}
	return artist, cat, key, "", ""
}

// handleRegionManual 手工把某位艺人归到某个类别（或清空恢复自动判定）。
//
// 识别结果只写缓存，这里写的是配置里的 regions.manual：用户在「地区分配表」
// 里对某一行改了归类，就固定按他写的来，不再被下次识别覆盖。
func (s *Server) regionManual(r *http.Request) (httpkit.Response, error) {
	if err := requireWriteError(r); err != nil {
		return httpkit.Response{}, err
	}
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	artist, cat, key, code, msg := parseRegionManual(body)
	if code != "" {
		var params model.NoteParams
		if code == "region_category_invalid" {
			params = model.NoteParams{"max": 40}
		}
		return httpkit.Response{}, httpkit.NewHandlerError(400, code, msg, params)
	}
	err = store.UpdateConfig(func(cfg map[string]any) error {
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
		return httpkit.Response{}, httpkit.NewHandlerError(500, "regions_save_failed", "保存失败："+err.Error(),
			model.NoteParams{"detail": err.Error()})
	}
	return httpkit.Response{Body: okResponse{OK: true}}, nil
}

// regionForget 删掉缓存里的一条，下次识别会重新查。
func (s *Server) regionForget(r *http.Request) (httpkit.Response, error) {
	if err := requireWriteError(r); err != nil {
		return httpkit.Response{}, err
	}
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	key := organize.NormArtistKey(core.Str(body["artist"]))
	if key == "" {
		return httpkit.Response{}, httpkit.NewHandlerError(400, "region_artist_missing", "缺少艺人名", nil)
	}
	cache := organize.LoadRegionCache()
	if _, ok := cache[key]; !ok {
		artist := strings.TrimSpace(core.Str(body["artist"]))
		return httpkit.Response{}, httpkit.NewHandlerError(404, "region_artist_not_cached",
			"缓存里没有这位艺人："+artist, model.NoteParams{"artist": artist})
	}
	// 在锁内删，避免识别任务结束时用旧快照把刚删掉的条目写回来。
	left, err := organize.UpdateRegionCache(func(cur map[string]seed.RegionEntry) {
		delete(cur, key)
	})
	if err != nil {
		return httpkit.Response{}, httpkit.NewHandlerError(500, "regions_save_failed", "保存失败："+err.Error(),
			model.NoteParams{"detail": err.Error()})
	}
	// 本地清单里的艺人不在磁盘缓存里，删缓存不会让它消失：记进 regions.skip，
	// 下次读缓存就不再回补这一条。联网重查未命中后保留内置的条目同样源自
	// 本地清单，忘记它也必须写入 skip，否则内置兜底会重新冒出来。
	if entry, ok := cache[key]; ok && (entry.Source == "local" || entry.Source == organize.RegionSourceOnlineMiss) {
		if err := recordRegionSkip(key); err != nil {
			return httpkit.Response{}, httpkit.NewHandlerError(500, "regions_save_failed", "保存失败："+err.Error(),
				model.NoteParams{"detail": err.Error()})
		}
	}
	return httpkit.Response{Body: regionForgetResponse{OK: true, Left: left}}, nil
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

// libraryTopDirs 列出库根下的第一层文件夹名，候选由服务层算，这里只回写。
// 只读访客只拿文件夹名：roots 是音乐目录的 NAS 绝对路径，和 /api/config 里
// 刻意抹掉的 music_dirs 属于同一类信息，不能从这个口子漏出去。
func (s *Server) libraryTopDirs(r *http.Request) (httpkit.Response, error) {
	names, roots := s.App.TopDirs()
	if GatewayViewer(r) {
		roots = []string{}
	}
	return httpkit.Response{Body: libraryTopDirsResponse{Names: names, Roots: roots}}, nil
}

// registerRegionRoutes routes: 歌手地区标记与别名建议。
func (s *Server) registerRegionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/artist-aliases/suggest", RequireAuth(httpkit.Handle(s.artistAliasSuggest)))
	mux.HandleFunc("/api/artist-regions", RequireAuth(httpkit.Handle(s.regions)))
	mux.HandleFunc("/api/artist-regions/check", RequireAuth(httpkit.Handle(s.regionCheck)))
	mux.HandleFunc("/api/artist-regions/forget", RequireAuth(httpkit.Handle(s.regionForget)))
	mux.HandleFunc("/api/artist-regions/manual", RequireAuth(httpkit.Handle(s.regionManual)))
}

// artistAliasSuggest 处理歌手别名建议：联网查询慢，走后台任务，接口只回 job 快照。
func (s *Server) artistAliasSuggest(r *http.Request) (httpkit.Response, error) {
	if err := requireWriteError(r); err != nil {
		return httpkit.Response{}, err
	}
	// 联网别名查询最多跑 120 秒，同步接口会被飞牛网关判 504。
	// 改为后台任务：秒回 job 快照，结果通过 /api/job 的 summary 取回。
	j := s.manager().StartArtistAliases()
	if j == nil {
		return httpkit.Response{}, httpkit.NewHandlerError(429, "too_many_jobs", "别名查询排队过多，请稍后再试", nil)
	}
	return httpkit.Response{Body: j.Snapshot()}, nil
}

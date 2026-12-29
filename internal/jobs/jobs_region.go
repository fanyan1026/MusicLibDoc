package jobs

// 歌手地区识别：把曲库里还没有地区记录的艺人，批量查 MusicBrainz，
// 结果写进 data/artist_region.json。
//
// 只在用户点「识别歌手地区」时跑，不会在扫描或自动刮削过程中偷偷联网。
// 结果只影响「分类层」的落位（华语/欧美/日韩…），不参与路径、歌词与标签。

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobruntime"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/seed"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// regionSlot 防止重复点「识别」起两个联网任务；由任务持有命名 Lease，
// 取消/收尾按 token 释放，迟到释放不会清掉后来者刚获得的槽位。
var regionSlot = jobruntime.NewSlot("region")

// regionLookupTimeout 是单个艺人的 MusicBrainz 查询上限，避免一个慢请求
// 拖住整批地区识别。
const regionLookupTimeout = 20 * time.Second

// regionJobMax 单次任务最多查多少个艺人。一次全查几千个会把 MusicBrainz 拖垮，
// 也没必要——每次点按钮往下推进一批，剩下的下次继续。
const regionJobMax = 400

// RegionOptions 控制本轮地区识别是否强制联网重查。
type RegionOptions struct {
	// Force 为 true 时，对内置清单/此前查不到（无国家码）的艺人重新查 MusicBrainz；
	// 已经联网命中的条目仍跳过，避免每次重查同一批。
	Force bool
}

// regionRun 是一次歌手地区识别的执行状态：缓存增量、细分配置与库形状。
type regionRun struct {
	j       *Job
	cfg     map[string]any
	cache   map[string]seed.RegionEntry
	delta   map[string]seed.RegionEntry
	sp      organize.RegionSplit
	mode    string
	shape   map[string]organize.SplitShape
	regions organize.RegionConfig
	// names 是归一后 key → 展示用原名；manual 是用户手工固定的艺人。
	names  map[string]string
	manual map[string]string
	force  bool
	keys   []string
	root   string
	found  int
	missed int
	failed int
	// cachedTotal 是落盘后的缓存总数（含本次新增），汇总与文案都要用。
	cachedTotal int
	// remaining 是选中上限之外还剩多少待查艺人。
	remaining int
}

// StartRegionCheckWithOptions 启动歌手地区识别（可强制联网重查）。
// 返回 nil 表示已有同类任务在跑。HTTP 入口是 POST /api/artist-regions/check。
func (m *Manager) StartRegionCheckWithOptions(opts RegionOptions) *Job {
	lease, ok := regionSlot.TryAcquire("region")
	if !ok {
		return nil
	}
	title := "识别歌手地区"
	if opts.Force {
		title = "联网重查歌手地区"
	}
	j := m.newJobEx(title, "region", true, func(j *Job) {
		// 在任务暴露到任务表前绑定 lease，避免取消窗口里漏放槽位。
		j.addSlotLease(lease)
	})
	r := &regionRun{j: j, force: opts.Force}
	out := m.SubmitTask(j, r)
	if out == nil {
		// 提交失败（队列满）时按本次 token 幂等兜底释放，不会误清后来者。
		lease.Release()
	}
	return out
}

// Run 实现 jobruntime.Task：不提前释放槽位，正常结束由 finish 统一释放。
func (r *regionRun) Run(*Job) { r.execute() }

// execute 准备输入 → 选出待查艺人 → 逐个查询 → 落盘 → 汇总。
func (r *regionRun) execute() {
	cfg, doneCfg := jobConfig(r.j)
	defer doneCfg()
	r.cfg = cfg
	r.prepare()
	if !r.selectKeys() {
		return
	}
	r.j.SetTotal(len(r.keys))
	r.j.SetStage("查询", "逐个查 MusicBrainz（公共接口限速，约每秒一个）…")
	for i, key := range r.keys {
		if r.j.stopRequested() {
			break
		}
		r.lookupOne(i, key)
	}
	if !r.save() {
		return
	}
	r.summarize()
}

// prepare 读已有分类、地区缓存与细分配置，并从曲目里收集艺人名。
func (r *regionRun) prepare() {
	r.regions = organize.ConfigFromSnapshot(store.ConfigFromObj(r.cfg)).Regions
	// 细分层（华语/女歌手/…）要用到 MusicBrainz 的 gender/type；
	// 老缓存里只有国家码，这类记录在开启细分时重查一遍。
	r.sp, r.mode = r.regions.Split, r.regions.SplitMode
	r.root = organizeRootFromConfig(r.cfg)
	// 细分是否真的用于某个分类，取决于库里已有结构（auto 模式）。
	r.shape = organize.DetectSplitShape(r.root, r.regions.Categories,
		organize.LibraryAlbumDirs())
	r.cache = organize.LoadRegionCache()
	r.manual = r.regions.Manual
	// 只把本次查到的条目落盘，不用启动时的整份快照覆盖磁盘——否则任务运行
	// 期间用户点「忘记某位艺人」删掉的条目会在任务结束时静默复活。
	r.delta = map[string]seed.RegionEntry{}
	var tracks []model.Track
	store.DbRead(func(lib *model.Library) { tracks = lib.TrackList() })
	r.names = collectArtistNames(tracks)
}

// collectArtistNames 从曲目里收集「归一 key → 原名」，同名归一结果只留第一个。
func collectArtistNames(tracks []model.Track) map[string]string {
	names := map[string]string{}
	for _, t := range tracks {
		for _, field := range []string{t.Artist, t.AlbumArtist} {
			name := strings.TrimSpace(field)
			if name == "" {
				continue
			}
			key := organize.NormArtistKey(name)
			if key == "" {
				continue
			}
			if _, ok := names[key]; !ok {
				names[key] = name
			}
		}
	}
	return names
}

// selectKeys 挑出需要联网的艺人：库里已有分类目录的不查（用户自己分过的
// 比任何查询都准）；缓存命中且不缺 gender/type 的也跳过。返回 false 表示
// 没有待查艺人（已写完成结论）。
func (r *regionRun) selectKeys() bool {
	known := r.knownArtists()
	all := make([]string, 0, len(r.names))
	for k := range r.names {
		if known[k] || r.manual[k] != "" {
			continue
		}
		if e, cached := r.cache[k]; cached {
			needGender := r.mode != organize.SplitOff && e.Code != "" && e.Gender == "" && e.Type == ""
			if r.force {
				// 强制重查：内置清单（local）和联网没查到（无国家码/待补细分）的再查一次；
				// 已经联网命中的跳过，避免每次点击都重复查同一批。
				onlineHit := e.Source == "musicbrainz" && e.Code != "" && !needGender
				if onlineHit {
					continue
				}
			} else if !needGender {
				// 默认只查完全没有缓存的艺人，内置清单继续走离线兜底。
				continue
			}
		}
		all = append(all, k)
	}
	sort.Strings(all)
	r.remaining = 0
	if len(all) > regionJobMax {
		r.remaining = len(all) - regionJobMax
		all = all[:regionJobMax]
	}
	r.keys = all
	if len(all) > 0 {
		return true
	}
	r.j.SetTotal(0)
	if r.force {
		r.j.SetStage("完成", "没有需要联网重查的艺人：内置清单之外都已有联网结果")
	} else {
		r.j.SetStage("完成", "没有需要识别的艺人：库里已有分类或缓存里都有了")
	}
	r.j.SetSummary(model.NoteParams{"checked": 0, "found": 0, "notfound": 0, "failed": 0, "remaining": 0})
	r.j.SetStatus("done")
	return false
}

// knownArtists 返回库里已有分类目录的艺人 key。
func (r *regionRun) knownArtists() map[string]bool {
	known := map[string]bool{}
	if r.root == "" {
		return known
	}
	for k := range organize.ScanArtistRegions(r.root, r.regions.Categories) {
		known[k] = true
	}
	return known
}

// lookupOne 查一位艺人并把结果写进缓存增量；网络失败不写缓存，下次还能重试。
// 合作艺人（A & B / A feat. B）会先查整串，查不到再拆出主艺人逐个查。
func (r *regionRun) lookupOne(i int, key string) {
	name := r.names[key]
	r.j.Tick(i+1, name)
	// 继承任务上下文：取消任务时立刻中断在途请求，不必干等当前请求满 20 秒。
	ctx, cancel := context.WithTimeout(r.j.Context(), regionLookupTimeout)
	defer cancel()
	var info provider.MBArtistInfo
	matched := ""
	var lastErr error
	okCount := 0
	for _, cand := range artistLookupCandidates(name) {
		got, err := provider.MusicBrainzArtistInfoCtx(ctx, r.cfg, cand)
		if err != nil {
			lastErr = err
			if r.j.Context().Err() != nil {
				break
			}
			continue
		}
		okCount++
		if got.Country != "" {
			info, matched = got, cand
			break
		}
		// 整串查不到时继续试拆分后的主艺人；保留信息更全的一次结果。
		if info.Country == "" && info.Area == "" && info.Gender == "" && info.Type == "" {
			info = got
		}
	}
	if okCount == 0 && lastErr != nil {
		r.failed++
		if i < 5 {
			r.j.LogP("warn", name+"：查询失败 "+lastErr.Error(), "region_lookup_failed", model.NoteParams{"artist": name, "detail": lastErr.Error()})
		}
		return
	}
	if info.Country == "" {
		r.missed++
		// 查不到也记一笔，避免每次点按钮都重查同一批；note 里标明来源。
		// gender/type 也留着：有的艺人没有国家码，但性别/组合仍然可判。
		r.rememberMiss(key, name, info)
		return
	}
	r.found++
	r.remember(key, name, info, info.Country)
	detail := model.NoteParams{
		"artist": name, "country": info.Country, "area": info.Area,
		"type": info.Type, "gender": info.Gender,
	}
	logName := name
	if matched != "" && matched != name {
		detail["matched"] = matched
		logName = name + "（" + matched + "）"
	}
	r.j.LogP("info", logName+" → "+info.Country+" "+info.Area+" "+
		info.Type+" "+info.Gender, "region_matched", detail)
}

// rememberMiss 记录联网没查到国家码的结果。
//
// 强制重查碰到内置清单里的艺人时，联网没查到不代表内置数据就错了：
// 保留内置的国家码和分类，只把来源改成「联网未识别」，避免越查越退步；
// 同时落盘后下一轮不会重复挑中同一批人。
func (r *regionRun) rememberMiss(key, name string, info provider.MBArtistInfo) {
	if cur, ok := r.cache[key]; ok && cur.Source == "local" && cur.Code != "" {
		e := cur
		e.Name = name
		e.At = time.Now().Unix()
		e.Source = organize.RegionSourceOnlineMiss
		// 内置清单已有国家码，但联网返回的性别/组合信息仍应补全，不能丢弃。
		if info.Gender != "" {
			e.Gender = info.Gender
		}
		if info.Type != "" {
			e.Type = info.Type
		}
		r.cache[key] = e
		r.delta[key] = e
		return
	}
	r.remember(key, name, info, "")
}

var (
	// collabParenRe 去掉括号里的合作说明，如「Song (feat. Someone)」。
	collabParenRe = regexp.MustCompile(`(?i)[\(（\[【]\s*(?:feat\.?|ft\.?|featuring|with)\b[^\)）\]】]*[\)）\]】]`)
	// collabSplitRe 拆合作艺人：A & B / A feat. B / A/B / A、B / A×B。
	// 分隔符两侧的空格可有可无，兼容「Mark Ronson feat. Bruno Mars」、
	// 「Edward Maya/Violet Light」「乔浚丞&王宇佳Leto」这类常见写法。
	collabSplitRe = regexp.MustCompile(`(?i)\s*\b(?:featuring|featured|feat\.?|ft\.?|vs\.?)\s*|\s*[&、,，;；/×]\s*`)
)

// artistLookupCandidates 返回一次地区查询要尝试的艺人名：整串优先，其次拆出的
// 主艺人/合作艺人。这样「Avicii & Chris Martin」能通过「Avicii」查到国家码。
func artistLookupCandidates(name string) []string {
	raw := strings.TrimSpace(name)
	if raw == "" {
		return nil
	}
	out := make([]string, 0, 4)
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || len(out) >= 6 {
			return
		}
		k := strings.ToLower(s)
		if seen[k] {
			return
		}
		seen[k] = true
		out = append(out, s)
	}
	add(raw)
	cleaned := strings.TrimSpace(collabParenRe.ReplaceAllString(raw, " "))
	cleaned = strings.Join(strings.Fields(cleaned), " ")
	if cleaned != "" && cleaned != raw {
		add(cleaned)
	}
	for _, part := range collabSplitRe.Split(cleaned, -1) {
		add(part)
	}
	return out
}

// remember 写缓存与增量（两者同值：缓存供本轮判定命中，增量供落盘）。
func (r *regionRun) remember(key, name string, info provider.MBArtistInfo, code string) {
	e := seed.RegionEntry{
		Code: code, Area: info.Area, Gender: info.Gender, Type: info.Type, Name: name,
		At: time.Now().Unix(), Source: "musicbrainz",
	}
	r.cache[key] = e
	r.delta[key] = e
}

// save 只把本次增量落盘。失败时明确置为失败：结果没落盘却报「完成」会让
// 用户以为已经识别好了。返回 false 表示任务已置 error。
func (r *regionRun) save() bool {
	cached := len(r.cache)
	n, err := organize.MergeRegionCache(r.delta)
	if err == nil {
		r.cachedTotal = n
		return true
	}
	msg := "地区缓存保存失败：" + err.Error()
	r.j.LogP("error", msg, "region_cache_save_failed", model.NoteParams{"detail": err.Error()})
	r.j.SetStageC("失败", msg, "region_cache_save_failed", model.NoteParams{"detail": err.Error()})
	r.j.SetSummary(model.NoteParams{
		"error": msg, "checked": len(r.keys), "found": r.found,
		"notfound": r.missed, "failed": r.failed + 1, "cached": cached,
	})
	r.j.SetStatus("error")
	return false
}

// summarize 统计可映射到分类与可细分到性别/组合的艺人数，并写完成结论。
func (r *regionRun) summarize() {
	m, def := r.regions.CountryMap, r.regions.Default
	// 和整理时用同一套对齐后的映射，汇总里的「可映射」才和实际落位一致。
	if r.root != "" {
		m, def = organize.AlignRegionMap(r.root, m, def)
	}
	mapped, split := 0, 0
	for _, e := range r.cache {
		cat := organize.CategoryForCountry(e.Code, m, def)
		if cat == "" {
			continue
		}
		mapped++
		if organize.SplitWanted(r.mode, r.sp, cat, r.shape) && organize.SubDirForEntry(e, r.sp) != "" {
			split++
		}
	}
	n := len(r.keys)
	params := model.NoteParams{"n": n, "found": r.found, "notfound": r.missed, "failed": r.failed,
		"cached": r.cachedTotal, "mapped": mapped, "split": split, "remaining": r.remaining}
	r.j.SetSummary(model.NoteParams{
		"checked": n, "found": r.found, "notfound": r.missed,
		"failed": r.failed, "cached": r.cachedTotal, "mapped": mapped, "split": split,
		"remaining": r.remaining, "force": r.force,
	})
	r.j.SetStageC("完成", "识别 "+itoa(n)+" 位艺人：识别到 "+itoa(r.found)+
		" 位，查不到 "+itoa(r.missed)+" 位，失败 "+itoa(r.failed)+" 位；缓存Total "+
		itoa(r.cachedTotal)+" 位，可映射到分类 "+itoa(mapped)+" 位（其中能分到性别/组合 "+
		itoa(split)+" 位）", "region_done", params)
	r.j.SetStatus("done")
}

// organizeRootFromConfig 取整理目标根（复用配置，失败返回空串）。
func organizeRootFromConfig(cfg map[string]any) string {
	return organize.ConfigFromSnapshot(store.ConfigFromObj(cfg)).Root
}

func itoa(n int) string { return core.Str(n) }

package jobs

// 歌手地区识别：把曲库里还没有地区记录的艺人，批量查 MusicBrainz，
// 结果写进 data/artist_region.json。
//
// 只在用户点「识别歌手地区」时跑，不会在扫描或自动刮削过程中偷偷联网。
// 结果只影响「分类层」的落位（华语/欧美/日韩…），不参与路径、歌词与标签。

import (
	"context"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// regionJobRunning 防止重复点「识别」起两个联网任务。
var regionJobRunning atomic.Bool

// regionLookupTimeout 是单个艺人的 MusicBrainz 查询上限，避免一个慢请求
// 拖住整批地区识别。
const regionLookupTimeout = 20 * time.Second

// RegionJobMax 单次任务最多查多少个艺人。一次全查几千个会把 MusicBrainz 拖垮，
// 也没必要——每次点按钮往下推进一批，剩下的下次继续。
const RegionJobMax = 400

// StartRegionCheck 启动歌手地区识别。返回 nil 表示已有同类任务在跑。
func StartRegionCheck() *Job {
	if !regionJobRunning.CompareAndSwap(false, true) {
		return nil
	}
	j := NewJob("识别歌手地区", "region")
	j.HoldsRegionSlot.Store(true)
	out := Default.Submit(j, func(j *Job) {
		// 不在闭包里 defer 释放 regionJobRunning：正常结束由 finish 的
		// ReleaseQueuedSlots 统一释放（slotsReleased 保证只放一次）。在这里提前
		// 放掉，等收尾再放一次时，可能把新任务刚抢到的槽位清掉，导致两个识别任务并发。
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()

		// 库里已有分类目录的艺人不需要联网：那是用户自己分过的，比任何查询都准。
		known := map[string]bool{}
		if root := organizeRootFromConfig(cfg); root != "" {
			for k := range organize.ScanArtistRegions(root, organize.CategoryRulesFromConfig(cfg)) {
				known[k] = true
			}
		}
		cache := organize.LoadRegionCache()
		// 只把本次查到的条目落盘，不用启动时的整份快照覆盖磁盘——否则任务运行
		// 期间用户点「忘记某位艺人」删掉的条目会在任务结束时静默复活。
		delta := map[string]organize.RegionEntry{}
		// 细分层（华语/女歌手/…）要用到 MusicBrainz 的 gender/type；
		// 老缓存里只有国家码，这类记录在开启细分时重查一遍。
		sp, mode := organize.RegionSplitFromConfig(cfg)
		// 细分是否真的用于某个分类，取决于库里已有结构（auto 模式）。
		root := organizeRootFromConfig(cfg)
		shape := organize.DetectSplitShape(root, organize.CategoryRulesFromConfig(cfg),
			organize.LibraryAlbumDirs())

		var tracks store.Obj
		store.DbRead(func(db core.Obj) { tracks = store.DbTracks(db) })
		names := map[string]string{} // 归一后的 key → 展示用的原名
		for _, raw := range tracks {
			t, ok := raw.(core.Obj)
			if !ok {
				continue
			}
			for _, field := range []string{"artist", "album_artist"} {
				name := strings.TrimSpace(core.Str(t[field]))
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

		keys := make([]string, 0, len(names))
		for k := range names {
			if known[k] {
				continue
			}
			if e, cached := cache[k]; cached {
				// 有国家码但没性别/类型：开启细分时补查一次，其余直接跳过。
				needGender := mode != organize.SplitOff && e.Code != "" && e.Gender == "" && e.Type == ""
				if !needGender {
					continue
				}
			}
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if len(keys) > RegionJobMax {
			keys = keys[:RegionJobMax]
		}
		j.SetTotal(len(keys))
		if len(keys) == 0 {
			j.SetStage("完成", "没有需要识别的艺人：库里已有分类或缓存里都有了")
			j.SetSummary(core.Obj{"checked": 0, "found": 0, "notfound": 0, "failed": 0})
			j.SetStatus("done")
			return
		}
		j.SetStage("查询", "逐个查 MusicBrainz（公共接口限速，约每秒一个）…")

		found, notFound, failed := 0, 0, 0
		for i, key := range keys {
			if j.Cancelled() {
				break
			}
			name := names[key]
			j.Tick(i+1, name)
			// 继承任务上下文：取消任务时立刻中断在途请求，不必干等当前请求满 20 秒。
			ctx, cancel := context.WithTimeout(j.Context(), regionLookupTimeout)
			info, err := provider.MusicBrainzArtistInfoCtx(ctx, cfg, name)
			cancel()
			if err != nil {
				failed++
				if i < 5 {
					j.LogP("warn", name+"：查询失败 "+err.Error(), "region_lookup_failed", core.Obj{"artist": name, "detail": err.Error()})
				}
				// 网络类失败不写缓存，下次还能重试。
				continue
			}
			if info.Country == "" {
				notFound++
				// 查不到也记一笔，避免每次点按钮都重查同一批；note 里标明来源。
				// gender/type 也留着：有的艺人没有国家码，但性别/组合仍然可判。
				cache[key] = organize.RegionEntry{
					Code: "", Area: info.Area, Gender: info.Gender, Type: info.Type, Name: name,
					At: time.Now().Unix(), Source: "musicbrainz",
				}
				delta[key] = cache[key]
				continue
			}
			found++
			cache[key] = organize.RegionEntry{
				Code: info.Country, Area: info.Area, Gender: info.Gender, Type: info.Type, Name: name,
				At: time.Now().Unix(), Source: "musicbrainz",
			}
			delta[key] = cache[key]
			j.LogP("info", name+" → "+info.Country+" "+info.Area+" "+
				info.Type+" "+info.Gender, "region_matched", core.Obj{
				"artist": name, "country": info.Country, "area": info.Area,
				"type": info.Type, "gender": info.Gender,
			})
		}
		cachedTotal := len(cache)
		if n, err := organize.MergeRegionCache(delta); err != nil {
			// 结果没落盘却报「完成」会让用户以为已经识别好了；明确置为失败。
			msg := "地区缓存保存失败：" + err.Error()
			j.LogP("error", msg, "region_cache_save_failed", core.Obj{"detail": err.Error()})
			j.SetStageC("失败", msg, "region_cache_save_failed", core.Obj{"detail": err.Error()})
			j.SetSummary(core.Obj{
				"error": msg, "checked": len(keys), "found": found,
				"notfound": notFound, "failed": failed + 1, "cached": cachedTotal,
			})
			j.SetStatus("error")
			return
		} else {
			cachedTotal = n
		}
		m, def, _ := organize.RegionMapFromConfig(cfg)
		// 和整理时用同一套对齐后的映射，汇总里的「可映射」才和实际落位一致。
		if root := organizeRootFromConfig(cfg); root != "" {
			m, def = organize.AlignRegionMap(root, m, def)
		}
		mapped, split := 0, 0
		for _, e := range cache {
			cat := organize.CategoryForCountry(e.Code, m, def)
			if cat == "" {
				continue
			}
			mapped++
			if organize.SplitWanted(mode, sp, cat, shape) && organize.SubDirForEntry(e, sp) != "" {
				split++
			}
		}
		j.SetSummary(core.Obj{
			"checked": len(keys), "found": found, "notfound": notFound,
			"failed": failed, "cached": cachedTotal, "mapped": mapped, "split": split,
		})
		j.SetStageC("完成", "识别 "+itoa(len(keys))+" 位艺人：识别到 "+itoa(found)+
			" 位，查不到 "+itoa(notFound)+" 位，失败 "+itoa(failed)+" 位；缓存Total "+
			itoa(cachedTotal)+" 位，可映射到分类 "+itoa(mapped)+" 位（其中能分到性别/组合 "+
			itoa(split)+" 位）", "region_done", core.Obj{"n": len(keys), "found": found, "notfound": notFound, "failed": failed, "cached": cachedTotal, "mapped": mapped, "split": split})
		j.SetStatus("done")
	})
	if out == nil {
		// 提交失败（队列满）时闭包不会执行，别把锁留在里面。
		regionJobRunning.Store(false)
	}
	return out
}

// organizeRootFromConfig 取整理目标根（复用配置，失败返回空串）。
func organizeRootFromConfig(cfg core.Obj) string {
	org, _ := cfg["organize"].(core.Obj)
	return strings.TrimSpace(core.Str(org["root"]))
}

func itoa(n int) string { return core.Str(n) }

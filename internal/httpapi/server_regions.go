package httpapi

// 歌手地区：识别任务 + 缓存查看。
//
// 识别只在用户点按钮时跑，不自动联网。缓存里的结果只决定「新艺人」落到
// 哪个分类目录，库里已有的分类目录永远优先。

import (
	"net/http"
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
		WriteErr(w, 409, "识别任务已在运行，等它跑完再点")
		return
	}
	WriteJSON(w, 200, core.Obj{"ok": true, "job": job.Snapshot()})
}

// handleRegions 返回地区缓存与映射统计。
//
// 返回的是「识别到了什么」和「会落到哪个目录」，方便用户核对：
// 识别错的一条，直接改 data/artist_region.json 里的 code 即可。
func handleRegions(w http.ResponseWriter, r *http.Request) {
	cfg := store.LoadConfig()
	cache := organize.LoadRegionCache()
	m, def, enabled := organize.RegionMapFromConfig(cfg)
	// 展示的必须和整理时用的是同一套映射：库里叫「中文歌手」就显示中文歌手，
	// 否则页面上写着「未映射」，实际入库时又分得进去，对不上。
	if org, ok := cfg["organize"].(core.Obj); ok {
		if root := strings.TrimSpace(core.Str(org["root"])); root != "" {
			m, def = organize.AlignRegionMap(root, m, def)
		}
	}

	// 页面展示的分类必须带上细分层（华语/女歌手），否则「显示被分到华语、
	// 实际落成华语/女歌手」两边对不上。细分关掉时 sp 为空，展示退回地区层。
	sp, mode := organize.RegionSplitFromConfig(cfg)
	root := ""
	if org, ok := cfg["organize"].(core.Obj); ok {
		root = strings.TrimSpace(core.Str(org["root"]))
	}
	shape := organize.DetectSplitShape(root, organize.CategoryRulesFromConfig(cfg),
		organize.LibraryAlbumDirs())

	keys := make([]string, 0, len(cache))
	for k := range cache {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	list := make([]core.Obj, 0, len(keys))
	unmapped := 0
	for _, k := range keys {
		e := cache[k]
		cat := organize.CategoryForCountry(e.Code, m, def)
		if cat == "" {
			unmapped++
		} else if organize.SplitWanted(mode, sp, cat, shape) {
			cat = organize.JoinCategory(cat, organize.SubDirForEntry(e, sp))
		}
		list = append(list, core.Obj{
			"key": k, "code": e.Code, "area": e.Area,
			"gender": e.Gender, "type": e.Type,
			"at": e.At, "category": cat,
		})
	}
	truncated := false
	if len(list) > 500 {
		// 截断后不能再让前端按 total/unmapped 去列表里找条目：明确标记
		// truncated 并给出实际返回条数，前端据此提示「缩小范围」。
		list = list[:500]
		truncated = true
	}
	WriteJSON(w, 200, core.Obj{
		"enabled": enabled, "total": len(cache), "unmapped": unmapped,
		"shown": len(list), "truncated": truncated,
		"default": def, "map": m, "items": list,
	})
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
		WriteErr(w, 400, "缺少艺人名")
		return
	}
	cache := organize.LoadRegionCache()
	if _, ok := cache[key]; !ok {
		WriteErr(w, 404, "缓存里没有这位艺人："+strings.TrimSpace(core.Str(body["artist"])))
		return
	}
	// 在锁内删，避免识别任务结束时用旧快照把刚删掉的条目写回来。
	left, err := organize.UpdateRegionCache(func(cur map[string]organize.RegionEntry) {
		delete(cur, key)
	})
	if err != nil {
		WriteErr(w, 500, "保存失败："+err.Error())
		return
	}
	WriteJSON(w, 200, core.Obj{"ok": true, "left": left})
}

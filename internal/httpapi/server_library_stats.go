package httpapi

// 曲库统计补充：按歌手地区/语种分类统计曲目数量。
// 只读聚合，供“入库统计”页展示歌曲分类；不改动任何曲库数据。

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// libraryStatsCache 避免大库每次打开统计页都复制并遍历全部曲目。
// 键由曲库数据版本 + 配置内容摘要组成，手工地区归类/整理规则变化也会失效。
var libraryStatsCache struct {
	mu  sync.Mutex
	key string
	out core.Obj
}

func (s *Server) handleLibraryStats(w http.ResponseWriter, r *http.Request) {
	cfg := store.LoadConfig()
	key := libraryStatsCacheKey(cfg)
	libraryStatsCache.mu.Lock()
	if libraryStatsCache.key == key && libraryStatsCache.out != nil {
		out := libraryStatsCache.out
		libraryStatsCache.mu.Unlock()
		WriteJSON(w, 200, out)
		return
	}
	libraryStatsCache.mu.Unlock()

	out := libraryStatsFromConfig(cfg)
	libraryStatsCache.mu.Lock()
	libraryStatsCache.key = key
	libraryStatsCache.out = out
	libraryStatsCache.mu.Unlock()
	WriteJSON(w, 200, out)
}

func libraryStatsCacheKey(cfg core.Obj) string {
	raw, _ := json.Marshal(cfg)
	return fmt.Sprintf("%d:%s", store.DataVersion(), core.Md5Hex(raw))
}

// libraryStatsFromConfig 按曲目歌手聚合地区分类，返回总数与按数量倒序的列表。
func libraryStatsFromConfig(cfg core.Obj) core.Obj {
	m, def, _ := organize.RegionMapFromConfig(cfg)
	// 配置里的映射可能写的是库里的实际目录名（如「中文歌手」「欧美歌手」），
	// 手工归类则可能是标准类别名（「华语」「欧美」）。先统一归一到标准类别名，
	// 否则同一地区会裂成「欧美」和「欧美歌手」两行。
	dirToCat := map[string]string{}
	for cat, dir := range organize.CategoryDirsFromConfig(cfg) {
		if d := strings.TrimSpace(dir); d != "" {
			dirToCat[d] = cat
		}
	}
	norm := func(s string) string {
		s = strings.TrimSpace(s)
		if cat, ok := dirToCat[s]; ok {
			return cat
		}
		return s
	}
	for code, cat := range m {
		m[code] = norm(cat)
	}
	def = norm(def)
	if def == "" {
		def = norm(organize.ImplicitOtherFallback(cfg))
	}
	manual := organize.ManualRegionsFromConfig(cfg)
	cache := organize.LoadRegionCache()

	counts := map[string]int{}
	total := 0
	for _, t := range jobs.TrackList() {
		artist := strings.TrimSpace(core.Str(t["artist"]))
		if artist == "" {
			artist = strings.TrimSpace(core.Str(t["album_artist"]))
		}
		key := organize.NormArtistKey(artist)
		cat := norm(manual[key])
		if cat == "" {
			code := ""
			if e, ok := cache[key]; ok {
				code = e.Code
			}
			cat = organize.CategoryForArtistRegion(artist, code, m, def)
		}
		if strings.TrimSpace(cat) == "" {
			cat = "未归类"
		}
		counts[cat]++
		total++
	}

	list := make([]core.Obj, 0, len(counts))
	for label, n := range counts {
		list = append(list, core.Obj{"label": label, "n": n})
	}
	sortCategoryRows(list)
	return core.Obj{"total": total, "categories": list}
}

func sortCategoryRows(list []core.Obj) {
	sort.Slice(list, func(i, j int) bool {
		ni, nj := core.NumOr(list[i]["n"], 0), core.NumOr(list[j]["n"], 0)
		if ni != nj {
			return ni > nj
		}
		return core.Str(list[i]["label"]) < core.Str(list[j]["label"])
	})
}

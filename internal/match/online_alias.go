package match

// 联网歌手别名建议：本地扫描仍然完全离线，只有用户点「联网查询歌手」时，
// 才逐个拿本地歌手名去网易云歌手搜索里找官方别名，生成 alias = 主名 的草稿。
// 只接受名称或官方 alias/alia 与本地名完全归一匹配的结果，避免把同名不同人硬并。

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

type localArtistName struct {
	Name   string
	Albums int
}

// onlineAliasTimeout 是单次「联网查询歌手别名」的总上限，避免平台接口
// 偶发卡住时整批任务一直不返回。
const onlineAliasTimeout = 120 * time.Second

type onlineArtistLookup struct {
	Local  string
	Albums int
	Hit    *provider.NeteaseArtist
}

type onlineArtistGroup struct {
	ID           int
	PlatformName string
	Locals       []localArtistName
	Names        []string
}

func collectLocalArtists() []localArtistName {
	lib := store.LibraryCache().Get()
	artists := map[string]localArtistName{}
	var list []Obj
	switch v := lib["artists"].(type) {
	case []Obj:
		list = v
	case []interface{}:
		for _, x := range v {
			if a, ok := x.(Obj); ok {
				list = append(list, a)
			}
		}
	case Obj:
		for _, x := range v {
			if a, ok := x.(Obj); ok {
				list = append(list, a)
			}
		}
	}
	for _, a := range list {
		name := strings.TrimSpace(core.Str(a["name"]))
		if name == "" {
			continue
		}
		k := scan.ArtistNormKey(name)
		if k == "" || k == scan.ArtistNormKey("群星") || k == scan.ArtistNormKey("其他") {
			continue
		}
		n := int(core.NumOr(a["album_count"], 0))
		if old, ok := artists[k]; ok {
			if n > old.Albums {
				artists[k] = localArtistName{Name: name, Albums: n}
			}
			continue
		}
		artists[k] = localArtistName{Name: name, Albums: n}
	}
	out := make([]localArtistName, 0, len(artists))
	for _, a := range artists {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Albums != out[j].Albums {
			return out[i].Albums > out[j].Albums
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// SuggestOnlineArtistAliasesWithCfg 是核心实现。cfg 与 parent ctx 由调用方注入：
// 后台任务传入的 cfg 带任务取消 ctx，点「取消任务」能立刻中断在途的网易云请求；
// 总预算仍为 120 秒，parent 取消时立即结束。
func SuggestOnlineArtistAliasesWithCfg(cfg Obj, parent context.Context) Obj {
	locals := collectLocalArtists()
	const maxLookup = 300
	truncated := 0
	if len(locals) > maxLookup {
		truncated = len(locals) - maxLookup
		locals = locals[:maxLookup]
	}
	// 给整批查询一个总预算：单个请求 8 秒、4 并发、最多 300 位歌手，
	// 没有总超时最坏能拖十几分钟，页面只能一直转圈。
	ctx, cancel := context.WithTimeout(parent, onlineAliasTimeout)
	defer cancel()
	results := make([]onlineArtistLookup, 0, len(locals))
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	finished, failed := 0, 0
	errs := []string{}
	errItems := []Obj{}
	for _, a := range locals {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func(a localArtistName) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			hit, err := provider.NeteaseArtistLookupCtx(ctx, cfg, a.Name)
			mu.Lock()
			finished++
			if err != nil {
				failed++
				if len(errs) < 20 && ctx.Err() == nil {
					errs = append(errs, a.Name+"："+err.Error())
					errItems = append(errItems, Obj{
						"error_code":   "alias_lookup_failed",
						"error_params": core.Obj{"name": a.Name, "detail": err.Error()},
						"error":        a.Name + "：" + err.Error(),
					})
				}
				mu.Unlock()
				return
			}
			if hit != nil {
				results = append(results, onlineArtistLookup{Local: a.Name, Albums: a.Albums, Hit: hit})
			}
			mu.Unlock()
		}(a)
	}
	wg.Wait()

	groups := map[int]*onlineArtistGroup{}
	for _, r := range results {
		g := groups[r.Hit.ID]
		if g == nil {
			g = &onlineArtistGroup{ID: r.Hit.ID, PlatformName: r.Hit.Name}
			groups[r.Hit.ID] = g
		}
		g.Locals = append(g.Locals, localArtistName{Name: r.Local, Albums: r.Albums})
	}

	var suggestions []Obj
	for _, g := range groups {
		canonical := ""
		bestAlbums := -1
		for _, l := range g.Locals {
			if canonical == "" || l.Albums > bestAlbums || (l.Albums == bestAlbums && l.Name < canonical) {
				canonical, bestAlbums = l.Name, l.Albums
			}
		}
		if canonical == "" {
			continue
		}
		aliasSet := map[string]string{}
		addAlias := func(name string) {
			name = strings.TrimSpace(name)
			if name == "" || scan.ArtistNormKey(name) == scan.ArtistNormKey(canonical) {
				return
			}
			aliasSet[scan.ArtistNormKey(name)] = name
		}
		for _, l := range g.Locals {
			addAlias(l.Name)
		}
		// 平台主名和本地写法不同时也要给一条：组里只有一种本地写法时，
		// 之前 aliasSet 为空直接跳过，用户就看不到「本地名 = 平台名」这条最有用的建议。
		addAlias(g.PlatformName)
		if len(aliasSet) == 0 {
			continue
		}
		lines := make([]string, 0, len(aliasSet))
		for _, a := range aliasSet {
			lines = append(lines, a+" = "+canonical)
		}
		sort.Strings(lines)
		suggestions = append(suggestions, Obj{
			"canonical":     canonical,
			"platform":      "netease",
			"platform_id":   g.ID,
			"platform_name": g.PlatformName,
			"lines":         lines,
		})
	}
	sort.Slice(suggestions, func(i, j int) bool {
		return core.Str(suggestions[i]["canonical"]) < core.Str(suggestions[j]["canonical"])
	})
	note := fmt.Sprintf("已完成 %d/%d 位歌手查询，命中 %d 位，生成 %d 组别名建议", finished, len(locals), len(results), len(suggestions))
	if failed > 0 {
		note += fmt.Sprintf("；%d 次请求失败", failed)
	}
	timedOut := ctx.Err() != nil
	if timedOut {
		note += "（达到 120 秒总时限，已提前结束；可分批再查）"
	}
	noteCode := "alias_lookup_note"
	if failed > 0 {
		noteCode = "alias_lookup_note_failed"
	}
	if timedOut {
		noteCode = "alias_lookup_note_timeout"
	}
	return Obj{
		"checked":     finished,
		"requested":   len(locals),
		"matched":     len(results),
		"failed":      failed,
		"suggested":   len(suggestions),
		"truncated":   truncated,
		"timed_out":   timedOut,
		"errors":      errs,
		"error_items": errItems,
		"note":        note,
		"note_code":   noteCode,
		"note_params": core.Obj{
			"finished": finished, "total": len(locals), "matched": len(results),
			"suggested": len(suggestions), "failed": failed, "timed_out": timedOut,
		},
		"groups": suggestions,
	}
}

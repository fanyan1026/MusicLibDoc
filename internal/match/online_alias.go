package match

// 联网歌手别名建议：本地扫描仍然完全离线，只有用户点「联网查询歌手」时，
// 才逐个拿本地歌手名去网易云歌手搜索里找官方别名，生成 alias = 主名 的草稿。
// 只接受名称或官方 alias/alia 与本地名完全归一匹配的结果，避免把同名不同人硬并。

import (
	"context"
	"fmt"
	"github.com/fanyan1026/MusicLibDoc/internal/artistmeta"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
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
	var list []map[string]any
	switch v := lib["artists"].(type) {
	case []map[string]any:
		list = v
	case []interface{}:
		for _, x := range v {
			if a, ok := x.(map[string]any); ok {
				list = append(list, a)
			}
		}
	case map[string]any:
		for _, x := range v {
			if a, ok := x.(map[string]any); ok {
				list = append(list, a)
			}
		}
	}
	for _, a := range list {
		name := strings.TrimSpace(core.Str(a["name"]))
		if name == "" {
			continue
		}
		k := artistmeta.NormKey(name)
		if k == "" || k == artistmeta.NormKey("群星") || k == artistmeta.NormKey("其他") {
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
func SuggestOnlineArtistAliasesWithCfg(cfg *provider.Runtime, parent context.Context) map[string]any {
	r := newAliasSuggest(cfg, parent)
	r.lookup()
	return r.output()
}

// aliasSuggest 是一次联网别名建议的执行状态：待查歌手、并发预算与结果。
type aliasSuggest struct {
	cfg    *provider.Runtime
	ctx    context.Context
	cancel context.CancelFunc
	locals []localArtistName
	max    int
	cut    int

	mu       sync.Mutex
	finished int
	failed   int
	results  []onlineArtistLookup
	errs     []string
	errItems []map[string]any
}

// newAliasSuggest 取本地歌手并按上限截断，再给整批查询一个总预算。
func newAliasSuggest(cfg *provider.Runtime, parent context.Context) *aliasSuggest {
	const maxLookup = 300
	r := &aliasSuggest{cfg: cfg, max: maxLookup}
	r.locals = collectLocalArtists()
	if len(r.locals) > maxLookup {
		r.cut = len(r.locals) - maxLookup
		r.locals = r.locals[:maxLookup]
	}
	r.results = make([]onlineArtistLookup, 0, len(r.locals))
	// 给整批查询一个总预算：单个请求 8 秒、4 并发、最多 300 位歌手，
	// 没有总超时最坏能拖十几分钟，页面只能一直转圈。
	r.ctx, r.cancel = context.WithTimeout(parent, onlineAliasTimeout)
	return r
}

// lookup 4 并发逐位查平台歌手；失败只记前 20 条，总数照实累计。
func (r *aliasSuggest) lookup() {
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, a := range r.locals {
		if r.ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func(a localArtistName) {
			defer wg.Done()
			defer store.RecoverLog("在线别名匹配", nil)
			select {
			case sem <- struct{}{}:
			case <-r.ctx.Done():
				return
			}
			defer func() { <-sem }()
			hit, err := provider.NeteaseArtistLookupCtx(r.ctx, r.cfg, a.Name)
			r.mu.Lock()
			defer r.mu.Unlock()
			r.finished++
			if err != nil {
				r.recordFailure(a.Name, err)
				return
			}
			if hit != nil {
				r.results = append(r.results, onlineArtistLookup{Local: a.Name, Albums: a.Albums, Hit: hit})
			}
		}(a)
	}
	wg.Wait()
}

// recordFailure 记一次失败；调用方必须已持锁。
func (r *aliasSuggest) recordFailure(name string, err error) {
	r.failed++
	if len(r.errs) >= 20 || r.ctx.Err() != nil {
		return
	}
	r.errs = append(r.errs, name+"："+err.Error())
	r.errItems = append(r.errItems, map[string]any{
		"error_code":   "alias_lookup_failed",
		"error_params": core.WithDetail(model.NoteParams{"name": name}, err),
		"error":        name + "：" + err.Error(),
	})
}

// output 把命中结果按平台 ID 归组，生成 alias 草稿与汇总字段。
func (r *aliasSuggest) output() map[string]any {
	defer r.cancel()
	groups := r.group()
	suggestions := make([]map[string]any, 0, len(groups))
	for _, g := range groups {
		if s, ok := suggestAliases(g); ok {
			suggestions = append(suggestions, s)
		}
	}
	sort.Slice(suggestions, func(i, j int) bool {
		return core.Str(suggestions[i]["canonical"]) < core.Str(suggestions[j]["canonical"])
	})
	note, noteCode := r.note(len(suggestions))
	return map[string]any{
		"checked":     r.finished,
		"requested":   len(r.locals),
		"matched":     len(r.results),
		"failed":      r.failed,
		"suggested":   len(suggestions),
		"truncated":   r.cut,
		"timed_out":   r.ctx.Err() != nil,
		"errors":      r.errs,
		"error_items": r.errItems,
		"note":        note,
		"note_code":   noteCode,
		"note_params": model.NoteParams{
			"finished": r.finished, "total": len(r.locals), "matched": len(r.results),
			"suggested": len(suggestions), "failed": r.failed, "timed_out": r.ctx.Err() != nil,
		},
		"groups": suggestions,
	}
}

// group 把同一平台歌手的多条本地写法归到一个组。
func (r *aliasSuggest) group() map[int]*onlineArtistGroup {
	groups := map[int]*onlineArtistGroup{}
	for _, res := range r.results {
		g := groups[res.Hit.ID]
		if g == nil {
			g = &onlineArtistGroup{ID: res.Hit.ID, PlatformName: res.Hit.Name}
			groups[res.Hit.ID] = g
		}
		g.Locals = append(g.Locals, localArtistName{Name: res.Local, Albums: res.Albums})
	}
	return groups
}

// suggestAliases 为一个平台歌手生成「别名 = 主名」草稿；无别名时返回 false。
func suggestAliases(g *onlineArtistGroup) (map[string]any, bool) {
	canonical := ""
	bestAlbums := -1
	for _, l := range g.Locals {
		if canonical == "" || l.Albums > bestAlbums || (l.Albums == bestAlbums && l.Name < canonical) {
			canonical, bestAlbums = l.Name, l.Albums
		}
	}
	if canonical == "" {
		return nil, false
	}
	aliasSet := map[string]string{}
	addAlias := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" || artistmeta.NormKey(name) == artistmeta.NormKey(canonical) {
			return
		}
		aliasSet[artistmeta.NormKey(name)] = name
	}
	for _, l := range g.Locals {
		addAlias(l.Name)
	}
	// 平台主名和本地写法不同时也要给一条：组里只有一种本地写法时，
	// 之前 aliasSet 为空直接跳过，用户就看不到「本地名 = 平台名」这条最有用的建议。
	addAlias(g.PlatformName)
	if len(aliasSet) == 0 {
		return nil, false
	}
	lines := make([]string, 0, len(aliasSet))
	for _, a := range aliasSet {
		lines = append(lines, a+" = "+canonical)
	}
	sort.Strings(lines)
	return map[string]any{
		"canonical":     canonical,
		"platform":      "netease",
		"platform_id":   g.ID,
		"platform_name": g.PlatformName,
		"lines":         lines,
	}, true
}

// note 生成进度说明与文案码（失败优先于超时归因，两者都报）。
func (r *aliasSuggest) note(suggested int) (string, string) {
	note := fmt.Sprintf("已完成 %d/%d 位歌手查询，命中 %d 位，生成 %d 组别名建议",
		r.finished, len(r.locals), len(r.results), suggested)
	if r.failed > 0 {
		note += fmt.Sprintf("；%d 次请求失败", r.failed)
	}
	timedOut := r.ctx.Err() != nil
	if timedOut {
		note += "（达到 120 秒总时限，已提前结束；可分批再查）"
	}
	code := "alias_lookup_note"
	if r.failed > 0 {
		code = "alias_lookup_note_failed"
	}
	if timedOut {
		code = "alias_lookup_note_timeout"
	}
	return note, code
}

package httpapi

// 曲库统计补充：按歌手地区/语种分类，并汇总状态、问题、歌手、音频格式与时长。
// 只读聚合且按数据版本缓存，供“入库统计”页直接展示，前端不必再拉全量曲目。

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// libraryStatsCache 避免大库每次打开统计页都复制并遍历全部曲目。
// 键由曲库数据版本 + 配置内容摘要 + 地区缓存版本组成。
var libraryStatsCache struct {
	mu  sync.Mutex
	key string
	out *libraryStatsResponse
}

type countRow struct {
	Label string `json:"label"`
	N     int    `json:"n"`
}

type issueStatRow struct {
	Code  string `json:"code"`
	Label string `json:"label"`
	Level string `json:"level"`
	N     int    `json:"n"`
}

type libraryStatsResponse struct {
	Total       int            `json:"total"`
	Categories  []countRow     `json:"categories"`
	ByStatus    map[string]int `json:"by_status"`
	Issues      []issueStatRow `json:"issues"`
	Artists     []countRow     `json:"artists"`
	ArtistTotal int            `json:"artist_total"`
	Formats     []countRow     `json:"formats"`
	Duration    float64        `json:"duration"`
}

func (s *Server) libraryStats(r *http.Request) (httpkit.Response, error) {
	cfg := store.LoadConfig()
	key := libraryStatsCacheKey(cfg)
	libraryStatsCache.mu.Lock()
	if libraryStatsCache.key == key && libraryStatsCache.out != nil {
		out := libraryStatsCache.out
		libraryStatsCache.mu.Unlock()
		return httpkit.Response{Body: out}, nil
	}
	libraryStatsCache.mu.Unlock()

	out := libraryStatsFromConfig(cfg, s.repo())
	libraryStatsCache.mu.Lock()
	libraryStatsCache.key = key
	libraryStatsCache.out = &out
	libraryStatsCache.mu.Unlock()
	return httpkit.Response{Body: out}, nil
}

func libraryStatsCacheKey(cfg map[string]any) string {
	raw, _ := json.Marshal(cfg)
	return fmt.Sprintf("%d:%s:%d", store.DataVersion(), core.Md5Hex(raw), organize.RegionCacheVersion())
}

// regionClassifier 构建「曲目歌手 -> 标准地区类别」的分类函数。
func regionClassifier(cfg map[string]any) func(artist string) string {
	rc := organize.ConfigFrom(cfg).Regions
	m, def := rc.CountryMap, rc.Default
	dirToCat := map[string]string{}
	for cat, dir := range rc.Dirs {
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
		def = norm(rc.ImplicitOtherFallback())
	}
	manual := rc.Manual
	cache := organize.LoadRegionCache()
	return func(artist string) string {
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
			return "未归类"
		}
		return cat
	}
}

type issueAgg struct {
	code  string
	level string
	n     int
}

type trackStatsAcc struct {
	categories map[string]int
	total      int
	byStatus   map[string]int
	issues     map[string]*issueAgg
	artists    map[string]int
	formats    map[string]int
	duration   float64
}

func newTrackStatsAcc() *trackStatsAcc {
	return &trackStatsAcc{
		categories: map[string]int{},
		byStatus:   map[string]int{},
		issues:     map[string]*issueAgg{},
		artists:    map[string]int{},
		formats:    map[string]int{},
	}
}

func (a *trackStatsAcc) add(t model.Track, classify func(string) string) {
	artist := strings.TrimSpace(t.Artist)
	classArtist := artist
	if classArtist == "" {
		classArtist = strings.TrimSpace(t.AlbumArtist)
	}
	cat := classify(classArtist)
	a.categories[cat]++
	a.total++
	st := strings.TrimSpace(t.Status)
	if st == "" {
		st = "ok"
	}
	a.byStatus[st]++
	rawArtist := strings.TrimSpace(t.Artist)
	if rawArtist == "" {
		rawArtist = "未知"
	}
	a.artists[rawArtist]++
	a.duration += t.Duration
	a.addFormat(t.Path, t.Name)
	for _, issue := range t.Issues {
		a.addIssue(issue.Code, issue.Level)
	}
}

func (a *trackStatsAcc) addFormat(path, name string) {
	raw := path
	if raw == "" {
		raw = name
	}
	if i := strings.Index(raw, "?"); i >= 0 {
		raw = raw[:i]
	}
	ext := ""
	if i := strings.LastIndex(raw, "."); i >= 0 && i+1 < len(raw) {
		ext = strings.ToUpper(raw[i+1:])
	}
	if ext == "" {
		ext = "未知"
	}
	a.formats[ext]++
}

func (a *trackStatsAcc) addIssue(code, level string) {
	code = strings.TrimSpace(code)
	if code == "" {
		return
	}
	level = strings.TrimSpace(level)
	if level == "" {
		level = "info"
	}
	cur, ok := a.issues[code]
	if !ok {
		cur = &issueAgg{code: code, level: level}
		a.issues[code] = cur
	}
	cur.n++
}

func topCountRows(m map[string]int, limit int) []countRow {
	list := make([]countRow, 0, len(m))
	for label, n := range m {
		list = append(list, countRow{Label: label, N: n})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].N != list[j].N {
			return list[i].N > list[j].N
		}
		return list[i].Label < list[j].Label
	})
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	return list
}

func (a *trackStatsAcc) result() libraryStatsResponse {
	status := map[string]int{"ok": 0, "warn": 0, "bad": 0, "info": 0}
	for k, v := range a.byStatus {
		status[k] = v
	}
	issues := make([]issueStatRow, 0, len(a.issues))
	for _, it := range a.issues {
		issues = append(issues, issueStatRow{Code: it.code, Label: it.code, Level: it.level, N: it.n})
	}
	sort.Slice(issues, func(i, j int) bool {
		if issues[i].N != issues[j].N {
			return issues[i].N > issues[j].N
		}
		return issues[i].Code < issues[j].Code
	})
	return libraryStatsResponse{
		Total:       a.total,
		Categories:  topCountRows(a.categories, 0),
		ByStatus:    status,
		Issues:      issues,
		Artists:     topCountRows(a.artists, 10),
		ArtistTotal: len(a.artists),
		Formats:     topCountRows(a.formats, 8),
		Duration:    a.duration,
	}
}

// libraryStatsFromConfig 遍历一次曲目，聚合地区分类与入库统计各维度。
func libraryStatsFromConfig(cfg map[string]any, repo library.TrackRepository) libraryStatsResponse {
	classify := regionClassifier(cfg)
	acc := newTrackStatsAcc()
	repo.Each(func(t model.Track) { acc.add(t, classify) })
	return acc.result()
}

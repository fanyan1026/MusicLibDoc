package match

// SuggestOnlineArtistAliasesWithCfg 是「联网补歌手别名」的事务入口，过去只测到
// 「空曲库返回 0」这一条。真正会出问题的是三处：本地曲库三种 shapes 的解析、
// 同一平台 id 被多个本地写法命中时的主名选择、失败/超时的计数与 note_code。
// 这里把网易云搜索入口指到本地服务，逐条钉住。

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
)

// withNeteaseArtistSearch 用 name → 艺人假数据 的映射替换网易云搜索入口。
// 不认识的查询返回空 artists（等价「平台没这位」），名字含「失败」返回 500。
func withNeteaseArtistSearch(t *testing.T, m map[string]string) func() int {
	t.Helper()
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if !strings.Contains(r.URL.Path, "/api/search/get") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		name, _ := url.QueryUnescape(r.URL.Query().Get("s"))
		if strings.Contains(name, "失败") {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"result":{"artists":[` + m[name] + `]}}`))
	}))
	t.Cleanup(srv.Close)
	orig := provider.NeteaseWebBase
	provider.NeteaseWebBase = srv.URL
	// NeteaseHosts 默认第一项是 NeteaseWebBase 的值，改基址后要同步，
	// 否则其他走 NeteaseURLs 的路径仍指向线上。
	origHosts := provider.NeteaseHosts
	provider.NeteaseHosts = []string{srv.URL}
	t.Cleanup(func() {
		provider.NeteaseWebBase = orig
		provider.NeteaseHosts = origHosts
	})
	return func() int { return hits }
}

func artistLibrary(artists []map[string]any) map[string]any {
	return map[string]any{"artists": artists}
}

// 同一平台 id 被两个本地写法命中时，取专辑多的那一个作主名，另一条出成别名行；
// 平台返回的名字和主名不同（靠 alias 命中）时也要给一条。
func TestSuggestOnlineAliasesGroupsAndLines(t *testing.T) {
	withNeteaseArtistSearch(t, map[string]string{
		"周杰伦":      `{"id":6452,"name":"周杰伦","alias":["Jay Chou"],"albumSize":200}`,
		"Jay Chou": `{"id":6452,"name":"周杰伦","alias":["Jay Chou"],"albumSize":200}`,
		"费玉清":      `{"id":11,"name":"Yuqing Fei","alias":["费玉清"],"albumSize":30}`,
		// 平台没有这位：应计入 checked 但不进 matched。
		"无名氏": `{"id":0,"name":"别人","alias":[],"albumSize":1}`,
	})
	setLibraryViewForTest(artistLibrary([]map[string]any{
		{"name": "周杰伦", "album_count": 10},
		{"name": "Jay Chou", "album_count": 3},
		{"name": "费玉清", "album_count": 4},
		{"name": "无名氏", "album_count": 1},
		// 这两类必须被跳过，否则会把「群星」当歌手去联网查。
		{"name": "群星", "album_count": 99},
		{"name": "其他", "album_count": 99},
		{"name": "   ", "album_count": 5},
	}))

	out := SuggestOnlineArtistAliasesWithCfg(testRuntime(nil), context.Background())
	if core.NumOr(out["requested"], 0) != 4 {
		t.Fatalf("参与查询的应只有 4 位：%v", out["requested"])
	}
	if core.NumOr(out["failed"], 0) != 0 || out["note_code"] != "alias_lookup_note" {
		t.Fatalf("不该有失败：failed=%v note_code=%v", out["failed"], out["note_code"])
	}
	groups, _ := out["groups"].([]map[string]any)
	if len(groups) != 2 {
		t.Fatalf("应是 2 组（周杰伦、费玉清）：%#v", groups)
	}
	// 分组按 canonical 排序，周杰伦在费玉清之前。
	g0, g1 := groups[0], groups[1]
	if core.Str(g0["canonical"]) != "周杰伦" || core.Str(g0["platform_id"]) != "6452" {
		t.Fatalf("第一组应是周杰伦/6452：%#v", g0)
	}
	lines0, _ := g0["lines"].([]string)
	if len(lines0) != 1 || lines0[0] != "Jay Chou = 周杰伦" {
		t.Fatalf("周杰伦组应只有一条别名行（平台名等于主名，不重复给）：%v", lines0)
	}
	if core.Str(g1["canonical"]) != "费玉清" {
		t.Fatalf("第二组主名应是费玉清：%#v", g1)
	}
	lines1, _ := g1["lines"].([]string)
	if len(lines1) != 1 || !strings.Contains(lines1[0], "Yuqing Fei = 费玉清") {
		t.Fatalf("平台名与主名不同时也要给一条：%v", lines1)
	}
}

// 平台报错要计数、留错误项，并把 note_code 切成 failed 版本。
func TestSuggestOnlineAliasesFailures(t *testing.T) {
	withNeteaseArtistSearch(t, nil)
	setLibraryViewForTest(artistLibrary([]map[string]any{
		{"name": "失败歌手", "album_count": 1},
		{"name": "周杰伦", "album_count": 5},
	}))
	out := SuggestOnlineArtistAliasesWithCfg(testRuntime(nil), context.Background())
	if core.NumOr(out["failed"], 0) != 1 {
		t.Fatalf("应有 1 次失败：%#v", out["failed"])
	}
	if out["note_code"] != "alias_lookup_note" && out["note_code"] != "alias_lookup_note_failed" {
		t.Fatalf("note_code 取值不对：%v", out["note_code"])
	}
	if out["note_code"] != "alias_lookup_note_failed" {
		t.Fatalf("有失败时必须是 failed 版本：%v", out["note_code"])
	}
	errs, _ := out["errors"].([]string)
	if len(errs) != 1 || !strings.Contains(errs[0], "失败歌手") {
		t.Fatalf("错误列表要带歌手名：%v", errs)
	}
	items, _ := out["error_items"].([]map[string]any)
	if len(items) != 1 || core.Str(items[0]["error_code"]) != "alias_lookup_failed" {
		t.Fatalf("错误项要带 error_code：%#v", items)
	}
}

// parent ctx 已取消：不再发请求，直接标记 timed_out 并给出可分批重查的提示。
func TestSuggestOnlineAliasesTimeout(t *testing.T) {
	hits := withNeteaseArtistSearch(t, nil)
	setLibraryViewForTest(artistLibrary([]map[string]any{{"name": "周杰伦", "album_count": 2}}))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out := SuggestOnlineArtistAliasesWithCfg(testRuntime(nil), ctx)
	if out["timed_out"] != true {
		t.Fatalf("取消后应 timed_out=true：%#v", out)
	}
	if out["note_code"] != "alias_lookup_note_timeout" {
		t.Fatalf("note_code 应是 timeout 版本：%v", out["note_code"])
	}
	if core.NumOr(out["checked"], 0) != 0 || hits() != 0 {
		t.Fatalf("取消后不应再查：checked=%v hits=%d", out["checked"], hits())
	}
}

// 超过 300 位要截断，并在返回值里说明截掉了多少。
// 这里只验截断口径：给一个极短的总时限让查询早退，否则按平台节流 300 次要跑一分半。
func TestSuggestOnlineAliasesTruncates(t *testing.T) {
	withNeteaseArtistSearch(t, nil)
	artists := make([]map[string]any, 0, 305)
	for i := 0; i < 305; i++ {
		artists = append(artists, map[string]any{"name": fmt.Sprintf("歌手%03d", i), "album_count": 1})
	}
	setLibraryViewForTest(artistLibrary(artists))
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	out := SuggestOnlineArtistAliasesWithCfg(testRuntime(nil), ctx)
	if core.NumOr(out["requested"], 0) != 300 || core.NumOr(out["truncated"], 0) != 5 {
		t.Fatalf("应截到 300 位、截掉 5 位：requested=%v truncated=%v", out["requested"], out["truncated"])
	}
}

// 曲库里 artists 的三种 shapes 都要能解析（历史数据落库形状不一致）。
func TestCollectLocalArtistsShapes(t *testing.T) {
	setLibraryViewForTest(map[string]any{"artists": []interface{}{
		map[string]any{"name": "甲", "album_count": jsonNum(5)},
		"不是对象",
	}})
	if got := collectLocalArtists(); len(got) != 1 || got[0].Name != "甲" || got[0].Albums != 5 {
		t.Fatalf("[]interface{} 解析不对：%#v", got)
	}

	setLibraryViewForTest(map[string]any{"artists": map[string]any{
		"k1": map[string]any{"name": "乙", "album_count": 2},
		"k2": "不是对象",
	}})
	if got := collectLocalArtists(); len(got) != 1 || got[0].Name != "乙" {
		t.Fatalf("map 形状解析不对：%#v", got)
	}

	// 同一归一键出现两次：保留专辑多的那个；相等时保留先出现的。
	setLibraryViewForTest(artistLibrary([]map[string]any{
		{"name": "丙", "album_count": 1},
		{"name": "丙 ", "album_count": 7},
	}))
	if got := collectLocalArtists(); len(got) != 1 || got[0].Albums != 7 {
		t.Fatalf("同键应合并并取专辑多的：%#v", got)
	}
}

func jsonNum(v int) float64 { return float64(v) }

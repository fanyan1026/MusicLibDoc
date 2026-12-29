package provider

// Provider 真实响应样本契约测试。
//
// 现有大量测试用手写的最小 JSON 覆盖分支；这里把 2026-12-23 从各平台匿名
// 公开接口抓到的脱敏样本放到 testdata/ 下，表驱动地喂给真实解析入口，锁定
// 字段名、值类型和 title/artist/album/duration/id 的映射。全部走本地
// httptest，仍然不联网。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func loadProviderFixture(t *testing.T, rel string) []byte {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("读取 fixture %s 失败：%v", rel, err)
	}
	return body
}

type contractWant struct {
	source       string
	id           string
	title        string
	artist       string
	album        string
	duration     float64
	hasSync      bool
	textContains string
}

func assertContractCandidates(t *testing.T, got []Candidate, want []contractWant) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("候选数 = %d，期望 %d：%+v", len(got), len(want), got)
	}
	for i, w := range want {
		g := got[i]
		if g.Source != w.source || g.ID != w.id || g.Title != w.title ||
			g.Artist != w.artist || g.Album != w.album ||
			g.Duration != w.duration || g.HasSync != w.hasSync {
			t.Fatalf("第 %d 条候选字段错误：\n got  %+v\n want %+v", i, g, w)
		}
		if w.textContains != "" && !strings.Contains(g.Text, w.textContains) {
			t.Fatalf("第 %d 条候选正文缺少 %q：%q", i, w.textContains, g.Text)
		}
	}
}

func TestProviderContractFixtures(t *testing.T) {
	t.Run("kugou/search", func(t *testing.T) {
		fixture := loadProviderFixture(t, "kugou/search_tonghua.json")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/search" {
				t.Errorf("酷狗检索请求路径意外：%s", r.URL.Path)
				http.NotFound(w, r)
				return
			}
			if got := r.URL.Query().Get("keyword"); got != "童话 光良" {
				t.Errorf("keyword = %q，期望「童话 光良」", got)
			}
			_, _ = w.Write(fixture)
		}))
		defer srv.Close()
		withKugouEndpoints(t, srv.URL)

		got := searchKugou(runtimeFromObj(map[string]any{"providers": map[string]any{"kugou": true}}), model.Track{Title: "童话", Artist: "光良"}, 10)
		assertContractCandidates(t, got, []contractWant{
			{source: LabelKugou, id: "472ff9d57bce90288ec88cbe100bcb2a", title: "童话",
				artist: "光良", album: "童话", duration: 244, hasSync: true},
			{source: LabelKugou, id: "9d6f1f5beed61e5f98d7a4ef89c2db91", title: "童话 (3D环绕版)",
				artist: "光良", album: "", duration: 245, hasSync: true},
			{source: LabelKugou, id: "e05d529b0427fac534d23ea3ce9684fa", title: "童话 (Live)",
				artist: "光良 / 陈卓璇", album: "我们的歌第五季 第2期", duration: 294, hasSync: true},
		})
	})

	t.Run("kuwo/search", func(t *testing.T) {
		fixture := loadProviderFixture(t, "kuwo/search_tonghua.json")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/r.s" {
				t.Errorf("酷我检索请求路径意外：%s", r.URL.Path)
				http.NotFound(w, r)
				return
			}
			if got := r.URL.Query().Get("all"); got != "童话 光良" {
				t.Errorf("all = %q，期望「童话 光良」", got)
			}
			_, _ = w.Write(fixture)
		}))
		defer srv.Close()
		withKuwoEndpoints(t, srv.URL)

		got := searchKuwo(runtimeFromObj(map[string]any{"providers": map[string]any{"kuwo": true}}), model.Track{Title: "童话", Artist: "光良"}, 10)
		assertContractCandidates(t, got, []contractWant{
			{source: LabelKuwo, id: "126543", title: "童话",
				artist: "光良", album: "童话", duration: 244, hasSync: true},
			{source: LabelKuwo, id: "684132559", title: "童话 (Lonely Planet Live)",
				artist: "光良", album: "今晚我不孤独 巡回演唱会 LIVE 精选", duration: 243, hasSync: true},
			{source: LabelKuwo, id: "527708956", title: "童话 (3D环绕版)",
				artist: "光良", album: "", duration: 245, hasSync: true},
		})
	})

	t.Run("lrclib/search-get", func(t *testing.T) {
		fixture := loadProviderFixture(t, "lrclib/get_tonghua.json")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/get" {
				t.Errorf("LRCLIB get 请求路径意外：%s", r.URL.Path)
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(fixture)
		}))
		defer srv.Close()
		withLRCLIBBase(t, srv.URL+"/api/")

		got := searchLRCLIB(runtimeFromObj(map[string]any{"providers": map[string]any{"lrclib": true}}),
			model.Track{Title: "童话", Artist: "光良", Album: "童话 Fairy Tale", Duration: 241}, 5)
		assertContractCandidates(t, got, []contractWant{
			{source: LabelLRCLIB, id: "7340370", title: "童话", artist: "光良",
				album: "童话 Fairy Tale", duration: 241, hasSync: true, textContains: "[00:11.36]"},
		})
	})

	t.Run("lrclib/search-list", func(t *testing.T) {
		fixture := loadProviderFixture(t, "lrclib/search_tonghua.json")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/get":
				// 模拟 /api/get 没有同步歌词：应继续走 /api/search 数组分支。
				_, _ = w.Write([]byte(`{"id":0,"syncedLyrics":""}`))
			case "/api/search":
				_, _ = w.Write(fixture)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()
		withLRCLIBBase(t, srv.URL+"/api/")

		got := searchLRCLIB(runtimeFromObj(map[string]any{"providers": map[string]any{"lrclib": true}}),
			model.Track{Title: "童话", Artist: "光良"}, 5)
		assertContractCandidates(t, got, []contractWant{
			{source: LabelLRCLIB, id: "7340370", title: "童话", artist: "光良",
				album: "童话 Fairy Tale", duration: 241, hasSync: true, textContains: "[00:11.36]"},
			{source: LabelLRCLIB, id: "6126400", title: "童话", artist: "光良",
				album: "80后的青春回忆", duration: 245, hasSync: true, textContains: "[00:13.53]"},
		})
	})

	t.Run("qq/search", func(t *testing.T) {
		fixture := loadProviderFixture(t, "qq/search_tonghua.json")
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasSuffix(r.URL.Path, "/smartbox_new.fcg") {
				t.Errorf("QQ 检索请求路径意外：%s", r.URL.Path)
				http.NotFound(w, r)
				return
			}
			if got := r.URL.Query().Get("key"); got != "童话 光良" {
				t.Errorf("key = %q，期望「童话 光良」", got)
			}
			_, _ = w.Write(fixture)
		}))
		defer srv.Close()
		withQQEndpoints(t, srv.URL)

		got := SearchQQ(runtimeFromObj(map[string]any{"providers": map[string]any{"qq": true}}), model.Track{Title: "童话", Artist: "光良"}, 10)
		assertContractCandidates(t, got, []contractWant{
			{source: LabelQQ, id: "004aupsp1RFXAN", title: "童话", artist: "光良", hasSync: true},
			{source: LabelQQ, id: "004K9xID0UOHPr", title: "童话", artist: "光良/陈卓璇", hasSync: true},
			{source: LabelQQ, id: "000lykJc1NB65l", title: "童话", artist: "光良/刘若英/五月天", hasSync: true},
			{source: LabelQQ, id: "0004YfhM4P3HDf", title: "童话", artist: "光良/张潮威/王蓝雪/易浩", hasSync: true},
		})
	})

	t.Run("musicbrainz/artist-search", func(t *testing.T) {
		fixture := loadProviderFixture(t, "musicbrainz/artist_search_jay_chou.json")
		var queries []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasSuffix(r.URL.Path, "/artist/") {
				t.Errorf("MusicBrainz 检索请求路径意外：%s", r.URL.Path)
				http.NotFound(w, r)
				return
			}
			queries = append(queries, r.URL.Query().Get("query"))
			_, _ = w.Write(fixture)
		}))
		defer srv.Close()
		orig := MusicBrainzWSBase
		MusicBrainzWSBase = srv.URL + "/ws/2"
		t.Cleanup(func() { MusicBrainzWSBase = orig })

		cases := []struct {
			name  string
			input string
			want  MBArtistInfo
		}{
			{"主名精确", "周杰倫", MBArtistInfo{Country: "TW", Area: "Taiwan", Gender: "male", Type: "Person"}},
			{"别名匹配", "周杰伦", MBArtistInfo{Country: "TW", Area: "Taiwan", Gender: "male", Type: "Person"}},
		}
		for _, c := range cases {
			got, err := MusicBrainzArtistInfoCtx(context.Background(), runtimeFromObj(map[string]any{}), c.input)
			if err != nil {
				t.Fatalf("%s：查询失败：%v", c.name, err)
			}
			if got != c.want {
				t.Fatalf("%s：MBArtistInfo = %+v，期望 %+v", c.name, got, c.want)
			}
		}
		if len(queries) != len(cases) {
			t.Fatalf("请求次数 = %d，期望 %d（%v）", len(queries), len(cases), queries)
		}
	})
}

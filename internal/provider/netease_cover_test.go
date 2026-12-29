package provider

// 网易云的检索与歌词入口此前 0%：它们决定「搜不到歌」和「歌词拿回来是空的」
// 是不是被正确区分。这里通过替换包内 NeteaseHosts 指到本地测试服务器，
// 不碰真实平台。

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func neteaseHandler(t *testing.T) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case strings.HasSuffix(p, "/api/search/get/web"):
			_, _ = w.Write([]byte(`{"code":200,"result":{"songs":[{"id":11,"name":"第一首","artists":[{"name":"某人"}],"album":{"name":"专辑"},"duration":198000}]}}`))
		case strings.HasSuffix(p, "/api/cloudsearch/pc"):
			_, _ = w.Write([]byte(`{"code":200,"result":{"songs":[{"id":22,"name":"第二首","ar":[{"name":"另一人"}],"al":{"name":"另一张"},"dt":210000}]}}`))
		case strings.HasSuffix(p, "/api/song/lyric"):
			// lv=1 给空歌词，lv=3 才有正文 + 翻译：用来验证「降级再试一次」
			if r.URL.Query().Get("lv") == "1" {
				_, _ = w.Write([]byte(`{"lrc":{"lyric":""}}`))
				return
			}
			_, _ = w.Write([]byte(`{"lrc":{"lyric":"[00:01.00]第一句\n[00:03.00]第二句"},"tlyric":{"lyric":"[00:01.00]First line"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}
}

func TestNeteaseQueryPrefersSearchEndpoint(t *testing.T) {
	srv := httptest.NewServer(neteaseHandler(t))
	defer srv.Close()
	withNeteaseHosts(t, []string{srv.URL})

	songs := neteaseQuery(runtimeFromObj(map[string]any{}), "第一首 某人", 8)
	if len(songs) != 1 {
		t.Fatalf("应命中 /api/search/get/web 的结果：%+v", songs)
	}
	if strings.TrimSpace(core.Str(songs[0]["name"])) != "第一首" {
		t.Fatalf("曲名解析错误：%+v", songs[0])
	}
}

// TestNeteaseQueryFallsBackToCloudSearch 主接口返回空结果时必须换 cloudsearch 再试。
func TestNeteaseQueryFallsBackToCloudSearch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/api/search/get/web") {
			_, _ = w.Write([]byte(`{"code":200,"result":{"songs":[]}}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":200,"result":{"songs":[{"id":22,"name":"第二首"}]}}`))
	}))
	defer srv.Close()
	withNeteaseHosts(t, []string{srv.URL})

	songs := neteaseQuery(runtimeFromObj(map[string]any{}), "随便", 8)
	if len(songs) != 1 || strings.TrimSpace(core.Str(songs[0]["name"])) != "第二首" {
		t.Fatalf("主接口空结果应回落到 cloudsearch：%+v", songs)
	}
}

func TestNeteaseQueryAllEndpointsFail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	withNeteaseHosts(t, []string{srv.URL})

	if got := neteaseQuery(runtimeFromObj(map[string]any{}), "随便", 8); got != nil {
		t.Fatalf("两个入口都失败应返回 nil：%+v", got)
	}
}

func TestNeteaseLyricExFallsBackToHigherLevel(t *testing.T) {
	srv := httptest.NewServer(neteaseHandler(t))
	defer srv.Close()
	withNeteaseHosts(t, []string{srv.URL})

	lyric, err := neteaseLyricEx(runtimeFromObj(map[string]any{}), "11")
	if err != nil {
		t.Fatalf("lv=3 有正文时不该报错：%v", err)
	}
	if !strings.Contains(lyric, "[00:01.00]第一句") {
		t.Fatalf("歌词正文缺失：%q", lyric)
	}
	// 翻译行必须紧跟在同时间戳的原行之后
	if !strings.Contains(lyric, "First line") {
		t.Fatalf("翻译行应并入：%q", lyric)
	}
	idxZh := strings.Index(lyric, "第一句")
	idxEn := strings.Index(lyric, "First line")
	if idxEn < 0 || idxZh < 0 || idxEn < idxZh {
		t.Fatalf("翻译应插在对应原行之后：%q", lyric)
	}
}

// 平台两个精度都返回 200 + 空正文：这是「平台没有这份歌词」，按契约要返回
// 空文本 + nil，而不是可重试的失败（否则会一直被当成网络问题重试）。
func TestNeteaseLyricExEmptyMeansNoLyric(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"lrc":{"lyric":""}}`))
	}))
	defer srv.Close()
	withNeteaseHosts(t, []string{srv.URL})

	text, err := neteaseLyricEx(runtimeFromObj(map[string]any{}), "0")
	if text != "" || err != nil {
		t.Fatalf("空正文应是「无歌词」而不是失败：text=%q err=%v", text, err)
	}
}

// 接口不可用（5xx）时必须返回 error，供上层标成可重试失败。
func TestNeteaseLyricExHTTPFailureReturnsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	withNeteaseHosts(t, []string{srv.URL})

	if _, err := neteaseLyricEx(runtimeFromObj(map[string]any{}), "0"); err == nil {
		t.Fatal("接口不可用必须返回错误")
	}
}

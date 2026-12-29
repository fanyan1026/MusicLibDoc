package provider

// 酷我：检索解析、LRC 拼装、VIP 限制（status 301）返回错误并记入诊断。
// 用例把两个入口指到本地测试服务器，不联网。

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func withKuwoEndpoints(t *testing.T, base string) {
	t.Helper()
	oldS, oldL := KuwoSearchURL, KuwoLyricURL
	KuwoSearchURL, KuwoLyricURL = base+"/r.s", base+"/lrc"
	t.Cleanup(func() { KuwoSearchURL, KuwoLyricURL = oldS, oldL })
}

func TestSearchKuwoParsesAbsList(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("all") == "" {
			t.Errorf("检索词未带上：%s", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`{"abslist":[
			{"SONGNAME":"童话","ARTIST":"光良","ALBUM":"童话","DURATION":"242","MUSICRID":"MUSIC_126543"},
			{"SONGNAME":"坏行","ARTIST":"某人","MUSICRID":""},
			{"SONGNAME":"第三首","ARTIST":"甲&乙","MUSICRID":"MUSIC_2","DURATION":"100"}
		]}`))
	}))
	defer srv.Close()
	withKuwoEndpoints(t, srv.URL)

	on := runtimeFromObj(map[string]any{"providers": map[string]any{"kuwo": true}})
	got := searchKuwo(on, model.Track{Title: "童话", Artist: "光良"}, 3)
	if len(got) != 2 {
		t.Fatalf("空 MUSICRID 应被跳过：%+v", got)
	}
	if got[0].ID != "126543" || got[0].Title != "童话" || got[0].Duration != 242 {
		t.Fatalf("首条字段错误：%+v", got[0])
	}
	if got[1].Artist != "甲 / 乙" {
		t.Fatalf("多歌手应换成「 / 」分隔：%+v", got[1])
	}
	if got[0].Source != LabelKuwo {
		t.Fatalf("来源应为酷我音乐：%+v", got[0])
	}
	if !got[0].HasSync {
		t.Fatalf("酷我候选必须标记 HasSync，否则会被 search 路径过滤：%+v", got[0])
	}
}

func TestKuwoLyricLRCAndVIP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("musicId") {
		case "126543":
			_, _ = w.Write([]byte(`{"status":200,"data":{"lrclist":[
				{"time":"0.0","lineLyric":"童话 - 光良"},
				{"time":"4.6","lineLyric":"忘了有多久"},
				{"time":"65.25","lineLyric":"第二分钟"}
			]}}`))
		default:
			_, _ = w.Write([]byte(`{"status":301,"data":null,"msg":"音乐查询失败"}`))
		}
	}))
	defer srv.Close()
	withKuwoEndpoints(t, srv.URL)

	on := runtimeFromObj(map[string]any{"providers": map[string]any{"kuwo": true}})
	text, err := kuwoLyricEx(on, "MUSIC_126543")
	if err != nil {
		t.Fatalf("取歌词不该报错：%v", err)
	}
	want := "[00:00.00]童话 - 光良\n[00:04.60]忘了有多久\n[01:05.25]第二分钟"
	if text != want {
		t.Fatalf("LRC 拼装错误：\n%q\nwant\n%q", text, want)
	}
	// 非成功业务状态不能冒充「平台没有歌词」，返回错误让上层可重试/记录失败
	if got, err := kuwoLyricEx(on, "126544"); got != "" || err == nil {
		t.Fatalf("301 应返回错误：%q %v", got, err)
	}
	// 关闭平台后连请求都不该发生
	cfg := runtimeFromObj(map[string]any{"providers": map[string]any{"kuwo": false}})
	if got, err := kuwoLyricEx(cfg, "126543"); got != "" || err != nil {
		t.Fatalf("关闭平台后应直接返回空：%q %v", got, err)
	}
	if got := searchKuwo(cfg, model.Track{Title: "童话"}, 3); got != nil {
		t.Fatalf("关闭平台后检索应为空：%+v", got)
	}
}

func TestKuwoLyricBusinessStatusRecordedInDiag(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":301,"data":null,"msg":"音乐查询失败"}`))
	}))
	defer srv.Close()
	withKuwoEndpoints(t, srv.URL)
	cfg := runtimeFromObj(map[string]any{"providers": map[string]any{"kuwo": true}}).WithDiag()
	if got, err := kuwoLyricEx(cfg, "MUSIC_126544"); got != "" || err == nil {
		t.Fatalf("301 应返回错误：%q %v", got, err)
	}
	errs, items := cfg.DiagSnapshotAndClear()
	if len(errs) != 1 || !strings.Contains(core.Str(errs[0]), "301") || len(items) != 1 {
		t.Fatalf("业务 status 301 应记入诊断且区分无版权：errs=%v items=%v", errs, items)
	}
}

// 坏 JSON 与非成功业务状态不能当成「平台没有歌词」，成功但无歌词行才返回空文本。
func TestKuwoLyricBadJSONAndStatusAreErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("musicId") {
		case "badjson":
			_, _ = w.Write([]byte(`not-json`))
		case "risk":
			_, _ = w.Write([]byte(`{"status":403,"data":null}`))
		default:
			_, _ = w.Write([]byte(`{"status":200,"data":{"lrclist":[]}}`))
		}
	}))
	defer srv.Close()
	withKuwoEndpoints(t, srv.URL)

	on := runtimeFromObj(map[string]any{"providers": map[string]any{"kuwo": true}})
	if got, err := kuwoLyricEx(on, "MUSIC_badjson"); got != "" || err == nil {
		t.Fatalf("坏 JSON 应返回错误：%q %v", got, err)
	}
	if got, err := kuwoLyricEx(on, "MUSIC_risk"); got != "" || err == nil {
		t.Fatalf("非成功业务状态应返回错误：%q %v", got, err)
	}
	if got, err := kuwoLyricEx(on, "MUSIC_empty"); got != "" || err != nil {
		t.Fatalf("成功但无歌词行应返回空文本 + nil：%q %v", got, err)
	}
}

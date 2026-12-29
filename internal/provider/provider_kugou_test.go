package provider

// 酷狗：检索解析、歌词两段式（krcs 找候选 -> lyrics 拿 base64）与私有标签清理。
// 用例把三个入口指到本地测试服务器，不联网。

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func withKugouEndpoints(t *testing.T, base string) {
	t.Helper()
	oldS, oldC, oldL := KugouSearchURL, KugouLyricSearchURL, KugouLyricURL
	KugouSearchURL, KugouLyricSearchURL, KugouLyricURL = base+"/search", base+"/krcs", base+"/download"
	t.Cleanup(func() { KugouSearchURL, KugouLyricSearchURL, KugouLyricURL = oldS, oldC, oldL })
}

func TestSearchKugouParsesInfo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("keyword") == "" {
			t.Errorf("检索词未带上：%s", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`{"status":1,"data":{"info":[
			{"songname":"童话","singername":"光良","album_name":"童话","duration":245,"hash":"aa11"},
			{"songname":"缺 hash","singername":"某人","duration":10},
			{"songname":"第三人","singername":"甲、乙","duration":88,"hash":"bb22"}
		]}}`))
	}))
	defer srv.Close()
	withKugouEndpoints(t, srv.URL)

	on := runtimeFromObj(map[string]any{"providers": map[string]any{"kugou": true}})
	got := searchKugou(on, model.Track{Title: "童话", Artist: "光良"}, 3)
	if len(got) != 2 {
		t.Fatalf("空 hash 应被跳过：%+v", got)
	}
	if got[0].ID != "aa11" || got[0].Title != "童话" || got[0].Duration != 245 {
		t.Fatalf("首条字段错误：%+v", got[0])
	}
	if got[1].Artist != "甲 / 乙" {
		t.Fatalf("顿号分隔的歌手应换成「 / 」：%+v", got[1])
	}
	if got[0].Source != LabelKugou {
		t.Fatalf("来源应为酷狗音乐：%+v", got[0])
	}
	if !got[0].HasSync {
		t.Fatalf("酷狗候选必须标记 HasSync，否则会被 search 路径过滤：%+v", got[0])
	}
}

// kugouLRCFixture 造一份带 BOM、CRLF 和酷狗私有标签的 LRC。
func kugouLRCFixture() string {
	raw := "\ufeff[id:$00000000]\r\n[ar:光良]\r\n[ti:童话]\r\n[hash:aa11]\r\n[total:245117]\r\n" +
		"[offset:0]\r\n[00:00.00]童话 - 光良\r\n[00:04.60]忘了有多久\r\n"
	return base64.StdEncoding.EncodeToString([]byte(raw))
}

func TestKugouLyricStripsPrivateTags(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/krcs":
			switch r.URL.Query().Get("hash") {
			case "aa11":
				_, _ = w.Write([]byte(`{"status":200,"candidates":[
					{"id":"191","accesskey":"KEY1","song":"童话","singer":"光良"},
					{"id":"","accesskey":"X"}
				]}`))
			default:
				_, _ = w.Write([]byte(`{"status":200,"candidates":[]}`))
			}
		case "/download":
			if r.URL.Query().Get("id") != "191" || r.URL.Query().Get("accesskey") != "KEY1" {
				t.Errorf("下载参数不对：%s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"status":200,"fmt":"lrc","content":"` + kugouLRCFixture() + `"}`))
		default:
			t.Errorf("意外请求：%s", r.URL.Path)
		}
	}))
	defer srv.Close()
	withKugouEndpoints(t, srv.URL)

	on := runtimeFromObj(map[string]any{"providers": map[string]any{"kugou": true}})
	text, err := kugouLyricEx(on, "aa11")
	if err != nil {
		t.Fatalf("取歌词不该报错：%v", err)
	}
	want := "[ar:光良]\n[ti:童话]\n[00:00.00]童话 - 光良\n[00:04.60]忘了有多久"
	if text != want {
		t.Fatalf("LRC 清理错误：\n%q\nwant\n%q", text, want)
	}
	// 没有候选 = 平台确实没有这份歌词：空文本 + nil，不当失败重试
	if got, err := kugouLyricEx(on, "cc33"); got != "" || err != nil {
		t.Fatalf("无候选应返回空文本 + nil：%q %v", got, err)
	}
	// 关闭平台后连请求都不该发生
	cfg := runtimeFromObj(map[string]any{"providers": map[string]any{"kugou": false}})
	if got, err := kugouLyricEx(cfg, "aa11"); got != "" || err != nil {
		t.Fatalf("关闭平台后应直接返回空：%q %v", got, err)
	}
	if got := searchKugou(cfg, model.Track{Title: "童话"}, 3); got != nil {
		t.Fatalf("关闭平台后检索应为空：%+v", got)
	}
}

// 坏 JSON 与风控/非 200 业务状态必须返回错误（上层可重试），
// 只有成功状态下的空内容才表示「平台确实没有歌词」。
func TestKugouLyricBadJSONAndStatusAreErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/krcs":
			h := r.URL.Query().Get("hash")
			_, _ = w.Write([]byte(`{"status":200,"candidates":[{"id":"` + h + `","accesskey":"K"}]}`))
		case "/download":
			switch r.URL.Query().Get("id") {
			case "badjson":
				_, _ = w.Write([]byte(`not-json`))
			case "risk":
				_, _ = w.Write([]byte(`{"status":403,"content":""}`))
			default:
				_, _ = w.Write([]byte(`{"status":200,"content":""}`))
			}
		}
	}))
	defer srv.Close()
	withKugouEndpoints(t, srv.URL)

	on := runtimeFromObj(map[string]any{"providers": map[string]any{"kugou": true}})
	if got, err := kugouLyricEx(on, "badjson"); got != "" || err == nil {
		t.Fatalf("坏 JSON 应返回错误：%q %v", got, err)
	}
	if got, err := kugouLyricEx(on, "risk"); got != "" || err == nil {
		t.Fatalf("非 200 业务状态应返回错误：%q %v", got, err)
	}
	if got, err := kugouLyricEx(on, "ok"); got != "" || err != nil {
		t.Fatalf("成功但空内容应返回空文本 + nil：%q %v", got, err)
	}
}

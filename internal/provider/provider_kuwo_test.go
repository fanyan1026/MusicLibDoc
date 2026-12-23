package provider

// 酷我：检索解析、LRC 拼装、VIP 限制（status 301）按「没有歌词」处理。
// 用例把两个入口指到本地测试服务器，不联网。

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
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

	got := searchKuwo(Obj{}, Obj{"title": "童话", "artist": "光良"}, 3)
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

	text, err := kuwoLyricEx(Obj{}, "MUSIC_126543")
	if err != nil {
		t.Fatalf("取歌词不该报错：%v", err)
	}
	want := "[00:00.00]童话 - 光良\n[00:04.60]忘了有多久\n[01:05.25]第二分钟"
	if text != want {
		t.Fatalf("LRC 拼装错误：\n%q\nwant\n%q", text, want)
	}
	// VIP/版权限制：空文本 + nil，让上层按「平台没有」而不是「网络失败」处理
	if got, err := kuwoLyricEx(Obj{}, "126544"); got != "" || err != nil {
		t.Fatalf("301 应返回空文本 + nil：%q %v", got, err)
	}
	// 关闭平台后连请求都不该发生
	cfg := Obj{"providers": Obj{"kuwo": false}}
	if got, err := kuwoLyricEx(cfg, "126543"); got != "" || err != nil {
		t.Fatalf("关闭平台后应直接返回空：%q %v", got, err)
	}
	if got := searchKuwo(cfg, Obj{"title": "童话"}, 3); got != nil {
		t.Fatalf("关闭平台后检索应为空：%+v", got)
	}
}

func TestKuwoLyricBusinessStatusRecordedInDiag(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":301,"data":null,"msg":"音乐查询失败"}`))
	}))
	defer srv.Close()
	withKuwoEndpoints(t, srv.URL)
	cfg := Obj{"providers": Obj{"kuwo": true}, "_diag": &searchDiag{}}
	if got, err := kuwoLyricEx(cfg, "MUSIC_126544"); got != "" || err != nil {
		t.Fatalf("301 仍应返回空文本 + nil：%q %v", got, err)
	}
	errs, items := DiagSnapshotAndClear(cfg)
	if len(errs) != 1 || !strings.Contains(core.Str(errs[0]), "301") || len(items) != 1 {
		t.Fatalf("业务 status 301 应记入诊断且区分无版权：errs=%v items=%v", errs, items)
	}
}

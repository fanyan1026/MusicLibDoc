package httpapi

// 平台探测与网络探测都只收 POST（r22 P2-09）。
//
// 这两个接口会并发出网打歌词平台/探测端口：以前挂在 GET 上，管理员浏览器打开
// 一张 <img src="…/api/sources?probe=1"> 就能被恶意页面借刀发起，还能把
// album_versions 队列堆到上限。现在 GET 在路由层或处理器里直接 405。

import (
	"net/http"
	"testing"
)

func TestSourcesProbeRejectsGet(t *testing.T) {
	rec := serveAdmin(t, http.MethodGet, "/api/sources?probe=1", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET ?probe=1 应 405，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if allow := rec.Header().Get("Allow"); allow != http.MethodPost {
		t.Fatalf("405 必须带 Allow: POST，实际 %q", allow)
	}
	if code := decodeErrCode(t, rec); code != "probe_requires_post" {
		t.Fatalf("错误码应为 probe_requires_post，实际 %q", code)
	}
}

func TestSourcesProbeRejectsViewerAndAnon(t *testing.T) {
	if rec := viewerPost(t, "/api/sources/probe"); rec.Code != http.StatusForbidden {
		t.Fatalf("只读访客探测平台应 403，实际 %d：%s", rec.Code, rec.Body.String())
	} else if code := decodeErrCode(t, rec); code != "viewer_forbidden" {
		t.Fatalf("code 应为 viewer_forbidden，实际 %q", code)
	}
	if rec := anonPost(t, "/api/sources/probe"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("匿名探测平台应 401，实际 %d：%s", rec.Code, rec.Body.String())
	}
}

package httpapi

// 只读接口的路径脱敏与 ETag 用户维度回归。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func viewerReq(uid string, admin bool) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/api/organize/preview", nil)
	r = r.WithContext(context.WithValue(r.Context(), gatewayCtxKey{}, true))
	if uid != "" {
		r.Header.Set("X-Trim-Userid", uid)
	}
	if admin {
		r.Header.Set("X-Trim-Isadmin", "1")
	}
	return r
}

func TestViewerPathRedaction(t *testing.T) {
	viewer := viewerReq("1000", false)
	if got := viewerPath(viewer, "/vol1/1000/音乐/华语/周杰伦/2005 - 十一月的萧邦/09 - 发如雪.flac"); got != "09 - 发如雪.flac" {
		t.Fatalf("访客应只拿到文件名，实际 %q", got)
	}
	if got := viewerPath(viewer, ""); got != "" {
		t.Fatalf("空路径不该被变成 %q", got)
	}
	admin := viewerReq("1000", true)
	full := "/vol1/1000/音乐/a.flac"
	if got := viewerPath(admin, full); got != full {
		t.Fatalf("管理员应拿到完整路径，实际 %q", got)
	}
	local := httptest.NewRequest(http.MethodGet, "/api/organize/preview", nil)
	if got := viewerPath(local, full); got != full {
		t.Fatalf("本机直连应拿到完整路径，实际 %q", got)
	}
}

func TestMaskViewerPaths(t *testing.T) {
	viewer := viewerReq("1000", false)
	o := core.Obj{"src": "/inbox/a.flac", "dst": "/lib/b.flac", "dir": "/lib/album", "name": "b.flac"}
	got := maskViewerPaths(viewer, o, "src", "dst", "dir")
	if got["src"] != "a.flac" || got["dst"] != "b.flac" || got["dir"] != "album" {
		t.Fatalf("路径字段未脱敏：%v", got)
	}
	if got["name"] != "b.flac" {
		t.Fatal("非路径字段不该被改动")
	}
	if o["src"] != "/inbox/a.flac" {
		t.Fatal("脱敏不能就地改写入参，否则缓存视图会被永久污染")
	}

	admin := core.Obj{"src": "/inbox/a.flac", "dst": "/lib/b.flac"}
	if got := maskViewerPaths(viewerReq("1000", true), admin, "src", "dst"); got["src"] != "/inbox/a.flac" {
		t.Fatal("管理员不该被脱敏")
	}
}

func TestETagUserDimension(t *testing.T) {
	if got := etagUser(viewerReq("1001", false)); got != "u1001" {
		t.Fatalf("网关用户应带用户维度，实际 %q", got)
	}
	if got := etagUser(viewerReq("1001", true)); got != "u1001" {
		t.Fatalf("管理员也应按用户区分，实际 %q", got)
	}
	if got := etagUser(httptest.NewRequest(http.MethodGet, "/api/tracks", nil)); got != "" {
		t.Fatalf("本机直连不应带用户维度，实际 %q", got)
	}
}

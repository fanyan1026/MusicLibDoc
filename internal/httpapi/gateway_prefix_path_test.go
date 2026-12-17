package httpapi

// 网关前缀中间件的路径测试。
//
// 飞牛网关既可能保留完整前缀转发，也可能剥掉前缀直接转 /：两条路径都要能命中
// 路由；同时站内跳转必须补回前缀，否则用户会被 302 到网关外的地址。

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWithGatewayPrefixRouting(t *testing.T) {
	var gotPath, gotRaw, gotUser string
	var gotGateway bool
	h := WithGatewayPrefix(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotRaw = r.URL.Path, r.URL.RawPath
		gotUser = r.Header.Get("X-Trim-Userid")
		v, ok := r.Context().Value(gatewayCtxKey{}).(bool)
		gotGateway = ok && v
		_, _ = io.WriteString(w, "ok")
	}), "/app/music/")

	// 1) 带前缀：剥掉后交给下游，并打上网关标记。
	req := httptest.NewRequest(http.MethodGet, "/app/music/api/status", nil)
	req.Header.Set("X-Trim-Userid", "1000")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.String() != "ok" {
		t.Fatalf("带前缀应命中下游：%d %q", rec.Code, rec.Body.String())
	}
	if gotPath != "/api/status" || gotRaw != "" {
		t.Fatalf("下游应看到剥离前缀的路径：%q raw=%q", gotPath, gotRaw)
	}
	if !gotGateway || gotUser != "1000" {
		t.Fatalf("应把网关身份放进 context 并透传用户头：%v %q", gotGateway, gotUser)
	}

	// 2) 不带前缀（代理已剥掉）：原样转发。
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/status", nil))
	if gotPath != "/api/status" {
		t.Fatalf("无前缀应原样转发，实际 %q", gotPath)
	}

	// 3) 空路径按根处理，不能 panic。
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("根路径应正常处理，实际 %d", rec.Code)
	}

	// 4) 恰好等于前缀（不带尾斜杠）：重定向到带斜杠，避免相对路径解析错。
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/app/music", nil))
	if rec.Code != http.StatusTemporaryRedirect {
		t.Fatalf("前缀本身应 307，实际 %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/app/music/" {
		t.Fatalf("应补尾斜杠，实际 %q", loc)
	}

	// 5) 同名前缀下的其他应用路径：本应用要明确 404，不能抢别人的请求。
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/app/other", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("其他 /app 路径应 404，实际 %d", rec.Code)
	}
	// 带本应用前缀的 /app 请求则属于本应用，正常转发。
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/app/music/app/x", nil))
	if gotPath != "/app/x" {
		t.Fatalf("带前缀的 /app 路径应转发并剥离前缀，实际 %q", gotPath)
	}
}

// 站内跳转要补前缀且幂等；绝对地址/协议相对地址/已带前缀的都不能改写。
func TestGatewayLocationRewrite(t *testing.T) {
	cases := []struct {
		name string
		loc  string
		want string
	}{
		{"站内绝对路径", "/api/next", "/app/music/api/next"},
		{"已带前缀", "/app/music/api/next", "/app/music/api/next"},
		{"外站绝对地址", "https://example.com/x", "https://example.com/x"},
		{"协议相对地址", "//cdn/x", "//cdn/x"},
		{"空地址", "", ""},
	}
	for _, c := range cases {
		base := httptest.NewRecorder()
		w := &gatewayLocationWriter{ResponseWriter: base, prefix: "/app/music"}
		if c.loc != "" {
			w.Header().Set("Location", c.loc)
		}
		w.WriteHeader(http.StatusFound)
		if got := base.Header().Get("Location"); got != c.want {
			t.Errorf("%s: Location=%q，应为 %q", c.name, got, c.want)
		}
	}

	// 隐式 200（先设 Location 再 Write）也要补前缀，且只补一次。
	base := httptest.NewRecorder()
	w := &gatewayLocationWriter{ResponseWriter: base, prefix: "/app/music"}
	w.Header().Set("Location", "/api/x")
	n, err := w.Write([]byte("hi"))
	if err != nil || n != 2 {
		t.Fatalf("Write 应透传：%d %v", n, err)
	}
	if loc := base.Header().Get("Location"); loc != "/app/music/api/x" {
		t.Fatalf("隐式 200 也应补前缀，实际 %q", loc)
	}
	_, _ = w.Write([]byte("!"))
	if loc := base.Header().Get("Location"); loc != "/app/music/api/x" {
		t.Fatalf("重复写不能叠加前缀，实际 %q", loc)
	}

	// ReadFrom / Flush 透传：包装后不能丢 ReaderFrom 与 Flusher。
	base = httptest.NewRecorder()
	w = &gatewayLocationWriter{ResponseWriter: base, prefix: "/p"}
	if n, err := w.ReadFrom(strings.NewReader("abcd")); n != 4 || err != nil || base.Body.String() != "abcd" {
		t.Fatalf("ReadFrom 应透传：%d %v %q", n, err, base.Body.String())
	}
	w.Flush()

	// 底层不支持 ReaderFrom 时退回 io.Copy。
	plain := &plainWriter{header: http.Header{}, body: &bytes.Buffer{}}
	w = &gatewayLocationWriter{ResponseWriter: plain, prefix: "/p"}
	if n, err := w.ReadFrom(strings.NewReader("xyz")); n != 3 || err != nil || plain.body.String() != "xyz" {
		t.Fatalf("底层无 ReaderFrom 时应 io.Copy：%d %v %q", n, err, plain.body.String())
	}
	if fixed := plain.header.Get("Location"); fixed != "" {
		t.Fatalf("没有 Location 时不应写入：%q", fixed)
	}
}

// plainWriter 故意不实现 ReaderFrom/Flusher，用来验证退回分支。
type plainWriter struct {
	header http.Header
	body   *bytes.Buffer
}

func (p *plainWriter) Header() http.Header         { return p.header }
func (p *plainWriter) Write(b []byte) (int, error) { return p.body.Write(b) }
func (p *plainWriter) WriteHeader(int)             {}

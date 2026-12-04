package httpapi

import (
	"context"
	"net/http"
	"strings"
)

func (w *gatewayLocationWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *gatewayLocationWriter) WriteHeader(code int) {
	if loc := w.Header().Get("Location"); strings.HasPrefix(loc, "/") && !strings.HasPrefix(loc, "//") &&
		loc != w.prefix && !strings.HasPrefix(loc, w.prefix+"/") {
		w.Header().Set("Location", w.prefix+loc)
	}
	w.ResponseWriter.WriteHeader(code)
}

// WithGatewayPrefix 兼容飞牛保留完整网关前缀、或代理剥掉前缀后直接转发 / 两种形态。
// Socket 只有 root 可连，因此这里放宽路径不会绕过网关鉴权；同时把网关注入的
// 用户身份放进 context。
func WithGatewayPrefix(h http.Handler, prefix string) http.Handler {
	prefix = strings.TrimRight(prefix, "/")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if p == "" {
			p = "/"
		}
		stripped := p
		if p == prefix {
			http.Redirect(w, r, prefix+"/", http.StatusTemporaryRedirect)
			return
		}
		if strings.HasPrefix(p, prefix+"/") {
			stripped = strings.TrimPrefix(p, prefix)
		}
		// 其他 /app/ 路径不是本应用，明确 404；根路径与 /api 允许无前缀转发。
		if stripped == p && (p == "/app" || strings.HasPrefix(p, "/app/")) {
			http.NotFound(w, r)
			return
		}
		r2 := r.Clone(r.Context())
		r2.URL.Path = stripped
		r2.URL.RawPath = ""
		r2 = r2.WithContext(context.WithValue(r2.Context(), gatewayCtxKey{}, true))
		h.ServeHTTP(&gatewayLocationWriter{ResponseWriter: w, prefix: prefix}, r2)
	})
}

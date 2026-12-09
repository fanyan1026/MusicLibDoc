package httpapi

import (
	"context"
	"io"
	"net/http"
	"strings"
)

func (w *gatewayLocationWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// fixLocation 给站内跳转补上网关前缀。WriteHeader 与 Write 都调：后者覆盖
// 「先 Header().Set("Location") 再隐式写 200」的 handler（http.Redirect 走
// WriteHeader，但自定义跳转不一定）。幂等，重复调用不会叠加前缀。
func (w *gatewayLocationWriter) fixLocation() {
	loc := w.Header().Get("Location")
	if loc == "" {
		return
	}
	if strings.HasPrefix(loc, "/") && !strings.HasPrefix(loc, "//") &&
		loc != w.prefix && !strings.HasPrefix(loc, w.prefix+"/") {
		w.Header().Set("Location", w.prefix+loc)
	}
}

func (w *gatewayLocationWriter) WriteHeader(code int) {
	w.fixLocation()
	w.ResponseWriter.WriteHeader(code)
}

func (w *gatewayLocationWriter) Write(p []byte) (int, error) {
	w.fixLocation()
	return w.ResponseWriter.Write(p)
}

// ReadFrom 透传给底层：http.ServeContent 在包装器上找不到 ReaderFrom 就退回
// 用户态拷贝，试听/下载这类大文件会多一次内存往返（Linux 上原本走 sendfile）。
func (w *gatewayLocationWriter) ReadFrom(src io.Reader) (int64, error) {
	w.fixLocation()
	if rf, ok := w.ResponseWriter.(io.ReaderFrom); ok {
		return rf.ReadFrom(src)
	}
	return io.Copy(w.ResponseWriter, src)
}

// Flush 透传给底层，避免包装后丢失 Flusher（SSE / 流式响应会被整段缓冲）。
func (w *gatewayLocationWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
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

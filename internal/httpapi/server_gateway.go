package httpapi

// 网关形态适配：前缀剥离、Location 补前缀、访客只读路径脱敏。

import (
	"context"
	"io"
	"net/http"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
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
// 信任边界来自网关转发链路与 Unix Socket 文件权限（2.3.06 起按 run-as: package 以
// 应用账号运行，socket 0600 归应用账号，不再是“只有 root 可连”）；这里只做前缀兼容
// 与身份上下文注入，不改变各接口自身的登录鉴权和访客 ACL。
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

// viewerPath 对网关只读访客只保留路径最后一段；管理员/本机登录原样返回。
// 空路径保持为空，避免把 "" 变成 "."。取 Base 走 pathBaseName：Linux 上
// filepath.Base 不认 `\`，Windows 路径会原样漏出去。
func viewerPath(r *http.Request, p string) string {
	return app.ViewerPath(GatewayViewer(r), p)
}

// viewerDetailParams 给只读访客的错误响应构造不含底层错误与绝对路径的 params。
// 固定只带 detail_code=internal_error，由前端按 detail.<code> 本地化通用说明；
// 模板需要 {detail}/{detail_text} 时由 trApiParams 用 detail_code 填充。
func viewerDetailParams(params model.NoteParams) model.NoteParams {
	out := model.NoteParams{"detail_code": core.InternalDetailCode}
	for k, v := range params {
		out[k] = v
	}
	return out
}

// maskViewerPaths 返回脱敏后的**新对象**，不再就地修改入参。
//
// 就地改写的安全性全靠「调用方传进来的是副本」这条注释；一旦某个接口把缓存
// 视图对象直接传进来（曲库视图、organize 预览都有缓存化的趋势），管理员后续
// 请求就会看到被脱敏成 basename 的路径。改成返回副本，把约束写进签名里。
// 只做一层浅拷贝即可：这里只会改顶层的字符串字段，不会碰嵌套结构。
func maskViewerPaths(r *http.Request, o map[string]any, keys ...string) map[string]any {
	if o == nil {
		return nil
	}
	if !GatewayViewer(r) {
		return o
	}
	out := make(map[string]any, len(o))
	for k, v := range o {
		out[k] = v
	}
	for _, k := range keys {
		if s, ok := out[k].(string); ok {
			out[k] = viewerPath(r, s)
		}
	}
	return out
}

// etagUser 给缓存 ETag 提供「用户维度」后缀。
//
// 现在 /api/library、/api/tracks 只区分访客/管理员，不做逐用户过滤，所以同角色
// 内容一致；但一旦改成按 X-Trim-Userid 过滤，ETag 不带用户 ID 就会让同一浏览器
// 换账号后命中旧 304。提前把身份编进去，比事后补丁安全：内容相同只是少复用缓存，
// 内容不同时绝不会串号。没有网关身份（本机直连）返回空串，保持原来的标签。
func etagUser(r *http.Request) string {
	id, ok := gatewayIdentity(r)
	if !ok || id.UserID == "" {
		return ""
	}
	return "u" + id.UserID
}

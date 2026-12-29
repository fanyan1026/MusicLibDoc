package httpapi

// HTTP 协议工具：JSON 响应与缓存头、错误码响应、请求体解码（含大小上限）、CSV 单元。
// 静态资源 ETag 见 server_static_hash.go，曲库统计见 server_stats.go。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

func WriteJSON(w http.ResponseWriter, code int, v interface{}) {
	httpkit.WriteJSON(w, code, v)
}

// encodeJSONBody 把响应编码成字节：编码失败时不发出任何半截正文。
func encodeJSONBody(v interface{}) ([]byte, error) {
	return httpkit.EncodeJSONBody(v)
}

// weakETag / ifNoneMatch / contentTag 与可缓存 JSON 响应统一由 httpkit 实现，
// 这里保留包内别名，避免各 handler 和测试直接依赖协议细节所在包。
func weakETag(parts ...string) string { return httpkit.WeakETag(parts...) }

func ifNoneMatch(header, etag string) bool { return httpkit.IfNoneMatch(header, etag) }

// boolMark 把布尔维度（只读访客与否）编进 ETag，避免两种身份的响应共用标签。
func boolMark(v bool) string {
	if v {
		return "v"
	}
	return "u"
}

// errorResponse 是统一错误响应体；类型与编码规则由 httpkit 统一维护，
// httpapi 保留别名供本包测试与旧引用使用。
type errorResponse = httpkit.ErrorResponse

// WriteErrC 保留包内入口，错误响应体与 params 归一化规则统一由 httpkit 实现。
func WriteErrC(w http.ResponseWriter, status int, code, msg string, params any) {
	httpkit.WriteErrC(w, status, code, msg, params)
}

// WriteErrE 保留包内入口，优先使用领域错误自带的 code/params。
func WriteErrE(w http.ResponseWriter, status int, err error, fallbackCode string) {
	httpkit.WriteErrE(w, status, err, fallbackCode)
}

// tagDetail 保留 HTTP 侧入口，规则在 app 层统一维护。
func tagDetail(err error) app.TagEditFailParams { return app.TagDetail(err) }

// causeDetail 把底层 DetailError 的稳定码带进 params.detail_code；调用方保留
// 自己的外层 code（例如 lyrics_write_failed），只把「为什么失败」交给前端本地化。
func causeDetail(err error) model.NoteParams {
	return model.NoteParams(core.DetailParams(err))
}

const MaxRequestBodyBytes = 4 << 20

// MaxCoverBodyBytes 放宽给「带内嵌封面 data URL」的标签编辑端点：
// media.CoverEmbedMax = 12MB 原图，base64 后膨胀 4/3 ≈ 16MB，再加 JSON 其余
// 字段，24MiB 才能让「前端承诺 12MB」真实可达；普通 4MiB 限流不变。
const MaxCoverBodyBytes = 24 << 20

// RequestBody 是 HTTP JSON 对象请求体的传输层容器：各端点字段差异大，
// 由 handler 按路由解析成类型化命令；业务层不接收该类型。
type RequestBody map[string]any

func ReadBody(r *http.Request) (RequestBody, int, error) {
	return ReadBodyWithLimit(r, MaxRequestBodyBytes)
}

// ReadBodyWithLimit 同 ReadBody，但按调用方传入的限额读取。超限统一按 413 拒绝。
func ReadBodyWithLimit(r *http.Request, max int64) (RequestBody, int, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, max+1))
	if err != nil {
		return nil, http.StatusBadRequest, core.NewAppError("body_read_failed", "读取请求体失败", model.NoteParams{"detail": err.Error()})
	}
	if len(body) > int(max) {
		return nil, http.StatusRequestEntityTooLarge, core.NewAppError("body_too_large", fmt.Sprintf("请求体不能超过 %d MiB", max>>20), model.NoteParams{"limit_mb": max >> 20})
	}
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return RequestBody{}, 0, nil
	}
	var out RequestBody
	if err := json.Unmarshal(body, &out); err != nil || out == nil {
		detail := "null"
		if err != nil {
			detail = err.Error()
		}
		return nil, http.StatusBadRequest, core.NewAppError("body_invalid_json", "请求体必须是一个有效的 JSON 对象，且不能包含尾随数据", model.NoteParams{"detail": detail})
	}
	return out, 0, nil
}

// readBody 把请求体解码为返回值式 handler 可返回的结构化错误；
// 错误码、状态码与旧 ReadBodyOrReject 保持完全一致。
func readBody(r *http.Request) (RequestBody, error) {
	return readBodyLimit(r, MaxRequestBodyBytes)
}

func readBodyLimit(r *http.Request, max int64) (RequestBody, error) {
	body, status, err := ReadBodyWithLimit(r, max)
	if err != nil {
		return nil, httpkit.HandlerErrorFrom(status, err, "bad_request")
	}
	return body, nil
}

func ReadBodyOrReject(w http.ResponseWriter, r *http.Request) (RequestBody, bool) {
	body, err := readBody(r)
	if err != nil {
		httpkit.WriteHandlerError(w, err)
		return nil, false
	}
	return body, true
}

// ReadBodyOrRejectLimit 同 ReadBodyOrReject，用于带封面 data URL 的端点。
func ReadBodyOrRejectLimit(w http.ResponseWriter, r *http.Request, max int64) (RequestBody, bool) {
	body, err := readBodyLimit(r, max)
	if err != nil {
		httpkit.WriteHandlerError(w, err)
		return nil, false
	}
	return body, true
}

// SameStringList 比较两份字符串列表是否包含同样的行（顺序无关）。
// 用于判断设置页送来的 artist_aliases 是否真的变化，避免无谓地重置曲库视图缓存。
func SameStringList(a, b interface{}) bool {
	count := map[string]int{}
	for _, s := range core.ParseStringList(a) {
		s = strings.TrimSpace(s)
		if s != "" {
			count[s]++
		}
	}
	for _, s := range core.ParseStringList(b) {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		count[s]--
		if count[s] < 0 {
			return false
		}
	}
	for _, n := range count {
		if n != 0 {
			return false
		}
	}
	return true
}

func TrackHasInfo(t model.Track) bool {
	for _, i := range scan.IssueList(t.Obj()) {
		if core.Str(i["level"]) == "info" {
			return true
		}
	}
	return false
}

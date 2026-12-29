package httpkit

import (
	"errors"
	"net/http"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// Response 是返回值式 JSON handler 的待写响应。Status 为 0 按 200；Body
// 由 WriteJSON 统一编码，Header 在写出前应用到 ResponseWriter。
// CacheKey 有效（由 NewCacheKey 构造）时改用 WriteJSONCacheable：按命名空间
// 与调用方内容维度生成 ETag 并支持条件 304；只用于可重复读取的派生视图
// （曲库、曲目列表等），写接口不要设置。
type Response struct {
	Status   int
	Header   http.Header
	Body     any
	CacheKey CacheKey
}

// HandlerError 是返回值式 handler 的结构化错误；Header 用于需要在错误响应
// 上附加的协议头（例如 405 的 Allow）。Status 为 0 按 500。
type HandlerError struct {
	Status  int
	Code    string
	Message string
	Params  any
	Header  http.Header
}

func (e *HandlerError) Error() string { return e.Message }

// NewHandlerError 构造结构化 handler 错误。
func NewHandlerError(status int, code, message string, params any) *HandlerError {
	return &HandlerError{Status: status, Code: code, Message: message, Params: params}
}

// WithHeader 在错误响应上附加一个响应头，返回自身便于链式调用。
func (e *HandlerError) WithHeader(key, value string) *HandlerError {
	if e.Header == nil {
		e.Header = make(http.Header)
	}
	e.Header.Set(key, value)
	return e
}

// ErrAborted 表示客户端已取消请求，handler 无需再写任何响应。
var ErrAborted = errors.New("httpkit: response aborted")

// HandlerFunc 返回待写出的 JSON 响应或错误，不直接操作 ResponseWriter。
// 复杂流式响应（音频、静态文件）仍可使用标准 http.HandlerFunc。
type HandlerFunc func(r *http.Request) (Response, error)

// Handle 把返回值式 handler 包成标准 http.HandlerFunc：成功统一写 JSON，
// *HandlerError 写统一错误响应并附带其响应头，ErrAborted 直接结束不写响应，
// 其余错误按 internal_error 兜底。
func Handle(h HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		res, err := h(r)
		if err != nil {
			if errors.Is(err, ErrAborted) {
				return
			}
			WriteHandlerError(w, err)
			return
		}
		status := res.Status
		if status <= 0 {
			status = http.StatusOK
		}
		applyHeader(w, res.Header)
		if res.CacheKey.Valid() {
			WriteJSONCacheable(w, r, status, res.Body, res.CacheKey)
			return
		}
		WriteJSON(w, status, res.Body)
	}
}

// HandlerErrorFrom 把领域错误转成返回值式 handler 的结构化错误：优先使用
// AppError 自带的 code/params，其余错误退回 fallbackCode 并把原文放进 detail。
// 与 WriteErrE 共用同一套分类口径。
func HandlerErrorFrom(status int, err error, fallbackCode string) *HandlerError {
	if ae, ok := core.AppErrorOf(err); ok {
		return &HandlerError{Status: status, Code: ae.Code, Message: ae.Error(), Params: ae.Params}
	}
	msg := err.Error()
	return &HandlerError{Status: status, Code: fallbackCode, Message: msg, Params: model.NoteParams{"detail": msg}}
}

// WriteHandlerError 把任意错误按统一错误协议写回。*HandlerError 保留状态码、
// code、params 与 Header；其余错误按 internal_error 兜底。
func WriteHandlerError(w http.ResponseWriter, err error) {
	var he *HandlerError
	if errors.As(err, &he) {
		status := he.Status
		if status <= 0 {
			status = http.StatusInternalServerError
		}
		code := he.Code
		if code == "" {
			code = "internal_error"
		}
		applyHeader(w, he.Header)
		WriteErrC(w, status, code, he.Message, he.Params)
		return
	}
	WriteErrE(w, http.StatusInternalServerError, err, "internal_error")
}

func applyHeader(w http.ResponseWriter, h http.Header) {
	for key, values := range h {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
}

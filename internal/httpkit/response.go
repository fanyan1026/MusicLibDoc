package httpkit

import (
	"bytes"
	"encoding/json"
	"net/http"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// EncodeJSONBody 把响应编码成字节：编码失败时不发出任何半截正文。
func EncodeJSONBody(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// WriteJSON 写 no-store 的 JSON 响应。
func WriteJSON(w http.ResponseWriter, code int, v any) {
	WriteJSONWithCacheControl(w, code, v, "no-store")
}

// WriteJSONWithCacheControl 写指定 Cache-Control 的 JSON 响应。
func WriteJSONWithCacheControl(w http.ResponseWriter, code int, v any, cacheControl string) {
	body, err := EncodeJSONBody(v)
	if err != nil {
		code = http.StatusInternalServerError
		body, _ = EncodeJSONBody(ErrorResponse{
			OK: false, Error: "响应序列化失败", Message: "响应序列化失败：" + err.Error(),
			Code: "response_encode_failed", Params: core.DetailTextParams(err.Error()),
		})
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", cacheControl)
	w.WriteHeader(code)
	_, _ = w.Write(body) // #nosec G705 -- 响应已被 JSON 编码，Content-Type 为 application/json
}

// ErrorResponse 是统一错误响应体。Params 仅在确实有内容时输出，保持旧协议。
// Kind 是「界面怎么处理」的分类（transient/manual/fatal），与 Code 并列；
// 未登记分类的码不输出该字段，前端据此仍按 code 走原有分支。
type ErrorResponse struct {
	OK      bool   `json:"ok"`
	Error   string `json:"error"`
	Message string `json:"message"`
	Code    string `json:"code"`
	Kind    string `json:"kind,omitempty"`
	Params  any    `json:"params,omitempty"`
}

// WriteErrC 在保留中文 error/message 兼容字段的同时给出稳定 code 和参数，
// 前端据此做本地化；老客户端仍可直接显示中文兜底。
// 所有错误响应都必须带 code；不再提供只写中文的 WriteErr，避免新代码绕过本地化。
func WriteErrC(w http.ResponseWriter, status int, code, msg string, params any) {
	resp := ErrorResponse{OK: false, Error: msg, Message: msg, Code: code}
	// kind 只对已复核过语义的错误码输出：它决定界面给不给「重试」，
	// 猜测分类比不给更糟，未登记的码保持旧行为（只看 code）。
	if kind, ok := core.ErrKindOf(code); ok {
		resp.Kind = string(kind)
	}
	switch p := params.(type) {
	case nil:
	case app.TagEditFailParams:
		if p.Detail != "" && p.DetailCode == "" {
			p.DetailCode = core.InternalDetailCode
		}
		if p != (app.TagEditFailParams{}) {
			resp.Params = p
		}
	case map[string]any:
		p = core.EnsureDetailCode(p)
		if len(p) > 0 {
			resp.Params = p
		}
	case model.NoteParams:
		cleaned := model.NoteParams(core.EnsureDetailCode(map[string]any(p)))
		if len(cleaned) > 0 {
			resp.Params = cleaned
		}
	case json.RawMessage:
		if len(p) > 0 {
			resp.Params = p
		}
	default:
		resp.Params = p
	}
	WriteJSON(w, status, resp)
}

// WriteErrE 优先使用领域错误自带的 code/params；没有包装的错误退回
// fallbackCode，原文仍放在 message 和 params.detail 里供排查。
func WriteErrE(w http.ResponseWriter, status int, err error, fallbackCode string) {
	if ae, ok := core.AppErrorOf(err); ok {
		WriteErrC(w, status, ae.Code, ae.Error(), ae.Params)
		return
	}
	msg := err.Error()
	WriteErrC(w, status, fallbackCode, msg, model.NoteParams{"detail": msg})
}

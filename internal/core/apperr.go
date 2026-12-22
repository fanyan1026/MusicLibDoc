package core

import "errors"

// AppError 是带稳定错误码与参数的领域错误。中文 Msg 仍作为兜底给老客户端，
// 前端按 Code 查 @api/<code> 模板并用 Params 填充，不再依赖解析中文字符串。
type AppError struct {
	Code   string
	Msg    string
	Params map[string]any
}

func (e *AppError) Error() string { return e.Msg }

func NewAppError(code, msg string, params map[string]any) *AppError {
	return &AppError{Code: code, Msg: msg, Params: params}
}

// AppErrorOf 取出包装过的领域错误；调用方拿不到 code 时再用原文兜底。
func AppErrorOf(err error) (*AppError, bool) {
	var target *AppError
	if errors.As(err, &target) {
		return target, true
	}
	return nil, false
}

// DetailError 给「外层已有 API 错误码、只需要给明细原因一个稳定码」的场景用。
// 它保留原始错误文本与 %w 链，Error() 不额外加前缀，日志和老客户端看到的
// 仍是原来那句话；HTTP 层把 Code/Params 放进 params.detail_code。
type DetailError struct {
	Code   string
	Params map[string]any
	Err    error
}

func (e *DetailError) Error() string { return e.Err.Error() }

func (e *DetailError) Unwrap() error { return e.Err }

func NewDetailError(code string, err error, params map[string]any) *DetailError {
	return &DetailError{Code: code, Params: params, Err: err}
}

func DetailErrorOf(err error) (*DetailError, bool) {
	var target *DetailError
	if errors.As(err, &target) {
		return target, true
	}
	return nil, false
}

// InternalDetailCode 是没有更具体领域码时的安全兜底。原始错误仍保留在 detail，
// 英文界面显示通用说明，不把未经维护的中文底层错误直接漏给用户。
const InternalDetailCode = "internal_error"

// EnsureDetailCode 给带 detail 的错误参数补稳定码；已有领域码保持不变。
// 只在需要补码时复制 map，避免边界函数意外改写调用方仍在复用的参数。
func EnsureDetailCode(params map[string]any) map[string]any {
	if len(params) == 0 {
		return params
	}
	if _, ok := params["detail"]; !ok || Str(params["detail_code"]) != "" {
		return params
	}
	out := CopyObj(params)
	out["detail_code"] = InternalDetailCode
	return out
}

func DetailTextParams(detail string) map[string]any {
	return EnsureDetailCode(map[string]any{"detail": detail})
}

// DetailParams 保留外层事务文本，同时提取 DetailError 的明细码与参数。
// detail_reason 用于既有 @detail 模板区分外层结果和内层原因。
func DetailParams(err error) map[string]any {
	p := DetailTextParams(err.Error())
	if de, ok := DetailErrorOf(err); ok {
		p["detail_code"] = de.Code
		for k, v := range de.Params {
			if k == "detail" {
				if s := Str(v); s != "" && s != err.Error() {
					p["detail_reason"] = s
				}
				continue
			}
			p[k] = v
		}
		if de.Err != nil && de.Err.Error() != err.Error() {
			if _, exists := p["detail_reason"]; !exists {
				p["detail_reason"] = de.Err.Error()
			}
		}
	}
	return p
}

// WithDetail 在调用方已有参数上补充错误明细，不原地修改 params。
func WithDetail(params map[string]any, err error) map[string]any {
	out := WithDetailText(params, err.Error())
	if _, ok := DetailErrorOf(err); !ok {
		return out
	}
	for k, v := range DetailParams(err) {
		if k != "detail" {
			out[k] = v
		}
	}
	return out
}

func WithDetailText(params map[string]any, detail string) map[string]any {
	out := CopyObj(params)
	if out == nil {
		out = map[string]any{}
	}
	out["detail"] = detail
	return EnsureDetailCode(out)
}

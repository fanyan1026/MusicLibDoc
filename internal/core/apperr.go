package core

import "errors"

// AppError 是带稳定错误码与参数的领域错误。中文 Msg 仍作为兜底给老客户端，
// 前端按 Code 查 @api/<code> 模板并用 Params 填充，不再依赖解析中文字符串。
type AppError struct {
	Code   string
	Msg    string
	Params Obj
}

func (e *AppError) Error() string { return e.Msg }

func NewAppError(code, msg string, params Obj) *AppError {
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
	Params Obj
	Err    error
}

func (e *DetailError) Error() string { return e.Err.Error() }

func (e *DetailError) Unwrap() error { return e.Err }

func NewDetailError(code string, err error, params Obj) *DetailError {
	return &DetailError{Code: code, Params: params, Err: err}
}

func DetailErrorOf(err error) (*DetailError, bool) {
	var target *DetailError
	if errors.As(err, &target) {
		return target, true
	}
	return nil, false
}

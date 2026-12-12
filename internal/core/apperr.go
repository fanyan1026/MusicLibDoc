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

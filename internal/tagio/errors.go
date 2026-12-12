package tagio

// 标签读写的行为契约错误。业务层不再靠字符串判断失败类型：
// 格式不支持、字段不支持、值非法、读取失败、写入失败都带 Kind / Op /
// Format / Field，调用方可以据此决定报 400 还是 422、计 skipped 还是 failed。

import "errors"

type ErrorKind string

const (
	KindUnsupportedFormat ErrorKind = "unsupported_format"
	KindUnsupportedField  ErrorKind = "unsupported_field"
	KindInvalidValue      ErrorKind = "invalid_value"
	KindReadFailed        ErrorKind = "read_failed"
	KindWriteFailed       ErrorKind = "write_failed"
	KindIO                ErrorKind = "io"
	KindPartial           ErrorKind = "partial"
)

// Error 是一条带分类的标签操作错误。Message 保留原有中文文案，
// Cause 支持 errors.Is / errors.As 继续向下判断。
type Error struct {
	Kind    ErrorKind
	Op      string
	Format  string
	Field   string
	Message string
	Cause   error
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	return string(e.Kind)
}

func (e *Error) Unwrap() error { return e.Cause }

// KindOf 返回错误链上的契约分类；没有带分类时返回空串。
func KindOf(err error) ErrorKind {
	if e := AsError(err); e != nil {
		return e.Kind
	}
	return ""
}

// AsError 把错误链上的 *Error 取出来，便于读取 Format / Field。
func AsError(err error) *Error {
	var e *Error
	if errors.As(err, &e) {
		return e
	}
	return nil
}

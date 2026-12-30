// Package pathguard 收口路径解析原语，供不得直接调用 filepath.EvalSymlinks 的业务包使用。
package pathguard

import "path/filepath"

// ResolveSymlinks 返回路径解析全部符号链接后的真实路径；行为与 filepath.EvalSymlinks 一致。
func ResolveSymlinks(path string) (string, error) {
	return filepath.EvalSymlinks(path)
}

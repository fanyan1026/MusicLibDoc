// Package pathguard 收口路径解析原语，供不得直接调用 filepath.EvalSymlinks 的业务包使用。
// Windows 上统一用句柄最终路径同时展开符号链接、NTFS junction 与挂载点，
// 避免各处只判断 ModeSymlink 时漏掉 junction。
package pathguard

// ResolveSymlinks 返回路径解析全部符号链接与目录联接后的真实最终路径。
// 目标不存在时返回包装后的 fs.ErrNotExist；解析失败返回错误，调用方必须失败关闭。
func ResolveSymlinks(path string) (string, error) {
	return resolveSymlinks(path)
}

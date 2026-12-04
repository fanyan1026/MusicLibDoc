package store

// 音乐目录边界校验：判断某个路径是否落在配置的音乐目录内。
// 放在 store 是因为 main 与 internal/fix 都需要同一份实现，不能各复制一套。

import (
	"os"
	"path/filepath"
	"strings"
)

// resolveForCheck 把路径解析成绝对路径，并尽量展开符号链接。
func resolveForCheck(p string) (string, bool) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", false
	}
	// 目标文件可能还不存在（比如准备新建 .lrc）：解析父目录，再拼回文件名。
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(real), true
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return "", false
	}
	return filepath.Clean(filepath.Join(parent, filepath.Base(abs))), true
}

// SafeInside 判断路径是否在允许的音乐目录内（对应 Python app.py 的 _safe_inside）。
// 必须解析符号链接：NAS 音乐目录里常有软链，直接比较字面路径会让
// 「音乐目录内的软链」被误拒，或让「指向目录外的软链」被误放行。
func SafeInside(path string, dirs []string) bool {
	if path == "" || len(dirs) == 0 {
		return false
	}
	pa, ok := resolveForCheck(path)
	if !ok {
		return false
	}
	for _, d := range dirs {
		if strings.TrimSpace(d) == "" {
			continue
		}
		da, ok := resolveForCheck(d)
		if !ok {
			continue
		}
		rel, err := filepath.Rel(da, pa)
		if err != nil || filepath.IsAbs(rel) {
			continue
		}
		if rel == "." {
			return true
		}
		if rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}

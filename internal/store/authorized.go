package store

import (
	"os"
	"strings"
)

// AuthorizedPaths 返回飞牛注入的「用户/管理员授权给本应用的路径」。
// 官方环境变量：TRIM_DATA_ACCESSIBLE_PATHS，多个路径用 ':' 分隔。
func AuthorizedPaths() []string {
	raw := strings.TrimSpace(os.Getenv("TRIM_DATA_ACCESSIBLE_PATHS"))
	if raw == "" {
		return nil
	}
	var out []string
	for _, p := range strings.Split(raw, ":") {
		p = strings.TrimSpace(p)
		if p == "" || !strings.HasPrefix(p, "/") {
			continue
		}
		out = append(out, p)
	}
	return out
}

// AdoptAuthorizedPaths 在配置里还没有音乐目录时，用系统授权路径填充，
// 让「系统设置 → 应用 → 访问权限」授权的目录不需要用户再到应用里手填一遍。
// 已有配置时一律不动，避免覆盖用户自己的目录选择。
func AdoptAuthorizedPaths() int {
	paths := AuthorizedPaths()
	if len(paths) == 0 {
		return 0
	}
	cfg := LoadConfig()
	if len(musicDirs(cfg)) > 0 {
		return 0
	}
	dirs := make([]interface{}, 0, len(paths))
	for _, p := range paths {
		dirs = append(dirs, p)
	}
	cfg["music_dirs"] = dirs
	if err := SaveConfig(cfg); err != nil {
		Logf("WARN", "写入系统授权目录失败："+err.Error())
		return 0
	}
	Logf("INFO", "已采用飞牛授权的可访问路径作为音乐目录："+strings.Join(paths, ", "))
	return len(paths)
}

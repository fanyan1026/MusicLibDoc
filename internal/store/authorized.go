package store

import (
	"encoding/json"
	"os"
	"path"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
)

// AuthorizedPaths 返回飞牛注入的「用户/管理员授权给本应用的路径」。
// 官方环境变量：TRIM_DATA_ACCESSIBLE_PATHS，多个路径用 ':' 分隔。
func AuthorizedPaths() []string {
	raw := strings.TrimSpace(os.Getenv(envkeys.TrimDataAccessiblePaths))
	if raw == "" {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, p := range strings.Split(raw, ":") {
		p = strings.TrimSpace(p)
		if p == "" || !strings.HasPrefix(p, "/") {
			continue
		}
		p = path.Clean(p)
		// 飞牛「访问权限」里授权整个存储池（/vol1）甚至根目录很常见。
		// 直接当音乐目录会把池里其它应用的数据一起扫描，覆盖入库/改名/删源
		// 都可能落到非音乐文件上，所以根与挂载根一律不采用。
		if p == "/" || path.Dir(p) == "/" {
			continue
		}
		// 用户主目录（/home/<user>、/Users/<user>、飞牛 /volN/<uid>）也不能
		// 自动当成音乐根：授权整份主目录时会把照片、文档、其它应用数据一起入库。
		if looksLikeUserHomeDir(p) {
			continue
		}
		if seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

// looksLikeUserHomeDir 判断路径是否正好是常见用户主目录（恰好两层）。
func looksLikeUserHomeDir(p string) bool {
	parts := strings.Split(strings.TrimPrefix(path.Clean(p), "/"), "/")
	if len(parts) != 2 || parts[1] == "" {
		return false
	}
	switch parts[0] {
	case "home", "Users":
		return true
	}
	if strings.HasPrefix(parts[0], "vol") {
		digits := strings.TrimPrefix(parts[0], "vol")
		if digits != "" && allDigits(digits) && allDigits(parts[1]) {
			return true
		}
	}
	return false
}

func allDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// AdoptAuthorizedPaths 在配置里还没有音乐目录时，用系统授权路径填充，
// 让「系统设置 → 应用 → 访问权限」授权的目录不需要用户再到应用里手填一遍。
// 已有配置时一律不动，避免覆盖用户自己的目录选择。
func AdoptAuthorizedPaths() int {
	paths := AuthorizedPaths()
	if len(paths) == 0 {
		return 0
	}
	// config.json 里已经有 music_dirs 键（包括用户主动清空后的 []）就说明
	// 用户目录选择已经落过盘，不能再被授权路径回填。
	if configDeclaresMusicDirs() {
		return 0
	}
	dirs := make([]interface{}, 0, len(paths))
	for _, p := range paths {
		dirs = append(dirs, p)
	}
	added := 0
	// 走 UpdateConfig 的 cfgMu，和并发的设置保存序列化，避免互相覆盖。
	if err := UpdateConfig(func(cfg Obj) error {
		if len(MusicDirs(cfg)) > 0 {
			return nil
		}
		cfg["music_dirs"] = dirs
		added = len(paths)
		return nil
	}); err != nil {
		Logf("WARN", "Failed to write the system authorized directory: "+err.Error())
		return 0
	}
	if added == 0 {
		return 0
	}
	Logf("INFO", "Using fnOS-authorized accessible paths as music directories: "+strings.Join(paths, ", "))
	return added
}

// configDeclaresMusicDirs 检查磁盘上的 config.json 是否已经显式包含 music_dirs 键。
func configDeclaresMusicDirs() bool {
	b, err := os.ReadFile(cfgPath()) // #nosec G304 -- cfgPath 是固定私有数据目录下的配置文件
	if err != nil {
		return false
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(b, &raw) != nil {
		return false
	}
	_, ok := raw["music_dirs"]
	return ok
}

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
		if p == "" {
			continue
		}
		if !strings.HasPrefix(p, "/") {
			Logf("WARN", "Ignoring fnOS-authorized path (not absolute): "+p)
			continue
		}
		p = path.Clean(p)
		// 飞牛「访问权限」里授权整个存储池（/vol1）甚至根目录很常见。
		// 直接当音乐目录会把池里其它应用的数据一起扫描，覆盖入库/改名/删源
		// 都可能落到非音乐文件上，所以根与挂载根一律不采用。
		if isMountRootPath(p) {
			Logf("WARN", "Ignoring fnOS-authorized path (root or mount root is too broad): "+p)
			continue
		}
		// 用户主目录（/home/<user>、/Users/<user>、飞牛 /volN/<uid>）也不能
		// 自动当成音乐根：授权整份主目录时会把照片、文档、其它应用数据一起入库。
		if looksLikeUserHomeDir(p) {
			Logf("WARN", "Ignoring fnOS-authorized path (user home directory is too broad): "+p)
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

func isMountRootPath(p string) bool {
	return p == "/" || path.Dir(p) == "/"
}

// IsFnOSPoolRoot 判断路径是否正好是 fnOS 整池挂载根（/volN）。
// 自动授权用 isMountRootPath 拒绝所有顶层根；手工保存只对 /volN 给告警，
// 两处共用这里的路径解析口径，避免 HTTP 层再复制一份前缀/数字判断。
func IsFnOSPoolRoot(p string) bool {
	p = strings.TrimSpace(p)
	if !strings.HasPrefix(p, "/") {
		return false
	}
	p = path.Clean(p)
	parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
	return len(parts) == 1 && strings.HasPrefix(parts[0], "vol") && allDigits(strings.TrimPrefix(parts[0], "vol"))
}

// MarkMusicDirsUserSet 标记音乐目录已由用户显式设置（包括主动清空）；
// AdoptAuthorizedPaths 看到该标记后不再用系统授权路径回填。
func MarkMusicDirsUserSet(cfg Obj) {
	cfg["music_dirs_user_set"] = true
}

// AdoptAuthorizedPaths 在用户没有显式设置过音乐目录时，用系统授权路径填充，
// 让「系统设置 → 应用 → 访问权限」授权的目录不需要用户再到应用里手填一遍。
// 已有用户目录选择时一律不动，避免覆盖用户自己的目录选择。
func AdoptAuthorizedPaths() int {
	paths := AuthorizedPaths()
	if len(paths) == 0 {
		return 0
	}
	// 仅当用户没有显式保存过 music_dirs 时才回填。不能只看 music_dirs 键：
	// EnsureInitialAuth 首次启动落盘的默认配置也会包含 music_dirs: []。
	if configHasUserSetMusicDirs() {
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
		if set, _ := cfg["music_dirs_user_set"].(bool); set {
			return nil
		}
		cfg["music_dirs"] = dirs
		cfg["music_dirs_user_set"] = false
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

// configHasUserSetMusicDirs 检查磁盘配置是否标记过用户显式设置音乐目录。
// 旧版配置没有 music_dirs_user_set 键：只要已有 music_dirs 键就按用户已设置
// 保守处理，避免升级后把用户主动清空的目录重新填回来。
func configHasUserSetMusicDirs() bool {
	b, err := os.ReadFile(cfgPath()) // #nosec G304 -- cfgPath 是固定私有数据目录下的配置文件
	if err != nil {
		return false
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(b, &raw) != nil {
		return false
	}
	if marker, ok := raw["music_dirs_user_set"]; ok {
		var set bool
		if json.Unmarshal(marker, &set) == nil {
			return set
		}
	}
	_, ok := raw["music_dirs"]
	return ok
}

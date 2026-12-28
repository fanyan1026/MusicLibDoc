package store

// 配置校验：音乐目录语法/可达性、前端补丁白名单化。
import (
	"os"
	"path/filepath"
	"strings"
)

// rootPathLiteral 识别文件系统根/卷根字面路径（不依赖当前 OS 的路径方言，
// Windows 上也要能识别配置里的 POSIX "/"）。
func rootPathLiteral(p string) bool {
	p = strings.TrimSpace(p)
	if p == "" {
		return false
	}
	if p == "/" || p == `\` {
		return true
	}
	c := filepath.Clean(p)
	if c == "/" || c == string(os.PathSeparator) {
		return true
	}
	vol := filepath.VolumeName(c)
	return vol != "" && (c == vol || c == vol+string(os.PathSeparator))
}

// unsafeConfiguredRoot 判断配置恢复源里的目录项是否是危险根：字面根/卷根、
// 解析后落到根的软链，或已存在但无法解析的非目录。未挂载/跨平台字面路径
// 保留，避免把离线目录或从其它系统恢复的合法路径误拒。
func unsafeConfiguredRoot(p string) bool {
	p = strings.TrimSpace(p)
	if p == "" || rootPathLiteral(p) {
		return true
	}
	if !filepath.IsAbs(p) {
		return false
	}
	real, exists, failed := evalSymlinks(filepath.Clean(p))
	if failed {
		return true
	}
	if !exists {
		return false
	}
	if rootPathLiteral(real) {
		return true
	}
	info, err := os.Stat(real)
	return err != nil || !info.IsDir()
}

// validMusicDirSyntax 只校验路径写法是否合法，不触碰磁盘。已保存的音乐目录
// 在 NAS 挂载/存储池离线时 os.Stat 会失败，若仍用 validMusicDir 去过滤配置，
// 用户改一个无关设置就会把这些目录从 config.json 里静默删掉。
func validMusicDirSyntax(p string) bool {
	p = strings.TrimSpace(p)
	if p == "" || !filepath.IsAbs(p) {
		return false
	}
	c := filepath.Clean(p)
	if c == string(os.PathSeparator) {
		return false
	}
	if vol := filepath.VolumeName(c); vol != "" && (c == vol || c == vol+string(os.PathSeparator)) {
		return false
	}
	return true
}

func ValidMusicDir(p string) bool {
	if !validMusicDirSyntax(p) {
		return false
	}
	clean := filepath.Clean(strings.TrimSpace(p))
	info, err := os.Stat(clean)
	if err != nil || !info.IsDir() {
		return false
	}
	// 不能只看字面路径：指向 /、卷根的软链通过 isAbs/语法校验后，
	// 真实路径可能是整个磁盘，必须解析软链后再按根路径语法拒绝一次。
	// 注意只拒绝文件系统/卷根，不拒绝普通挂载点（如 /vol1 或外接盘挂载的
	// 音乐根目录本身），否则合法配置的音乐根会被误判为无效。
	real, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return false
	}
	return validMusicDirSyntax(real)
}

// validConfiguredRoot 校验保存配置/软链白名单里的根目录：字面路径不能是文件系统根
// 或卷根；已存在的路径解析软链后也不能落到根，且必须是目录。尚未挂载的离线
// 目录保留字面合法值，避免保存其他设置或恢复离线配置时被误删。
func validConfiguredRoot(p string) bool {
	p = strings.TrimSpace(p)
	if !validMusicDirSyntax(p) {
		return false
	}
	real, exists, failed := evalSymlinks(filepath.Clean(p))
	if failed {
		return false
	}
	if !exists {
		return true
	}
	if !validMusicDirSyntax(real) {
		return false
	}
	info, err := os.Stat(real)
	return err == nil && info.IsDir()
}

// validAllowedSymlinkDir 校验白名单项：已存在的目录必须真实存在且不能指向
// 文件系统根/卷根；尚未挂载的离线目录保留字面值，避免保存其他设置时被删掉，
// 真正的边界核对由 SafeInside/symlinkTargetAllowed 在每次访问时按真实路径完成。
func validAllowedSymlinkDir(p string) bool {
	return validConfiguredRoot(p)
}

// SanitizeConfigPatch 只允许改设置页真正需要的字段。
// 以前 POST /api/config 会把任意 JSON 合并进配置，能改 access_token_hash，
// 也能把 music_dirs 写成 "/"，让后面的路径校验形同虚设。
//
// 返回的补丁里，regions.map/dirs 是 ReplaceObj 而不是 Obj；调用方必须先用
// MergeObj 叠到已保存配置上，再做断言或落盘，否则这两张表会变成空映射。
func SanitizeConfigPatch(body Obj) Obj {
	out := Obj{}
	patchMusicDirs(body, out)
	patchScores(body, out)
	patchArtistAliases(body, out)
	patchOrganize(body, out)
	patchProvidersCookies(body, out)
	patchNetwork(body, out)
	patchJobSettings(body, out)
	patchNotify(body, out)
	return out
}

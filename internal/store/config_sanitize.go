package store

// 配置校验：音乐目录语法/可达性、前端补丁白名单化。
import (
	"os"
	"path/filepath"
	"strings"
)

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

// validAllowedSymlinkDir 校验白名单项：已存在的目录必须真实存在且不能指向
// 文件系统根/卷根；尚未挂载的离线目录保留字面值，避免保存其他设置时被删掉，
// 真正的边界核对由 SafeInside/symlinkTargetAllowed 在每次访问时按真实路径完成。
func validAllowedSymlinkDir(p string) bool {
	p = strings.TrimSpace(p)
	if !validMusicDirSyntax(p) {
		return false
	}
	real, err := filepath.EvalSymlinks(filepath.Clean(p))
	if err != nil {
		return true
	}
	if !validMusicDirSyntax(real) {
		return false
	}
	info, err := os.Stat(real)
	return err == nil && info.IsDir()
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

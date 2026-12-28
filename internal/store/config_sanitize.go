package store

// 配置校验：音乐目录语法/可达性、前端补丁白名单化。
import (
	"os"
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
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

// musicRootClass 是音乐根配置的三态结果：语法/解析非法、合法但暂时离线、
// 合法且当前可用。扫描、监听、保存、恢复、白名单校验都从这一处取状态。
type musicRootClass int

const (
	musicRootInvalid musicRootClass = iota
	musicRootOffline
	musicRootReady
)

type musicRootReason int

const (
	musicRootReasonNone musicRootReason = iota
	musicRootReasonInvalidSyntax
	musicRootReasonRoot
	musicRootReasonUnresolvable
	musicRootReasonNotDir
	musicRootReasonOffline
)

type musicRootState struct {
	class  musicRootClass
	real   string
	reason musicRootReason
}

func cleanAbsoluteRoot(p string) (string, bool) {
	p = strings.TrimSpace(p)
	if p == "" || !filepath.IsAbs(p) {
		return "", false
	}
	c := filepath.Clean(p)
	if rootPathLiteral(c) {
		return "", false
	}
	return c, true
}

// inspectMusicRoot 一次解析音乐根：字面路径不能是根/卷根，解析软链后也不能
// 落到根；已存在的路径必须是目录。不存在或悬空软链按离线目录保留字面值，
// 供保存/恢复兼容；运行时解析仍由 ValidMusicDir 拒绝并失败关闭。
func inspectMusicRoot(p string) musicRootState {
	trimmed := strings.TrimSpace(p)
	if rootPathLiteral(trimmed) {
		return musicRootState{reason: musicRootReasonRoot}
	}
	clean, ok := cleanAbsoluteRoot(trimmed)
	if !ok {
		return musicRootState{reason: musicRootReasonInvalidSyntax}
	}
	real, exists, failed := evalSymlinks(clean)
	if failed {
		if danglingOfflineRoot(clean) {
			return musicRootState{class: musicRootOffline, reason: musicRootReasonOffline}
		}
		return musicRootState{reason: musicRootReasonUnresolvable}
	}
	if !exists {
		return musicRootState{class: musicRootOffline, reason: musicRootReasonOffline}
	}
	if !validMusicDirSyntax(real) {
		return musicRootState{reason: musicRootReasonRoot}
	}
	info, err := os.Stat(real)
	if err != nil {
		return musicRootState{reason: musicRootReasonUnresolvable}
	}
	if !info.IsDir() {
		return musicRootState{reason: musicRootReasonNotDir}
	}
	return musicRootState{class: musicRootReady, real: filepath.Clean(real)}
}

// danglingOfflineRoot 识别路径本身是软链/junction、但目标暂时不存在的离线根。
// 与成环/权限失败不同，这类项保存设置时保留字面值，待目标挂载后再重新解析
// 与校验；SafeInside/白名单匹配等运行期入口仍按解析失败拒绝。
func danglingOfflineRoot(p string) bool {
	if _, err := os.Readlink(p); err != nil {
		return false
	}
	_, err := os.Stat(p)
	return IsPathAbsentError(err)
}

// unsafeRootPath 判断配置里的目录项是否是危险根：空值/字面根/卷根、解析后
// 落到根或无法解析的已存在路径。非绝对路径保持历史宽松行为（跨平台字面值）。
// 热路径（SafeInside/literalInside）对 Lstat 即确认的普通目录走 O(1) 快路径，
// 只有软链/junction/异常节点才做完整路径解析，避免每个请求重复解析所有音乐根。
func unsafeRootPath(p string) bool {
	p = strings.TrimSpace(p)
	if p == "" || rootPathLiteral(p) {
		return true
	}
	if !filepath.IsAbs(p) {
		return false
	}
	clean := filepath.Clean(p)
	fi, err := os.Lstat(clean)
	if err == nil && fi.IsDir() && fi.Mode()&os.ModeSymlink == 0 && !atomicfs.MaybeDirLink(fi) {
		return false
	}
	if err != nil && IsPathAbsentError(err) {
		return false
	}
	return inspectMusicRoot(p).class == musicRootInvalid
}

// validMusicDirSyntax 只校验路径写法是否合法，不触碰磁盘。已保存的音乐目录
// 在 NAS 挂载/存储池离线时 os.Stat 会失败，若仍用 validMusicDir 去过滤配置，
// 用户改一个无关设置就会把这些目录从 config.json 里静默删掉。
func validMusicDirSyntax(p string) bool {
	_, ok := cleanAbsoluteRoot(p)
	return ok
}

func ValidMusicDir(p string) bool {
	return inspectMusicRoot(p).class == musicRootReady
}

// validConfiguredRoot 校验保存配置/软链白名单里的根目录：已存在路径必须
// 解析后仍是合法目录，尚未挂载的离线目录保留字面合法值。
func validConfiguredRoot(p string) bool {
	c := inspectMusicRoot(p).class
	return c == musicRootReady || c == musicRootOffline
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

package store

// 路径策略门面：实现位于 internal/store/path，这里保留原有类型别名、
// 常量与公开入口，外部调用方无需改变导入路径。
// 白名单状态由 path 子包持有；本包只在状态变化后递增配置快照版本。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	storepath "github.com/fanyan1026/MusicLibDoc/internal/store/path"
)

// RootClass 描述一个配置根目录当前可用的程度。
type RootClass = storepath.RootClass

const (
	RootInvalid = storepath.RootInvalid
	RootOffline = storepath.RootOffline
	RootReady   = storepath.RootReady
)

// RootReason 给出根目录分类的具体原因。
type RootReason = storepath.RootReason

const (
	RootReasonNone          = storepath.RootReasonNone
	RootReasonInvalidSyntax = storepath.RootReasonInvalidSyntax
	RootReasonRoot          = storepath.RootReasonRoot
	RootReasonUnresolvable  = storepath.RootReasonUnresolvable
	RootReasonNotDir        = storepath.RootReasonNotDir
	RootReasonOffline       = storepath.RootReasonOffline
)

// RootState 是 ClassifyRoot 的结构化结果。
type RootState = storepath.RootState

// PolicyMode 区分严格真实路径判定与库内软链专辑的宽松口径。
type PolicyMode = storepath.PolicyMode

const (
	PolicyModeStrict = storepath.PolicyModeStrict
	PolicyModeLoose  = storepath.PolicyModeLoose
)

// PolicyReason 是路径判定结果的稳定原因码。
type PolicyReason = storepath.PolicyReason

const (
	PolicyReasonAllowed       = storepath.PolicyReasonAllowed
	PolicyReasonEmptyPath     = storepath.PolicyReasonEmptyPath
	PolicyReasonInvalidPath   = storepath.PolicyReasonInvalidPath
	PolicyReasonNoRoots       = storepath.PolicyReasonNoRoots
	PolicyReasonOutside       = storepath.PolicyReasonOutside
	PolicyReasonUnresolvable  = storepath.PolicyReasonUnresolvable
	PolicyReasonLeafSymlink   = storepath.PolicyReasonLeafSymlink
	PolicyReasonSymlinkDenied = storepath.PolicyReasonSymlinkDenied
)

// PolicyDecision 是 RootPolicy.Check 的输出。
type PolicyDecision = storepath.PolicyDecision

// RootPolicy 是音乐根与软链白名单的不可变策略快照。
type RootPolicy = storepath.RootPolicy

// PathRelation 表示路径相对某个根目录的位置关系。
type PathRelation = storepath.PathRelation

const (
	PathOutside = storepath.PathOutside
	PathInside  = storepath.PathInside
	PathSame    = storepath.PathSame
	PathUnknown = storepath.PathUnknown
)

// ClassifyRoot 一次解析音乐根并返回结构化结论。
func ClassifyRoot(p string) RootState { return storepath.ClassifyRoot(p) }

// ValidMusicDir 判断已存在的音乐目录是否可用。
func ValidMusicDir(p string) bool { return storepath.ValidMusicDir(p) }

// ValidConfiguredRoot 校验保存配置/软链白名单里的根目录。
func ValidConfiguredRoot(p string) bool { return storepath.ValidConfiguredRoot(p) }

// NewRootPolicy 使用当前全局白名单快照编译策略。
func NewRootPolicy(musicDirs []string) *RootPolicy { return storepath.NewRootPolicy(musicDirs) }

// NewRootPolicyWithSymlinks 从原始配置值编译策略，供配置快照与测试使用。
func NewRootPolicyWithSymlinks(musicDirs, allowed []string) *RootPolicy {
	return storepath.NewRootPolicyWithSymlinks(musicDirs, allowed)
}

// RootPolicyForConfig 从配置快照编译策略。
func RootPolicyForConfig(cfg Obj) *RootPolicy {
	if cfg == nil {
		return NewRootPolicy(nil)
	}
	return NewRootPolicyWithSymlinks(
		core.ParseStringList(cfg["music_dirs"]),
		core.ParseStringList(cfg["allowed_symlink_dirs"]),
	)
}

// RootPolicyForRoots 用配置快照里的软链白名单和调用方指定的音乐根编译策略。
// cfg 为空时保留旧的全局白名单兼容语义。
func RootPolicyForRoots(cfg Obj, musicDirs []string) *RootPolicy {
	if cfg == nil {
		return NewRootPolicy(musicDirs)
	}
	rawAllowed, ok := cfg["allowed_symlink_dirs"]
	if !ok {
		// 测试或旧调用方可能只传了 music_dirs 的局部配置；保持旧的全局白名单语义。
		return NewRootPolicy(musicDirs)
	}
	return NewRootPolicyWithSymlinks(musicDirs, core.ParseStringList(rawAllowed))
}

// SafeInside 判断路径解析后的真实位置是否落在允许的音乐目录内。
func SafeInside(path string, dirs []string) bool { return storepath.SafeInside(path, dirs) }

// SafeInsideLoose 在 SafeInside 基础上放行白名单内库内目录软链。
func SafeInsideLoose(path string, dirs []string) bool { return storepath.SafeInsideLoose(path, dirs) }

// AllowedSymlinkRoots 返回解析后的软链白名单真实目录快照。
func AllowedSymlinkRoots() []string { return storepath.AllowedSymlinkRoots() }

// ResolveWalkRoot 解析用于目录遍历的真实根路径。
func ResolveWalkRoot(dir string) (string, error) { return storepath.ResolveWalkRoot(dir) }

// ResolveForCheck 解析边界检查用路径；尚不存在的尾段会按最近已存在祖先展开软链。
func ResolveForCheck(path string) (string, bool) { return storepath.ResolveForCheck(path) }

// Relate 判断 path 相对 root 的位置关系。
func Relate(path, root string) PathRelation { return storepath.Relate(path, root) }

// RelateLexical 与 Relate 相同，但不解析路径里的软链。
func RelateLexical(path, root string) PathRelation { return storepath.RelateLexical(path, root) }

// IsPathAbsentError 判断错误是否表示路径确实不存在。
func IsPathAbsentError(err error) bool { return storepath.IsPathAbsentError(err) }

// setAllowedSymlinkTargets 同步白名单并递增本包配置快照版本。
func setAllowedSymlinkTargets(dirs []string) {
	// 与配置缓存发布/失效共用 cfgCacheMu，保证白名单版本与缓存快照不会互相错配。
	cfgCacheMu.Lock()
	storepath.SetAllowedSymlinkTargets(dirs)
	cfgCacheMu.Unlock()
	configSnapshotVersion.Add(1)
}

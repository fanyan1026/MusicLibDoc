package store

// 音乐根分类与路径访问策略的唯一入口。
// 调用方通过 ClassifyRoot / RootPolicy 获取结构化结论，不再各自组合
// Lstat、EvalSymlinks 与白名单判断。

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// RootClass 描述一个配置根目录当前可用的程度。
type RootClass int

const (
	RootInvalid RootClass = iota
	RootOffline
	RootReady
)

func (c RootClass) String() string {
	switch c {
	case RootReady:
		return "ready"
	case RootOffline:
		return "offline"
	default:
		return "invalid"
	}
}

// RootReason 给出根目录分类的具体原因，供界面与恢复校验区分处理。
type RootReason string

const (
	RootReasonNone          RootReason = ""
	RootReasonInvalidSyntax RootReason = "invalid_syntax"
	RootReasonRoot          RootReason = "root"
	RootReasonUnresolvable  RootReason = "unresolvable"
	RootReasonNotDir        RootReason = "not_dir"
	RootReasonOffline       RootReason = "offline"
)

// RootState 是 ClassifyRoot 的结构化结果；Real 仅在 RootReady 时非空。
type RootState struct {
	Class  RootClass
	Real   string
	Reason RootReason
}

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

// ClassifyRoot 一次解析音乐根：字面路径不能是根/卷根，解析软链后也不能
// 落到根；已存在的路径必须是目录。不存在或悬空软链按离线目录保留字面值，
// 供保存/恢复兼容；运行时解析仍由 ValidMusicDir 拒绝并失败关闭。
func ClassifyRoot(p string) RootState {
	trimmed := strings.TrimSpace(p)
	if rootPathLiteral(trimmed) {
		return RootState{Reason: RootReasonRoot}
	}
	clean, ok := cleanAbsoluteRoot(trimmed)
	if !ok {
		return RootState{Reason: RootReasonInvalidSyntax}
	}
	real, exists, failed := evalSymlinks(clean)
	if failed {
		if danglingOfflineRoot(clean) {
			return RootState{Class: RootOffline, Reason: RootReasonOffline}
		}
		return RootState{Reason: RootReasonUnresolvable}
	}
	if !exists {
		return RootState{Class: RootOffline, Reason: RootReasonOffline}
	}
	if !validMusicDirSyntax(real) {
		return RootState{Reason: RootReasonRoot}
	}
	info, err := os.Stat(real)
	if err != nil {
		return RootState{Reason: RootReasonUnresolvable}
	}
	if !info.IsDir() {
		return RootState{Reason: RootReasonNotDir}
	}
	return RootState{Class: RootReady, Real: filepath.Clean(real)}
}

// danglingOfflineRoot 识别路径本身是软链/junction、但目标暂时不存在的离线根。
// 与成环/权限失败不同，这类项保存设置时保留字面值，待目标挂载后再重新解析
// 与校验；运行期入口仍按解析失败拒绝。
func danglingOfflineRoot(p string) bool {
	if _, err := os.Readlink(p); err != nil {
		return false
	}
	_, err := os.Stat(p)
	return IsPathAbsentError(err)
}

// unsafeRootPath 判断配置里的目录项是否是危险根：空值/字面根/卷根、解析后
// 落到根或无法解析的已存在路径。非绝对路径保持历史宽松行为（跨平台字面值）。
// 热路径对 Lstat 即确认的普通目录走 O(1) 快路径，只有软链/junction/异常节点
// 才做完整路径解析，避免每个请求重复解析所有音乐根。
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
	return ClassifyRoot(p).Class == RootInvalid
}

// validMusicDirSyntax 只校验路径写法是否合法，不触碰磁盘。已保存的音乐目录
// 在 NAS 挂载/存储池离线时 os.Stat 会失败，若仍用它过滤配置，用户改一个无关
// 设置就会把这些目录从 config.json 里静默删掉。
func validMusicDirSyntax(p string) bool {
	_, ok := cleanAbsoluteRoot(p)
	return ok
}

// ValidMusicDir 判断已存在的音乐目录是否可用（离线目录不算）。
func ValidMusicDir(p string) bool {
	return ClassifyRoot(p).Class == RootReady
}

// ValidConfiguredRoot 校验保存配置/软链白名单里的根目录：已存在路径必须
// 解析后仍是合法目录，尚未挂载的离线目录保留字面合法值。
func ValidConfiguredRoot(p string) bool {
	c := ClassifyRoot(p).Class
	return c == RootReady || c == RootOffline
}

// PolicyMode 区分严格真实路径判定与库内软链专辑的宽松口径。
type PolicyMode int

const (
	// PolicyModeStrict 要求路径解析后的真实位置落在音乐根内。
	PolicyModeStrict PolicyMode = iota
	// PolicyModeLoose 额外放行「逻辑路径在根内、真实目标在管理员白名单内」的
	// 库内目录软链，同时拒绝末级文件软链与断链。
	PolicyModeLoose
)

// PolicyReason 是路径判定结果的稳定原因码。
type PolicyReason string

const (
	PolicyReasonAllowed       PolicyReason = "allowed"
	PolicyReasonEmptyPath     PolicyReason = "empty_path"
	PolicyReasonInvalidPath   PolicyReason = "invalid_path"
	PolicyReasonNoRoots       PolicyReason = "no_roots"
	PolicyReasonOutside       PolicyReason = "outside"
	PolicyReasonUnresolvable  PolicyReason = "unresolvable"
	PolicyReasonLeafSymlink   PolicyReason = "leaf_symlink"
	PolicyReasonSymlinkDenied PolicyReason = "symlink_denied"
)

// PolicyDecision 是 RootPolicy.Check 的输出；Root 是匹配的配置根，
// Target 是严格判定时解析出的真实根或宽松放行时匹配的白名单目标。
type PolicyDecision struct {
	Allow  bool
	Reason PolicyReason
	Root   string
	Target string
}

func allowDecision(root, target string) PolicyDecision {
	return PolicyDecision{Allow: true, Reason: PolicyReasonAllowed, Root: root, Target: target}
}

func denyDecision(reason PolicyReason) PolicyDecision {
	return PolicyDecision{Allow: false, Reason: reason}
}

type policyRoot struct {
	raw    string
	abs    string
	usable bool
	// lexicalReal 记录该根解析后就是自身绝对路径（不含祖先软链）。
	// 每次判定仍会 Lstat 根目录复核其未变成软链/junction。
	lexicalReal atomic.Bool
}

// RootPolicy 是音乐根与软链白名单的不可变策略快照。
// 根字面路径是否危险仍在每次判定时复核，避免快照创建后根被替换成
// 指向文件系统根的软链/junction 而绕过边界。
type RootPolicy struct {
	roots           []*policyRoot
	allowedSymlinks []string
}

func newRootPolicyWithAllowedSnapshot(musicDirs, allowed []string) *RootPolicy {
	p := &RootPolicy{allowedSymlinks: allowed}
	for _, d := range musicDirs {
		pr := &policyRoot{raw: d}
		pr.abs, pr.usable = absCleanPath(d)
		p.roots = append(p.roots, pr)
	}
	return p
}

// NewRootPolicy 使用当前全局白名单快照编译策略。
func NewRootPolicy(musicDirs []string) *RootPolicy {
	return newRootPolicyWithAllowedSnapshot(musicDirs, allowedSymlinkTargetsSnapshot())
}

// NewRootPolicyWithSymlinks 从原始配置值编译策略，供配置快照与测试使用。
func NewRootPolicyWithSymlinks(musicDirs, allowed []string) *RootPolicy {
	return newRootPolicyWithAllowedSnapshot(musicDirs, compileAllowedSymlinkTargets(allowed))
}

// RootPolicyForConfig 从配置快照编译策略，作为调用方迁移到 RootPolicy 的入口。
func RootPolicyForConfig(cfg Obj) *RootPolicy {
	if cfg == nil {
		return NewRootPolicy(nil)
	}
	return NewRootPolicyWithSymlinks(
		core.ParseStringList(cfg["music_dirs"]),
		core.ParseStringList(cfg["allowed_symlink_dirs"]),
	)
}

// CheckStrict 是 SafeInside 的结构化版本。
func (p *RootPolicy) CheckStrict(path string) PolicyDecision {
	return p.Check(path, PolicyModeStrict)
}

// CheckLoose 是 SafeInsideLoose 的结构化版本。
func (p *RootPolicy) CheckLoose(path string) PolicyDecision {
	return p.Check(path, PolicyModeLoose)
}

// Check 判断路径是否满足指定访问口径，并返回稳定的允许/拒绝原因。
func (p *RootPolicy) Check(path string, mode PolicyMode) PolicyDecision {
	if path == "" {
		return denyDecision(PolicyReasonEmptyPath)
	}
	if p == nil || len(p.roots) == 0 {
		return denyDecision(PolicyReasonNoRoots)
	}
	if mode == PolicyModeLoose && !looseLeafAllows(path) {
		return denyDecision(PolicyReasonLeafSymlink)
	}
	strict := p.checkStrict(path)
	if strict.Allow || mode == PolicyModeStrict {
		return strict
	}
	root, ok := p.literalInside(path)
	if !ok {
		return strict
	}
	target, ok := p.symlinkTargetAllowed(path)
	if !ok {
		return denyDecision(PolicyReasonSymlinkDenied)
	}
	return allowDecision(root, target)
}

func (p *RootPolicy) checkStrict(path string) PolicyDecision {
	pAbs, ok := absCleanPath(path)
	if !ok {
		return denyDecision(PolicyReasonInvalidPath)
	}
	var pReal string
	pResolved, pResolveTried := false, false
	unresolvable := false
	for i := range p.roots {
		r := p.roots[i]
		regular, safe := r.checkRootSafe()
		if !safe {
			continue
		}
		if pAbs == r.abs {
			return allowDecision(r.abs, r.abs)
		}
		if !pResolveTried {
			pReal, pResolved = resolveForCheck(pAbs)
			pResolveTried = true
		}
		if !pResolved {
			unresolvable = true
			continue
		}
		rReal, ok := r.liveReal(regular)
		if !ok {
			unresolvable = true
			continue
		}
		if relationWithinRoot(relateResolvedPaths(pReal, rReal)) {
			return allowDecision(r.abs, rReal)
		}
	}
	if unresolvable {
		return denyDecision(PolicyReasonUnresolvable)
	}
	return denyDecision(PolicyReasonOutside)
}

func (p *RootPolicy) literalInside(path string) (string, bool) {
	pAbs, ok := absCleanPath(path)
	if !ok {
		return "", false
	}
	for i := range p.roots {
		r := p.roots[i]
		if _, safe := r.checkRootSafe(); !safe {
			continue
		}
		if relationWithinRoot(relateResolvedPaths(pAbs, r.abs)) {
			return r.abs, true
		}
	}
	return "", false
}

// checkRootSafe 复核根当前是否仍是允许作为音乐根的路径。regular 表示
// Lstat 确认根是普通目录（非软链/junction），可走解析结果快路径。
func (r *policyRoot) checkRootSafe() (regular bool, safe bool) {
	if !r.usable {
		return false, false
	}
	p := strings.TrimSpace(r.raw)
	if p == "" || rootPathLiteral(p) {
		return false, false
	}
	fi, err := os.Lstat(r.abs)
	if err == nil && fi.IsDir() && fi.Mode()&os.ModeSymlink == 0 && !atomicfs.MaybeDirLink(fi) {
		return true, true
	}
	if err != nil && IsPathAbsentError(err) {
		return false, true
	}
	if unsafeRootPath(r.raw) {
		return false, false
	}
	return false, true
}

// liveReal 返回根解析后的真实路径。普通目录若首次解析结果就是自身绝对
// 路径，后续仅靠 Lstat 复核即可复用该结论，避免对每个根重复解析软链。
func (r *policyRoot) liveReal(regular bool) (string, bool) {
	if regular && r.lexicalReal.Load() {
		return r.abs, true
	}
	real, ok := resolveForCheck(r.abs)
	if ok && regular && real == r.abs {
		r.lexicalReal.Store(true)
	}
	return real, ok
}

// AllowedSymlinkRoots 返回解析后的软链白名单真实目录快照。
func (p *RootPolicy) AllowedSymlinkRoots() []string {
	out := make([]string, 0, len(p.allowedSymlinks))
	for _, d := range p.allowedSymlinks {
		if real, ok := resolveAllowedSymlinkRoot(d); ok {
			out = append(out, real)
		}
	}
	return out
}

// allowedSymlinkTargets 是管理员显式授权的软链目标根（config 的
// allowed_symlink_dirs）。库内目录软链只有真实目标落在已配置音乐根或这个
// 白名单里才放行，避免音乐目录可被低权限用户写入时，放一个任意目录软链就
// 把应用对库外的读写引出去。空列表 = 仅允许指向已配置音乐根内。
// 目标列表与版本号打包在同一个原子快照里，读取方不会看到新版本配旧列表。
type allowedSymlinkState struct {
	targets []string
	version uint64
}

var allowedSymlinkTargets atomic.Value // allowedSymlinkState

func compileAllowedSymlinkTargets(dirs []string) []string {
	clean := make([]string, 0, len(dirs))
	for _, d := range dirs {
		d = strings.TrimSpace(d)
		if d == "" || !filepath.IsAbs(d) {
			continue
		}
		literal := filepath.Clean(d)
		st := ClassifyRoot(literal)
		if st.Class == RootReady {
			clean = append(clean, st.Real)
			continue
		}
		// 已存在但解析失败（如指向根目录/普通文件）的项直接丢弃；只有
		// 暂时离线不存在的目录才保留字面值，等挂载后再解析。
		if st.Class == RootInvalid {
			if _, err := os.Stat(literal); err == nil {
				continue
			}
		}
		clean = append(clean, literal)
	}
	return clean
}

func resolveAllowedSymlinkRoot(p string) (string, bool) {
	st := ClassifyRoot(p)
	if st.Class != RootReady {
		return "", false
	}
	return st.Real, true
}

func setAllowedSymlinkTargets(dirs []string) {
	next := allowedSymlinkState{targets: compileAllowedSymlinkTargets(dirs)}
	prev := loadAllowedSymlinkState()
	next.version = prev.version + 1
	allowedSymlinkTargets.Store(next)
	configSnapshotVersion.Add(1)
}

func loadAllowedSymlinkState() allowedSymlinkState {
	if v, ok := allowedSymlinkTargets.Load().(allowedSymlinkState); ok {
		return v
	}
	return allowedSymlinkState{}
}

func allowedSymlinkTargetsSnapshot() []string {
	return loadAllowedSymlinkState().targets
}

func (p *RootPolicy) symlinkTargetAllowed(path string) (string, bool) {
	for _, d := range p.allowedSymlinks {
		real, ok := resolveAllowedSymlinkRoot(d)
		if !ok {
			continue
		}
		if relationWithinRoot(Relate(path, real)) {
			return real, true
		}
	}
	return "", false
}

// SafeInside 判断路径解析后的真实位置是否落在允许的音乐目录内。
func SafeInside(path string, dirs []string) bool {
	return NewRootPolicy(dirs).CheckStrict(path).Allow
}

// SafeInsideLoose 与 SafeInside 口径一致，额外放行逻辑路径在配置根内、
// 目标在白名单内的库内目录软链；末级文件软链与断链一律拒绝。
func SafeInsideLoose(path string, dirs []string) bool {
	return NewRootPolicy(dirs).CheckLoose(path).Allow
}

func literalInside(path string, dirs []string) bool {
	_, ok := NewRootPolicy(dirs).literalInside(path)
	return ok
}

// AllowedSymlinkRoots 返回解析后的软链白名单真实目录快照。
func AllowedSymlinkRoots() []string {
	p := newRootPolicyWithAllowedSnapshot(nil, allowedSymlinkTargetsSnapshot())
	return p.AllowedSymlinkRoots()
}

func symlinkTargetAllowed(path string) bool {
	p := newRootPolicyWithAllowedSnapshot(nil, allowedSymlinkTargetsSnapshot())
	_, ok := p.symlinkTargetAllowed(path)
	return ok
}

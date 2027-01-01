package jobs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fswalk"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// watchPathInsideDirs 判断事件路径是否属于音乐库。先按真实路径解析
// （拦截库外软链），再按配置逻辑根做字面兜底（允许库内软链专辑目录，
// 与扫描跟进软链的策略保持一致）。口径与 store.SafeInsideLoose 一致。
func watchPathInsideDirs(path string, dirs []string) bool {
	return store.NewRootPolicy(dirs).CheckLoose(path).Allow
}

// allowedSymlinkSigSnapshot 把 allowed_symlink_dirs 归一成会话重建签名：
// 授权变化后监听树要重新遍历，否则新授权的软链专辑不会补订阅、撤销的仍会被监听。
func allowedSymlinkSigSnapshot(cfg *store.Config) string {
	if cfg == nil || len(cfg.AllowedSymlinkDirs) == 0 {
		return ""
	}
	cleaned := make([]string, 0, len(cfg.AllowedSymlinkDirs))
	for _, d := range cfg.AllowedSymlinkDirs {
		if d = strings.TrimSpace(d); d != "" {
			cleaned = append(cleaned, filepath.Clean(d))
		}
	}
	sort.Strings(cleaned)
	return strings.Join(cleaned, "\x00")
}

func excludeMapSnapshot(cfg *store.Config) map[string]bool {
	out := map[string]bool{}
	if cfg == nil {
		return out
	}
	for _, d := range cfg.ExcludeDirs {
		out[d] = true
	}
	return out
}

// appendUniqueRoot 清理并去重一个允许根路径，供监听遍历与失败重试共用
// 同一套归一化口径（去空白、filepath.Clean、去重）。
func appendUniqueRoot(out []string, seen map[string]bool, p string) []string {
	p = strings.TrimSpace(p)
	if p == "" {
		return out
	}
	p = filepath.Clean(p)
	if seen[p] {
		return out
	}
	seen[p] = true
	return append(out, p)
}

// watchAllowedRoots 汇集监听目录软链允许指向的根：当前遍历根、配置音乐根；
// 库外目标是否再被管理员 allowed_symlink_dirs 放行由 SafeInsideLoose 判断。
func watchAllowedRoots(root string, dirs []string) []string {
	out := make([]string, 0, len(dirs)+1)
	seen := map[string]bool{}
	out = appendUniqueRoot(out, seen, root)
	for _, d := range dirs {
		out = appendUniqueRoot(out, seen, d)
	}
	return out
}

// watchRuleConfig 把监听遍历使用的允许根与排除目录名投影成扫描规则配置，
// 供 LinkAllowed 复用与全库扫描一致的隐藏/排除目录判定。
func watchRuleConfig(allowedRoots []string, excludes map[string]bool) scan.Config {
	excluded := make([]string, 0, len(excludes))
	for name := range excludes {
		if name != "" {
			excluded = append(excluded, name)
		}
	}
	sort.Strings(excluded)
	return scan.Config{MusicDirs: allowedRoots, ExcludeDirs: excluded}
}

// watchRetryAllowedRoots 汇集失败目录重试时的允许根：既包括配置的逻辑音乐根，
// 也包括其解析后的真实根（失败路径由 inotify 记录为真实路径），还包括已解析
// 的软链白名单目标（运行期新增软链专辑的目标树内失败路径）。不能把待重试
// 目录自身加入允许根，否则未授权软链会被重新放行。
func watchRetryAllowedRoots(dirs []string) []string {
	out := make([]string, 0, len(dirs)*2)
	seen := map[string]bool{}
	for _, d := range dirs {
		out = appendUniqueRoot(out, seen, d)
		out = appendUniqueRoot(out, seen, watchRealRoot(d))
	}
	for _, d := range store.AllowedSymlinkRoots() {
		out = appendUniqueRoot(out, seen, d)
	}
	return out
}

type watchRuntimeCounters struct {
	sessionStarts      atomic.Uint64
	subscribeAttempts  atomic.Uint64
	subscribeSuccesses atomic.Uint64
	subscribeFailures  atomic.Uint64
	failedWatchRetries atomic.Uint64
}

var watchRuntime watchRuntimeCounters

// WatchStats 是目录监听的累计计数，供 /debug/metrics 判断订阅规模与失败情况。
type WatchStats struct {
	SessionStarts      uint64 `json:"session_starts"`
	SubscribeAttempts  uint64 `json:"subscribe_attempts"`
	SubscribeSuccesses uint64 `json:"subscribe_successes"`
	SubscribeFailures  uint64 `json:"subscribe_failures"`
	FailedWatchRetries uint64 `json:"failed_watch_retries"`
}

// WatchRuntimeStats 返回监听计数快照。
func WatchRuntimeStats() WatchStats {
	return WatchStats{
		SessionStarts:      watchRuntime.sessionStarts.Load(),
		SubscribeAttempts:  watchRuntime.subscribeAttempts.Load(),
		SubscribeSuccesses: watchRuntime.subscribeSuccesses.Load(),
		SubscribeFailures:  watchRuntime.subscribeFailures.Load(),
		FailedWatchRetries: watchRuntime.failedWatchRetries.Load(),
	}
}

func retryFailedWatches(watcher *fsnotify.Watcher, watched map[string]bool, excludes map[string]bool, dirs []string) {
	allowedRoots := watchRetryAllowedRoots(dirs)
	policy := store.NewRootPolicy(allowedRoots)
	failed := failedWatchDirs()
	if len(failed) > 0 {
		watchRuntime.failedWatchRetries.Add(uint64(len(failed)))
	}
	for _, dir := range failed {
		if watchWatchedContains(watched, dir) {
			clearWatchFailed(dir)
			continue
		}
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			// 目录已经被删/移走，失败记录也清掉；父目录的重命名事件会安排重扫。
			clearWatchFailed(dir)
			continue
		}
		base := filepath.Base(dir)
		if strings.HasPrefix(base, ".") || excludes[base] {
			clearWatchFailed(dir)
			continue
		}
		// 失败目录可能是软链，也可能是软链树内的真实子目录；重试前统一复核
		// 边界，白名单撤销后不能把之前失败的库外软链重新订阅回来。
		if len(dirs) > 0 && !policy.CheckLoose(dir).Allow {
			clearWatchFailed(dir)
			continue
		}
		if err := watcher.Add(dir); err == nil {
			noteWatchSubscribe(true)
			watched[dir] = true
			clearWatchFailed(dir)
		} else {
			noteWatchSubscribe(false)
			markWatchFailed(dir, err)
		}
	}
}

func addWatchTree(watcher *fsnotify.Watcher, root string, watched map[string]bool, excludes map[string]bool) {
	// 测试/单根入口默认只允许本根内的软链；生产会话走 addWatchTreeWithAllowed
	// 传入全部配置音乐根，库外目标再由 store 的 allowed_symlink_dirs 放行。
	addWatchTreeWithAllowed(watcher, root, watched, excludes, nil)
}

// 首次全树订阅在后台 goroutine 中进行，但大曲库一次性连续 Add 几万个
// inotify 仍会瞬间打满 NAS 元数据 IO；每订阅一批目录短暂让出 CPU，既降低
// 突发压力，又保持单次订阅的整体延迟可接受。
const (
	watchSubscribeBatchSize  = 256
	watchSubscribeBatchPause = time.Millisecond
)

// addWatchTreeWithAllowed 用统一遍历原语订阅目录树。根必须是已解析的真实目录；
// 子目录软链/junction 只有目标落在允许根或 allowed_symlink_dirs 内才订阅。
func addWatchTreeWithAllowed(watcher *fsnotify.Watcher, root string, watched map[string]bool, excludes map[string]bool, dirs []string) {
	root = filepath.Clean(root)
	if st, err := os.Lstat(root); err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return
	}
	allowedRoots := watchAllowedRoots(root, dirs)
	policy := store.NewRootPolicy(allowedRoots)
	ruleCfg := watchRuleConfig(allowedRoots, excludes)
	added := 0
	_ = fswalk.Walk(root, fswalk.Options{
		FollowDirLinks: true,
		LinkAllowed: func(p string) bool {
			if !policy.CheckLoose(p).Allow {
				return false
			}
			// 软链授权只决定能否越出音乐根；解析后的目标经过隐藏/排除目录时
			// 同样不能订阅，避免 watch 增量把扫描已跳过的目录重新入库。
			return !scan.PathBlockedByScanRules(ruleCfg, p, policy.AllowedSymlinkRoots())
		},
		SkipName: func(name string, _ bool) bool {
			return strings.HasPrefix(name, ".") || excludes[name]
		},
		OnDir: func(e fswalk.Entry) error {
			watchSubscribeDir(watcher, e.Path, watched)
			added++
			if watchSubscribeBatchSize > 0 && added%watchSubscribeBatchSize == 0 {
				time.Sleep(watchSubscribeBatchPause)
			}
			return nil
		},
	})
}

// watchSubscribeDir 幂等订阅一个目录；失败记录到重试表，不能静默漏掉变化。
func watchSubscribeDir(watcher *fsnotify.Watcher, p string, watched map[string]bool) {
	if watchWatchedContains(watched, p) {
		return
	}
	err := watcher.Add(p)
	if err == nil {
		noteWatchSubscribe(true)
		watched[p] = true
		clearWatchFailed(p)
		return
	}
	noteWatchSubscribe(false)
	markWatchFailed(p, err)
}

func noteWatchSubscribe(ok bool) {
	watchRuntime.subscribeAttempts.Add(1)
	if ok {
		watchRuntime.subscribeSuccesses.Add(1)
		return
	}
	watchRuntime.subscribeFailures.Add(1)
}

func watchIsDirLink(p string) bool {
	li, err := os.Lstat(p)
	if err != nil {
		return false
	}
	return li.Mode()&os.ModeSymlink != 0 || (runtime.GOOS == "windows" && !li.IsDir())
}

// watchRootMap 维护「真实路径 -> 配置里的逻辑路径」映射，只在软链根时两者不同。
// 订阅、watched、removeWatchTree 必须用真实路径（inotify 上报的也是真实路径），
// 而 SafeInside、schedule、日志都用用户配置的逻辑路径，所以事件一进循环先映射回来。
type watchRootMap struct {
	pairs []watchRootPair
}

type watchRootPair struct {
	real    string
	logical string
}

// add 登记一个配置目录并返回其真实路径。
func (m *watchRootMap) add(dir string) string {
	logical := filepath.Clean(dir)
	real := watchRealRoot(logical)
	if real == logical {
		return real
	}
	m.addPair(real, logical)
	return real
}

// addRuntime 登记运行期新发现的目录软链/junction：真实目标路径订阅后，
// 事件名称是真实路径，必须能映射回库内逻辑路径，否则漏扫。
func (m *watchRootMap) addRuntime(real, logical string) {
	real = filepath.Clean(real)
	logical = filepath.Clean(logical)
	if real == "" || logical == "" || watchPathEqual(real, logical) {
		return
	}
	m.addPair(real, logical)
}

func (m *watchRootMap) addPair(real, logical string) {
	for _, p := range m.pairs {
		if watchPathEqual(p.real, real) && watchPathEqual(p.logical, logical) {
			return
		}
	}
	m.pairs = append(m.pairs, watchRootPair{real: real, logical: logical})
	// 长前缀优先：配置了 /lib 与 /lib/sub 这类嵌套根时按最具体的根映射。
	sort.Slice(m.pairs, func(i, j int) bool { return len(m.pairs[i].real) > len(m.pairs[j].real) })
}

// hasLogical 判断逻辑路径是否登记了运行期软链映射。
func (m *watchRootMap) hasLogical(logical string) bool {
	clean := filepath.Clean(logical)
	for _, p := range m.pairs {
		if watchPathEqual(p.logical, clean) {
			return true
		}
	}
	return false
}

// removeLogicalTree 删除被移除的逻辑路径（含其下嵌套软链）的映射，返回被删掉的 pair。
func (m *watchRootMap) removeLogicalTree(logical string) []watchRootPair {
	clean := filepath.Clean(logical)
	var removed []watchRootPair
	kept := m.pairs[:0]
	for _, p := range m.pairs {
		if watchPathEqual(p.logical, clean) || watchPathHasPrefix(p.logical, clean+string(os.PathSeparator)) {
			removed = append(removed, p)
			continue
		}
		kept = append(kept, p)
	}
	m.pairs = kept
	return removed
}

// hasReal 判断真实目标路径是否还有其它逻辑别名引用（例如用户配置了两个
// 软链目录指向同一真实专辑目录，删除其中一个不能取消另一个的监听）。
func (m *watchRootMap) hasReal(real string) bool {
	for _, p := range m.pairs {
		if watchPathEqual(p.real, real) {
			return true
		}
	}
	return false
}

// watchPathEqual 与 core.SamePath 共用同一平台语义，兼容 Windows 及 Unix
// 上大小写不敏感的 CIFS/exFAT 挂载。
func watchPathEqual(a, b string) bool {
	return core.SamePath(filepath.Clean(a), filepath.Clean(b))
}

// watchPathHasPrefix 与 watchPathEqual 保持同样的平台语义。
func watchPathHasPrefix(p, prefix string) bool {
	cleanPrefix := filepath.Clean(prefix)
	if core.SamePath(p, cleanPrefix) {
		return true
	}
	return core.PathHasPrefix(p, cleanPrefix)
}

// watchPathSuffix 返回 path 位于 dir 之下时的相对后缀（不含前导分隔符）。
// 不按 len(dir) 切 path：Unix 大小写不敏感挂载上，Unicode 大小写折叠后
// 字节长度可能与 dir 不同，按字节长度偏移会切错甚至越界。
func watchPathSuffix(path, dir string) (string, bool) {
	cleanPath := filepath.Clean(path)
	cleanDir := filepath.Clean(dir)
	if !core.PathHasPrefix(cleanPath, cleanDir) {
		return "", false
	}
	cur := cleanPath
	var parts []string
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", false
		}
		parts = append(parts, filepath.Base(cur))
		cur = parent
		if !core.SamePath(cur, cleanDir) {
			continue
		}
		for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
			parts[i], parts[j] = parts[j], parts[i]
		}
		return filepath.Join(parts...), true
	}
}

// toLogicalAll 返回真实路径对应的全部逻辑路径。允许用户同时配置同一个真实目录的
// 两个软链逻辑根，事件要分别映射回去，否则第二个逻辑根下的曲目不会增量更新。
func (m *watchRootMap) toLogicalAll(p string) []string {
	clean := filepath.Clean(p)
	// 保留嵌套配置根的全部逻辑映射（测试与行为约定：父根与子根都要返回），
	// 同一真实目录有多个逻辑别名时事件分别映射回每个逻辑根。
	out := make([]string, 0, len(m.pairs))
	seen := map[string]bool{}
	for _, pair := range m.pairs {
		var logical string
		switch {
		case watchPathEqual(clean, pair.real):
			logical = pair.logical
		default:
			suffix, ok := watchPathSuffix(clean, pair.real)
			if !ok {
				continue
			}
			sep := string(os.PathSeparator)
			logical = strings.TrimRight(pair.logical, sep) + sep + suffix
		}
		if !seen[logical] {
			seen[logical] = true
			out = append(out, logical)
		}
	}
	if len(out) == 0 {
		return []string{clean}
	}
	return out
}

// updateMusicDirs 在当前会话内应用音乐根集合的增删。返回 false 表示变化涉及
// 嵌套根/目录路径重叠，无法安全增量摘除，交给调用方重建会话兜底。
func (s *watchSession) updateMusicDirs(cfg *store.Config, newDirs []string) bool {
	removed, added := watchDirsDiff(s.dirs, newDirs)
	if watchRemovedContainsKept(removed, newDirs) {
		return false
	}
	for _, r := range removed {
		s.removeMusicRoot(r, newDirs)
	}
	s.dirs = newDirs
	s.policy = cfg.RootPolicyForRoots(newDirs)
	for _, d := range added {
		s.addMusicRoot(d)
	}
	return true
}

func watchDirsDiff(oldDirs, newDirs []string) (removed, added []string) {
	for _, d := range oldDirs {
		if !watchDirsContain(newDirs, d) {
			removed = append(removed, d)
		}
	}
	for _, d := range newDirs {
		if !watchDirsContain(oldDirs, d) {
			added = append(added, d)
		}
	}
	return removed, added
}

// watchRemovedContainsKept 判断被删除的根是否包含仍然保留的根：摘订阅会连带
// 拆掉保留根的子树，宁可重建会话也不在这里做前缀差量重订阅。
func watchRemovedContainsKept(removed, kept []string) bool {
	for _, r := range removed {
		for _, keep := range kept {
			if !watchPathEqual(keep, r) && watchPathHasPrefix(keep, r) {
				return true
			}
		}
	}
	return false
}

func (s *watchSession) removeMusicRoot(r string, kept []string) {
	// 删除的根位于保留根之下：事件仍由保留根的树订阅覆盖，只需清理映射。
	for _, keep := range kept {
		if !watchPathEqual(r, keep) && watchPathHasPrefix(r, keep) {
			s.roots.removeLogicalTree(r)
			return
		}
	}
	pairs := s.roots.removeLogicalTree(r)
	if len(pairs) == 0 {
		removeWatchTree(s.watcher, watchRealRoot(r), s.watched)
		return
	}
	for _, pair := range pairs {
		if !s.roots.hasReal(pair.real) {
			removeWatchTree(s.watcher, pair.real, s.watched)
		}
	}
}

func (s *watchSession) addMusicRoot(d string) {
	if !store.ValidMusicDir(d) {
		return
	}
	real := s.roots.add(d)
	if !watchWatchedContains(s.watched, real) {
		addWatchTreeWithAllowed(s.watcher, real, s.watched, s.excludes, s.dirs)
	}
	// 新根里可能已经有文件；先进防抖队列补一次扫描，避免订阅前的内容变化漏掉。
	s.schedule(filepath.Clean(d))
}

func watchDirsContain(dirs []string, dir string) bool {
	for _, d := range dirs {
		if watchPathEqual(d, dir) {
			return true
		}
	}
	return false
}

// watchSubscribeErr 给 inotify 上限不足这类部署问题补一句可执行的排查提示；
// 其它订阅错误保持原样交给外层日志。
func watchSubscribeErr(err error) error {
	if errors.Is(err, syscall.ENOSPC) {
		return fmt.Errorf("%w（inotify 监听上限不足，请调大 fs.inotify.max_user_watches）", err)
	}
	return err
}

// onConfigTick 每 30 秒兜底：补订阅失败的目录、兜底订阅「启动时不存在或
// 运行中被删除」的音乐根，并判断配置是否变化到需要重建会话。
func (s *watchSession) onConfigTick(sig *watchSig) bool {
	version := store.ConfigSnapshotVersion()
	if sig.enabled && sig.version != 0 && sig.version == version && !store.ConfigFileChanged() {
		s.retryFailedAndSubscribeRoots()
		return false
	}
	cur := store.LoadConfigSnapshot()
	sig.version = store.ConfigSnapshotVersion()
	if cur == nil || !cur.Watch.Enabled {
		return true
	}
	if watchDebounceFromSnapshot(cur) != sig.debounce || excludeSigSnapshot(cur) != sig.excludes ||
		allowedSymlinkSigSnapshot(cur) != sig.symlinks {
		return true
	}
	nowDirs := cur.MusicRoots()
	nowDirsKey := strings.Join(nowDirs, "\x00")
	if nowDirsKey != sig.dirs {
		// 只增删音乐根时在当前 watcher 上增量更新订阅，不关闭会话重扫整棵树：
		// 避免其它根的订阅被整体拆掉再重建，产生事件空窗与启动延迟。
		if !s.updateMusicDirs(cur, nowDirs) {
			return true
		}
		sig.dirs = nowDirsKey
	}
	s.retryFailedAndSubscribeRoots()
	return false
}

// retryFailedAndSubscribeRoots 重试订阅失败目录，并兜底订阅启动时不存在或
// 运行中被删除的音乐根，避免「新文件永不入库」。
func (s *watchSession) retryFailedAndSubscribeRoots() {
	retryFailedWatches(s.watcher, s.watched, s.excludes, s.dirs)
	for _, d := range s.dirs {
		if !store.ValidMusicDir(d) {
			continue
		}
		dc := filepath.Clean(d)
		real := s.roots.add(d)
		if watchWatchedContains(s.watched, real) {
			continue
		}
		before := len(s.watched)
		addWatchTreeWithAllowed(s.watcher, real, s.watched, s.excludes, s.dirs)
		if len(s.watched) > before {
			store.Logf("INFO", "Realtime watch: subscribing to root directory: "+d)
			s.schedule(dc)
		}
	}
}

package jobs

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 库变化实时监听：用 fsnotify（Linux 上是 inotify）订阅已配置的音乐目录，
// 只在真正发生 Create/Write/Rename/Remove/Chmod 时才做增量扫描，取代原先
// 「定时器每隔 N 分钟全库 walk 一遍找变化」的模式，与官方飞牛音乐/影视的
// 「实时监控文件更新」同一类推送式方案。
// 远程挂载 / 网盘目录通常收不到 inotify 事件，变化由用户在设置页点「立即
// 检查新增/变更」人工补漏（定时轮询已在 2.2.45 移除）；inotify 队列溢出时
// 会自动做一次全库扫描兜底。

// 实时监控的固定节奏：启动失败/无目录时 30 秒后重试，配置兜底订阅每
// 30 秒一次；目录防抖默认 30 秒，允许在 5–300 秒内调整。
// 用 var 而不是 const：常驻循环只有把节奏调小，测试才能跑到「配置关闭→
// 退出会话」与「无目录→空转一轮」这两条收尾路径。生产值不变。
var (
	watchLoopIdle        = 30 * time.Second
	watchConfigTick      = 30 * time.Second
	watchDebounceDefault = 30 * time.Second
	watchDebounceMin     = 5 * time.Second
	watchDebounceMax     = 300 * time.Second
)

// watchTempSuffixes 下载/中转过程中的中间文件：这些文件写完会被改名成正式
// 音频，若在写入过程中就扫描会读到半截文件，必须过滤。
var watchTempSuffixes = []string{
	".part", ".tmp", ".temp", ".aria2", ".!ut", ".crdownload",
	".download", ".partial", ".~tmp", ".swp",
}

var (
	watchFailMu sync.Mutex
	watchFailed = map[string]bool{}
)

func markWatchFailed(path string, err error) {
	watchFailMu.Lock()
	first := !watchFailed[path]
	watchFailed[path] = true
	watchFailMu.Unlock()
	if first {
		Logf("WARN", fmt.Sprintf("Realtime watch cannot subscribe to %s: %v", path, err))
	}
}

func clearWatchFailed(path string) {
	watchFailMu.Lock()
	delete(watchFailed, path)
	watchFailMu.Unlock()
}

func failedWatchDirs() []string {
	watchFailMu.Lock()
	defer watchFailMu.Unlock()
	out := make([]string, 0, len(watchFailed))
	for p := range watchFailed {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// isWatchablePath 判断一个事件路径是否值得触发增量扫描。
// 返回 (dir, ok)：ok 时 dir 是需要重新扫描的目录。
func isWatchablePath(path string, cfg map[string]any) (string, bool) {
	if path == "" {
		return "", false
	}
	base := filepath.Base(path)
	// 隐藏文件/目录（. 开头）跳过，但目录本身的变化要看其子项
	if strings.HasPrefix(base, ".") && base != "." && base != ".." {
		return "", false
	}
	low := strings.ToLower(base)
	for _, suf := range watchTempSuffixes {
		if strings.HasSuffix(low, suf) {
			return "", false
		}
	}
	// 只监听音乐目录内的路径。这里既接受真实路径在库内，也接受字面路径在
	// 配置的音乐根内：扫描会跟进库内指向其它卷的软链专辑目录，监听既然
	// 也要跟进这些软链，事件路径就可能是「逻辑库内、真实目标在库外」。
	if !watchPathInsideDirs(path, store.MusicDirs(cfg)) {
		return "", false
	}
	// Watch 创建/删除目录本身：目录名可能是临时下载目录，按扩展名判断不到，
	// 放行由调用方决定是否递归；这里统一放行目录，交给 ScanLibraryIn 过滤内容。
	if st, err := os.Stat(path); err == nil && st.IsDir() {
		return filepath.Clean(path), true
	}
	ext := strings.ToLower(filepath.Ext(path))
	// .cue 也要看：cue 里改了曲目/顺序，整张专辑的分轨结果会变。
	if !store.IsAudioExt(ext) && ext != ".lrc" && ext != ".cue" {
		return "", false
	}
	return filepath.Clean(filepath.Dir(path)), true
}

// watchEventMask 只订阅对曲库有意义的事件。Chmod 也订阅：部分下载器写完
// 只 chmod 不 rename，可据此判断文件已完成；纯 Chmod（== Chmod，无 Write）
// 在事件循环里过滤，避免 Syncthing/ACL 工具的权限刷新触发空扫。
const watchEventMask = fsnotify.Create | fsnotify.Write | fsnotify.Rename | fsnotify.Remove | fsnotify.Chmod

// StartMusicWatcher 常驻监听所有音乐目录。配置变更（目录增删）时自动重建
// watcher：每 30 秒比对一次配置的目录集合，变化则重订阅。
func (m *Manager) StartMusicWatcher() {
	m.watchMu.Lock()
	if m.watchRunning {
		m.watchMu.Unlock()
		return
	}
	m.watchRunning = true
	m.watchMu.Unlock()

	// 接口登记的「搬过文件的目录」由这个循环补扫，与实时会话互不依赖。
	startRescanLoop(m)

	go func() {
		// 永不主动退出：watch 关闭/配置变化时会话自检返回，这里下一轮循环
		// 会以 30 秒间隔重新评估，重新开启时自动恢复监听。
		// carry 是上一轮会话退出时因扫描槽位被占而没来得及触发的目录：
		// 会话对象随后销毁，必须由外层循环保留并交给下一轮，否则变化静默丢失。
		var carry []string
		for {
			// 单次会话单独兜底：fsnotify 或会话逻辑出一次 panic，只该中断这一轮，
			// 不能让整个监听 goroutine 消失（那之后再也不会有实时检测）。
			func() {
				defer store.RecoverLog("目录监听", func() { time.Sleep(watchLoopIdle) })
				carry = watchSessionOnce(m, carry)
			}()
		}
	}()
}

// watchSessionOnce 跑一轮监听评估：watch 关闭时按空闲间隔等待后返回，
// 开启时进入一次 watcher 会话直到配置变化。返回未能立即触发的待扫目录，
// 交回上层循环保留并重试。
func watchSessionOnce(m *Manager, carry []string) []string {
	cfg := store.LoadConfig()
	w, _ := cfg["watch"].(map[string]any)
	if w == nil || !core.Truthy(w["enabled"]) {
		carry = sortedUniqueDirs(carry)
		if len(carry) > 0 {
			if m.startWatchScan(carry) == nil {
				// 槽位仍被占用：保留到下一轮重试，不能丢。
				time.Sleep(watchLoopIdle)
				return carry
			}
			return nil
		}
		time.Sleep(watchLoopIdle)
		return nil
	}
	debounce := time.Duration(int(core.NumOr(w["debounce_seconds"], float64(watchDebounceDefault/time.Second)))) * time.Second
	if debounce < watchDebounceMin {
		debounce = watchDebounceMin
	}
	if debounce > watchDebounceMax {
		debounce = watchDebounceMax
	}
	// 一次 watcher 会话：订阅当前全部目录，直到配置变化时退出重建。
	return runWatchSessionWithManager(cfg, store.MusicDirs(cfg), debounce, m, carry)
}

func retryFailedWatches(watcher *fsnotify.Watcher, watched map[string]bool, excludes map[string]bool, dirs []string) {
	for _, dir := range failedWatchDirs() {
		if watched[dir] {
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
		// 失败的目录若是软链，重试前也要核对边界：白名单被撤销后不能把
		// 之前失败的库外软链重新订阅回来。
		if watchIsDirLink(dir) && !store.SafeInsideLoose(dir, dirs) {
			clearWatchFailed(dir)
			continue
		}
		if err := watcher.Add(dir); err == nil {
			watched[dir] = true
			clearWatchFailed(dir)
		} else {
			markWatchFailed(dir, err)
		}
	}
}

// excludeSig 把 exclude_dirs 归一成一个可比较的签名（排序后拼接），
// 用于会话重建判断。
func excludeSig(cfg map[string]any) string {
	m := store.ExcludeDirs(cfg)
	if len(m) == 0 {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, "\x00")
}

func removeWatchTree(watcher *fsnotify.Watcher, root string, watched map[string]bool) {
	prefix := root + string(os.PathSeparator)
	for p := range watched {
		if p != root && !strings.HasPrefix(p, prefix) {
			continue
		}
		delete(watched, p)
		clearWatchFailed(p)
		_ = watcher.Remove(p)
	}
}

// watchRealRoot 返回真正交给 inotify 订阅的路径。音乐目录本身是软链、或父目录
// 是软链时，必须解析到目标目录：inotify 不跟随软链，filepath.Walk 见到软链根
// （Lstat 语义）会直接当作非目录跳过，一个子目录都订阅不到。
// 解析失败时退回 Clean 后的原路径，让订阅失败进入 30 秒重试流程。
func watchRealRoot(dir string) string {
	clean := filepath.Clean(dir)
	real, err := store.ResolveWalkRoot(clean)
	if err != nil || real == "" {
		return clean
	}
	return filepath.Clean(real)
}

// watchSession 是一次实时订阅会话的状态：订阅表、软链根映射、待扫目录与
// 防抖计时器。会话在配置（目录/防抖/排除）变化时整体结束，由上层重建。
type watchSession struct {
	m        *Manager
	cfg      map[string]any
	dirs     []string
	debounce time.Duration
	watcher  *fsnotify.Watcher
	watched  map[string]bool
	excludes map[string]bool
	roots    *watchRootMap
	pending  map[string]bool
	timer    *time.Timer
	timerC   <-chan time.Time
	tick     *time.Ticker
}

// watchSig 是会触发会话重建的配置量：音乐目录集合、防抖时长、排除目录与软链白名单。
type watchSig struct {
	dirs     string
	debounce time.Duration
	excludes string
	symlinks string
}

// runWatchSession 订阅 dirs 下的所有子目录，聚合事件并按目录防抖后触发
// startWatchScan。会话在 configs 的目录集合变化时返回，让上层重建。
func runWatchSession(cfg map[string]any, dirs []string, debounce time.Duration) []string {
	return runWatchSessionWithManager(cfg, dirs, debounce, Default, nil)
}

func runWatchSessionWithManager(cfg map[string]any, dirs []string, debounce time.Duration, m *Manager, carry []string) []string {
	s := &watchSession{
		m: m, cfg: cfg, dirs: dirs, debounce: debounce,
		watched:  map[string]bool{},
		excludes: store.ExcludeDirs(cfg),
		// 软链根：订阅用 EvalSymlinks 后的真实路径，事件再映射回逻辑路径。
		roots:   &watchRootMap{},
		pending: map[string]bool{},
	}
	// 上一轮会话退出时没来得及触发的目录在新会话里继续按防抖重试。
	for _, d := range carry {
		if d != "" {
			s.pending[filepath.Clean(d)] = true
		}
	}
	if !s.open() {
		return s.pendingList()
	}
	defer s.watcher.Close()
	if !s.subscribe() {
		return s.pendingList()
	}
	if len(s.pending) > 0 {
		s.arm()
	}
	sig := watchSig{dirs: strings.Join(dirs, "\x00"), debounce: debounce, excludes: excludeSig(cfg), symlinks: allowedSymlinkSig(cfg)}
	s.tick = time.NewTicker(watchConfigTick)
	defer s.tick.Stop()
	defer s.stopTimer()
	for {
		if s.step(&sig) {
			s.flush()
			return s.pendingList()
		}
	}
}

func (s *watchSession) pendingList() []string {
	out := make([]string, 0, len(s.pending))
	for d := range s.pending {
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

func (s *watchSession) open() bool {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		Logf("WARN", "Failed to start realtime watch: "+err.Error())
		time.Sleep(watchLoopIdle)
		return false
	}
	s.watcher = watcher
	return true
}

// subscribe 首次订阅配置的音乐目录；一个都没订阅上时不退出等 30 秒，
// 而是保留会话让 configTick 重试（inotify 上限释放后即可自动恢复）。
func (s *watchSession) subscribe() bool {
	for _, d := range s.dirs {
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			addWatchTreeWithAllowed(s.watcher, s.roots.add(d), s.watched, s.excludes, s.dirs)
		}
	}
	if len(s.watched) == 0 {
		if len(s.dirs) == 0 {
			Logf("WARN", "Realtime watch has no music directory to watch")
			time.Sleep(watchLoopIdle)
			return false
		}
		Logf("WARN", "Realtime watch has not subscribed to any directory yet; retrying every 30 seconds")
	}
	Logf("INFO", fmt.Sprintf("Realtime watch started: %d directories, debounce %ds", len(s.watched), int(s.debounce.Seconds())))
	return true
}

// step 处理一次 select；返回 true 表示会话该结束了（调用方负责 flush）。
func (s *watchSession) step(sig *watchSig) bool {
	select {
	case <-s.tick.C:
		return s.onConfigTick(sig)
	case ev, ok := <-s.watcher.Events:
		if !ok {
			return true // watcher 意外关闭前先处理已聚合的变化，避免漏扫
		}
		s.onEvent(ev)
	case err, ok := <-s.watcher.Errors:
		if !ok {
			return true
		}
		Logf("WARN", "Realtime watch event error: "+err.Error())
		s.retryAndRequeue()
	case <-s.timerC:
		s.flush()
	}
	return false
}

// onConfigTick 每 30 秒兜底：补订阅失败的目录、兜底订阅「启动时不存在或
// 运行中被删除」的音乐根，并判断配置是否变化到需要重建会话。
func (s *watchSession) onConfigTick(sig *watchSig) bool {
	retryFailedWatches(s.watcher, s.watched, s.excludes, s.dirs)
	cur := store.LoadConfig()
	// 根目录在启动时不存在（NAS 挂载未就绪）或运行中被删除后，会话里
	// 就没有它的订阅；:337 的处理还会把根自己从 watched 摘掉。这里每
	// 30 秒对配置的音乐目录做一次兜底订阅，避免「新文件永不入库」。
	for _, d := range store.MusicDirs(cur) {
		dc := filepath.Clean(d)
		real := s.roots.add(d)
		if s.watched[real] {
			continue
		}
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			before := len(s.watched)
			addWatchTreeWithAllowed(s.watcher, real, s.watched, s.excludes, s.dirs)
			if len(s.watched) > before {
				Logf("INFO", "Realtime watch: subscribing to root directory: "+d)
				s.schedule(dc)
			}
		}
	}
	w, _ := cur["watch"].(map[string]any)
	nowDirs := strings.Join(store.MusicDirs(cur), "\x00")
	nowDebounce := watchDebounceOf(w)
	// exclude_dirs 变化也要重建会话：已经订阅的目录不会因为被排除
	// 而自动取消订阅，会持续上报事件、触发防抖扫描和日志噪音。
	if w == nil || !core.Truthy(w["enabled"]) || nowDirs != sig.dirs ||
		nowDebounce != sig.debounce || excludeSig(cur) != sig.excludes ||
		allowedSymlinkSig(cur) != sig.symlinks {
		return true
	}
	return false
}

func (s *watchSession) onEvent(ev fsnotify.Event) {
	// 纯 Chmod 事件直接过滤：Syncthing / ACL 工具会做纯权限刷新，放行会
	// 触发一轮只读到空变化的防抖扫描。用「等于」而不是位与：Write|Chmod
	// 组合（下载器写完只 chmod 落盘）仍要处理，只有单独的 Chmod 是噪音。
	if ev.Op == fsnotify.Chmod {
		return
	}
	// 新目录出现/目录被重命名进库时补订阅，否则该目录内的后续文件事件会
	// 丢失。Rename 也要处理：从库外整体拖入一张专辑时，inotify 只给 Rename。
	if ev.Op&(fsnotify.Create|fsnotify.Rename) != 0 {
		s.onNewPath(ev.Name)
	}
	if ev.Op&watchEventMask == 0 {
		return
	}
	// 目录被删除/移出库时，事件路径已不存在，按扩展名白名单会被过滤掉。
	// 必须重扫父目录，否则整专辑删除后曲库里会留下幽灵曲目。
	if ev.Op&(fsnotify.Remove|fsnotify.Rename) != 0 {
		cleanName := filepath.Clean(ev.Name)
		// Remove 事件按已消失处理；Rename 既可能是移出（旧路径消失），也可能
		// 是移入（新路径刚出现，已由 onNewPath 订阅），路径仍存在时不拆订阅，
		// 避免刚登记软链映射又被同一条 Rename 事件立刻拆掉。
		if s.watched[cleanName] || s.roots.hasLogical(cleanName) {
			remove := true
			if ev.Op&fsnotify.Rename != 0 {
				if _, statErr := os.Stat(cleanName); statErr == nil {
					remove = false
				}
			}
			if remove {
				s.onRemovedDir(ev.Name)
			}
		}
	}
	for _, eventPath := range s.roots.toLogicalAll(ev.Name) {
		if dir, ok := isWatchablePath(eventPath, s.cfg); ok {
			s.schedule(dir)
		}
	}
}

// onNewPath 新目录出现时补订阅，并把该目录直接纳入防抖重扫。
func (s *watchSession) onNewPath(name string) {
	// 事件路径是订阅时的真实路径；逻辑路径才是配置里的音乐目录。
	// 同一真实目录可能配置了多个软链根，每个逻辑根都要补扫。
	evReal := filepath.Clean(name)
	created := false
	for _, evLogical := range s.roots.toLogicalAll(evReal) {
		if st, err := os.Stat(evLogical); err != nil || !st.IsDir() || !watchPathInsideDirs(evLogical, s.dirs) {
			continue
		}
		base := filepath.Base(evLogical)
		if strings.HasPrefix(base, ".") || s.excludes[base] {
			continue
		}
		created = true
		// 运行期新增的软链目录：登记真实目标 ↔ 逻辑路径映射，后续真实路径
		// 事件才能映射回库内，删除软链时也能识别并取消目标订阅。
		if watchIsDirLink(evLogical) {
			if target, rerr := store.ResolveWalkRoot(evLogical); rerr == nil && target != "" {
				s.roots.addRuntime(target, evLogical)
			}
		}
		// 关键：补订阅前后，目录内可能已经在创建文件（例如一次性
		// 复制整张专辑），这些文件的 Create 事件发生在订阅生效前会
		// 永久丢失。所以每次发现新目录都无条件把该目录纳入防抖重扫，
		// 用一次目录枚举兜住事件空窗期，而不是只依赖后续文件事件。
		s.schedule(evLogical)
	}
	if created {
		// 运行期新增的可能是软链专辑目录：直接交给 addWatchTree 会因 isRoot
		// 的 Lstat 看到软链而整棵子树都不订阅，必须先解析成真实目录。
		watchRoot, rerr := store.ResolveWalkRoot(evReal)
		if rerr != nil {
			watchRoot = evReal
		}
		addWatchTreeWithAllowed(s.watcher, watchRoot, s.watched, s.excludes, s.dirs)
	}
}

// onRemovedDir 目录被删/移出库：取消订阅并重扫父目录，清掉幽灵曲目。
func (s *watchSession) onRemovedDir(name string) {
	clean := filepath.Clean(name)
	removedPairs := s.roots.removeLogicalTree(clean)
	for _, pair := range removedPairs {
		if !s.roots.hasReal(pair.real) {
			removeWatchTree(s.watcher, pair.real, s.watched)
		}
	}
	if s.watched[clean] {
		removeWatchTree(s.watcher, clean, s.watched)
	}
	scheduled := map[string]bool{}
	scheduleParent := func(p string) {
		if p == "" || p == "." {
			return
		}
		if scheduled[p] {
			return
		}
		if watchPathInsideDirs(p, s.dirs) {
			scheduled[p] = true
			s.schedule(p)
		}
	}
	for _, pair := range removedPairs {
		scheduleParent(filepath.Dir(pair.logical))
	}
	for _, logical := range s.roots.toLogicalAll(clean) {
		scheduleParent(filepath.Dir(logical))
	}
	for _, parent := range s.roots.toLogicalAll(filepath.Dir(clean)) {
		scheduleParent(parent)
	}
}

// retryAndRequeue 处理 watcher 错误：任何错误都可能已经丢事件，不区分
// overflow，统一把配置的音乐目录纳入一次防抖重扫兜底（错误很少发生，
// 不会变成周期全扫）。
func (s *watchSession) retryAndRequeue() {
	retryFailedWatches(s.watcher, s.watched, s.excludes, s.dirs)
	for _, d := range s.dirs {
		s.pending[d] = true
	}
	s.arm()
}

// arm 重置防抖计时器：最后一个事件后 debounce 秒触发 flush。
func (s *watchSession) arm() {
	if s.timer == nil {
		s.timer = time.NewTimer(s.debounce)
		s.timerC = s.timer.C
		return
	}
	// Go 1.23 之前，timer 已触发但 tick 还没被 select 取走时 Reset 不会
	// 清掉旧 tick，flush 会提前一轮执行。先非阻塞 drain 再 Reset。
	select {
	case <-s.timerC:
	default:
	}
	s.timer.Reset(s.debounce)
}

func (s *watchSession) stopTimer() {
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
		s.timerC = nil
	}
}

// flush 触发一轮扫描；槽位被占用时把目录放回队列稍后重试。
func (s *watchSession) flush() {
	s.stopTimer()
	if len(s.pending) == 0 {
		return
	}
	dirs := make([]string, 0, len(s.pending))
	for d := range s.pending {
		dirs = append(dirs, d)
	}
	s.pending = map[string]bool{}
	sort.Strings(dirs)
	if s.manager().startWatchScan(dirs) == nil {
		// 扫描槽位被手动扫描/自动任务占用：目录放回队列稍后重试，
		// 否则这批变化无法入库（定时任务已移除，不能等兜底）。
		for _, d := range dirs {
			s.pending[d] = true
		}
		s.arm()
	}
}

func (s *watchSession) schedule(dir string) {
	s.pending[dir] = true
	s.arm()
}

func (s *watchSession) manager() *Manager {
	if s != nil && s.m != nil {
		return s.m
	}
	return Default
}

package jobs

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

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
		store.Logf("WARN", fmt.Sprintf("Realtime watch cannot subscribe to %s: %v", path, watchSubscribeErr(err)))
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

// isWatchablePathWithPolicy 判断一个事件路径是否值得触发增量扫描。
// 返回 (dir, ok)：ok 时 dir 是需要重新扫描的目录。
// 生产事件循环复用会话已编译的策略，避免每处理一条事件重建 RootPolicy。
func isWatchablePathWithPolicy(path string, policy *store.RootPolicy) (string, bool) {
	if policy == nil {
		policy = store.LoadRootPolicy()
	}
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
	if !policy.CheckLoose(path).Allow {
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

// waitWatchIdle 等待一个监听空闲周期；ctx 取消时立即返回 false，避免优雅关闭
// 还要白等 30 秒的 watchLoopIdle。
func waitWatchIdle(ctx context.Context) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	timer := time.NewTimer(watchLoopIdle)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// StartMusicWatcher 常驻监听所有音乐目录。配置变更（目录增删）时自动重建
// watcher：每 30 秒比对一次配置的目录集合，变化则重订阅。
func (m *Manager) StartMusicWatcher() {
	m.StartMusicWatcherContext(context.Background())
}

// StartMusicWatcherContext 启动常驻监听，ctx 取消时后台循环（含重扫循环与
// 空闲等待）会尽快退出，不再发起新的监听扫描；幂等：已有监听在跑时直接返回。
func (m *Manager) StartMusicWatcherContext(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	m.watchMu.Lock()
	if m.watchRunning {
		m.watchMu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	m.watchRunning = true
	m.watchCancel = cancel
	m.watchDone = done
	m.watchMu.Unlock()

	// 接口登记的「搬过文件的目录」由这个循环补扫，与实时会话互不依赖。
	// 记录本次拉起的补扫退出通道，监听循环退出时先等它收尾，保证停止后
	// 可以立即重新启动，不会撞上尚未复位状态的旧补扫循环。
	rescanDone := startRescanLoop(runCtx, m)

	go func() {
		defer func() {
			cancel()
			if rescanDone != nil {
				<-rescanDone
			}
			m.watchMu.Lock()
			if m.watchDone == done {
				m.watchRunning = false
				m.watchCancel = nil
				m.watchDone = nil
			}
			m.watchMu.Unlock()
			close(done)
		}()
		runMusicWatchLoop(runCtx, m, watchSessionOnceContext)
	}()
}

// runMusicWatchLoop 反复运行监听会话，直到 ctx 取消或进程退出：watch 关闭/
// 配置变化时会话自检返回，这里下一轮会以 30 秒间隔重新评估，重新开启时自动
// 恢复监听。carry 是上一轮会话退出时因扫描槽位被占而没来得及触发的目录：
// 会话对象随后销毁，必须由外层循环保留并交给下一轮；ctx 在会话退出瞬间
// 已取消时，来不及再开下一轮，也要把 carry 登记到补扫队列，交给停服持久化。
func runMusicWatchLoop(runCtx context.Context, m *Manager, runSession func(context.Context, *Manager, []string) []string) {
	var carry []string
	for {
		if runCtx.Err() != nil {
			if len(carry) > 0 {
				RequestRescan(carry...)
			}
			return
		}
		// 单次会话单独兜底：fsnotify 或会话逻辑出一次 panic，只该中断这一轮，
		// 不能让整个监听循环消失（那之后再也不会有实时检测）。
		func() {
			defer store.RecoverLog("目录监听", func() { waitWatchIdle(runCtx) })
			carry = runSession(runCtx, m, carry)
		}()
	}
}

// StopMusicWatcher 取消由 StartMusicWatcherContext 启动的监听循环并等待其退出。
// 不取消正在执行的扫描任务（由调用方等待任务空闲收尾）。
func (m *Manager) StopMusicWatcher() {
	waitBackgroundDone(context.Background(), m.beginStopMusicWatcher())
}

// beginStopMusicWatcher 发出取消并返回退出通道，调用方随后按需要限时等待。
func (m *Manager) beginStopMusicWatcher() chan struct{} {
	if m == nil {
		return nil
	}
	m.watchMu.Lock()
	cancel, done := m.watchCancel, m.watchDone
	m.watchMu.Unlock()
	if cancel != nil {
		cancel()
	}
	return done
}

// waitBackgroundDone 等待后台循环退出通道；ctx 到期返回 false，不把关闭流程
// 无限拖在卡死的挂载目录或慢速盘文件搬运上。
func waitBackgroundDone(ctx context.Context, done chan struct{}) bool {
	if done == nil {
		return true
	}
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}

// StopBackgroundContext 取消并等待后台循环（目录监听/重扫、自动入库轮询）
// 退出；同时发出两路取消，再在 ctx 的时限内等待，超时返回 false。返回 false
// 只表示对应循环尚未退出（通常卡在慢盘 IO），调用方继续走有界的任务收尾窗口，
// 避免把停服拖到被外部强杀。
func (m *Manager) StopBackgroundContext(ctx context.Context) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	var dones []chan struct{}
	if m != nil {
		dones = append(dones, m.beginStopMusicWatcher())
	}
	dones = append(dones, beginStopRescanLoop())
	dones = append(dones, beginStopAutoIngest())
	ok := true
	for _, done := range dones {
		if !waitBackgroundDone(ctx, done) {
			ok = false
		}
	}
	return ok
}

// watchSessionOnce 跑一轮监听评估：watch 关闭时按空闲间隔等待后返回，
// 开启时进入一次 watcher 会话直到配置变化。返回未能立即触发的待扫目录，
// 交回上层循环保留并重试。
func watchSessionOnce(m *Manager, carry []string) []string {
	return watchSessionOnceContext(context.Background(), m, carry)
}

func watchSessionOnceContext(ctx context.Context, m *Manager, carry []string) []string {
	if ctx == nil {
		ctx = context.Background()
	}
	snap := store.LoadConfigSnapshot()
	if snap == nil || !snap.Watch.Enabled {
		carry = sortedUniqueDirs(carry)
		if len(carry) > 0 {
			if ctx.Err() != nil {
				return carry
			}
			if m.startWatchScan(carry) == nil {
				// 槽位仍被占用：保留到下一轮重试，不能丢。
				waitWatchIdle(ctx)
				return carry
			}
			return nil
		}
		waitWatchIdle(ctx)
		return nil
	}
	// 会话直接消费同一份类型化快照：不再为配置边界克隆整份 map。
	dirs := snap.MusicRoots()
	return runWatchSessionWithManagerContext(ctx, snap, dirs, watchDebounceFromSnapshot(snap), m, carry)
}

// excludeSigSnapshot 把 exclude_dirs 归一成一个可比较的签名（排序后拼接），
// 用于会话重建判断。
func excludeSigSnapshot(cfg *store.Config) string {
	if cfg == nil || len(cfg.ExcludeDirs) == 0 {
		return ""
	}
	set := map[string]bool{}
	for _, d := range cfg.ExcludeDirs {
		set[d] = true
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, "\x00")
}

func removeWatchTree(watcher *fsnotify.Watcher, root string, watched map[string]bool) {
	prefix := filepath.Clean(root) + string(os.PathSeparator)
	for p := range watched {
		if !watchPathEqual(p, root) && !watchPathHasPrefix(p, prefix) {
			continue
		}
		delete(watched, p)
		clearWatchFailed(p)
		_ = watcher.Remove(p)
	}
}

// watchWatchedContains 按平台路径语义（Windows / 大小写不敏感挂载）查找订阅表，
// 避免事件路径大小写与订阅时不一致导致漏拆订阅。
// 绝大多数路径大小写完全一致：先走 map 的 O(1) 精确命中；未命中才按平台语义
// 扫描候选，并且只在大小写折叠相同的候选上调用同一性比较（Linux 下仅此路径
// 可能做 stat 确认大小写不敏感挂载），避免订阅 N 个目录时退化成 O(n²) 系统调用。
func watchWatchedContains(watched map[string]bool, p string) bool {
	clean := filepath.Clean(p)
	if watched[clean] {
		return true
	}
	if runtime.GOOS == "windows" {
		for k := range watched {
			if strings.EqualFold(k, clean) {
				return true
			}
		}
		return false
	}
	for k := range watched {
		if strings.EqualFold(k, clean) && watchPathEqual(k, clean) {
			return true
		}
	}
	return false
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
	ctx      context.Context
	dirs     []string
	policy   *store.RootPolicy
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

// pathInsideLibrary 用会话内复用的策略快照校验事件/目录路径；配置或软链
// 白名单变化时会话整体重建，因此不会沿用旧配置。
func (s *watchSession) pathInsideLibrary(p string) bool {
	if s.policy == nil {
		return watchPathInsideDirs(p, s.dirs)
	}
	return s.policy.CheckLoose(p).Allow
}

// watchSig 是会触发会话重建的配置量：音乐目录集合、防抖时长、排除目录与软链白名单。
type watchSig struct {
	dirs     string
	debounce time.Duration
	excludes string
	symlinks string
	// version 是最近一次读取配置时的快照版本；与 ConfigFileChanged 一起让
	// 30 秒巡检在配置未变时跳过 LoadConfig 深拷贝。
	version uint64
	// enabled 记录会话建立时 watch 是否开启；关闭时每轮都必须重新评估并退出。
	enabled bool
}

// runWatchSession 订阅 dirs 下的所有子目录，聚合事件并按目录防抖后触发
// startWatchScan。会话在 configs 的目录集合变化时返回，让上层重建。
func runWatchSession(cfg *store.Config, dirs []string, debounce time.Duration) []string {
	return runWatchSessionWithManager(cfg, dirs, debounce, Default, nil)
}

func runWatchSessionWithManager(cfg *store.Config, dirs []string, debounce time.Duration, m *Manager, carry []string) []string {
	return runWatchSessionWithManagerContext(context.Background(), cfg, dirs, debounce, m, carry)
}

func runWatchSessionWithManagerContext(ctx context.Context, cfg *store.Config, dirs []string, debounce time.Duration, m *Manager, carry []string) []string {
	if ctx == nil {
		ctx = context.Background()
	}
	watchRuntime.sessionStarts.Add(1)
	s := &watchSession{
		m: m, ctx: ctx, dirs: dirs, policy: cfg.RootPolicyForRoots(dirs), debounce: debounce,
		watched:  map[string]bool{},
		excludes: excludeMapSnapshot(cfg),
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
	sig := watchSig{dirs: strings.Join(dirs, "\x00"), debounce: debounce, excludes: excludeSigSnapshot(cfg),
		symlinks: allowedSymlinkSigSnapshot(cfg), version: store.ConfigSnapshotVersion(),
		enabled: cfg != nil && cfg.Watch.Enabled}
	s.tick = time.NewTicker(watchConfigTick)
	defer s.tick.Stop()
	defer s.stopTimer()
	for {
		if s.step(&sig) {
			if ctx.Err() != nil {
				s.stopTimer()
				return s.pendingList()
			}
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

func (s *watchSession) sessionContext() context.Context {
	if s != nil && s.ctx != nil {
		return s.ctx
	}
	return context.Background()
}

func (s *watchSession) open() bool {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		store.Logf("WARN", "Failed to start realtime watch: "+err.Error())
		waitWatchIdle(s.sessionContext())
		return false
	}
	s.watcher = watcher
	return true
}

// subscribe 首次订阅配置的音乐目录；一个都没订阅上时不退出等 30 秒，
// 而是保留会话让 configTick 重试（inotify 上限释放后即可自动恢复）。
func (s *watchSession) subscribe() bool {
	for _, d := range s.dirs {
		if store.ValidMusicDir(d) {
			addWatchTreeWithAllowed(s.watcher, s.roots.add(d), s.watched, s.excludes, s.dirs)
		}
	}
	if len(s.watched) == 0 {
		if len(s.dirs) == 0 {
			store.Logf("WARN", "Realtime watch has no music directory to watch")
			waitWatchIdle(s.sessionContext())
			return false
		}
		store.Logf("WARN", "Realtime watch has not subscribed to any directory yet; retrying every 30 seconds")
	}
	store.Logf("INFO", fmt.Sprintf("Realtime watch started: %d directories, debounce %ds", len(s.watched), int(s.debounce.Seconds())))
	return true
}

// step 处理一次 select；返回 true 表示会话该结束了（调用方负责 flush）。
func (s *watchSession) step(sig *watchSig) bool {
	select {
	case <-s.sessionContext().Done():
		return true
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
		store.Logf("WARN", "Realtime watch event error: "+err.Error())
		s.retryAndRequeue()
	case <-s.timerC:
		s.flush()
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
		if watchWatchedContains(s.watched, cleanName) || s.roots.hasLogical(cleanName) {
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
		if dir, ok := isWatchablePathWithPolicy(eventPath, s.policy); ok {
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
		if st, err := os.Stat(evLogical); err != nil || !st.IsDir() || !s.pathInsideLibrary(evLogical) {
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
		if !store.ValidMusicDir(watchRoot) {
			return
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
	if watchWatchedContains(s.watched, clean) {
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
		if s.pathInsideLibrary(p) {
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

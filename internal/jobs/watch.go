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
// 「定时器每隔 N 分钟全库 walk 一遍找变化」的模式。
//
// 与官方飞牛音乐/影视的「实时监控文件更新」是同一类推送式方案。
// 注意：远程挂载 / 网盘目录通常收不到 inotify 事件，这类目录的变化由用户
// 在设置页点「立即检查新增/变更」人工补漏（定时轮询已在 2.2.45 移除）。
// 另外 inotify 队列溢出时会触发一次全库扫描兜底。

// watchTempSuffixes 下载/中转过程中的中间文件：这些文件写完会被改名成正式
// 音频，若在写入过程中就扫描会读到半截文件，必须过滤。
var watchTempSuffixes = []string{
	".part", ".tmp", ".temp", ".aria2", ".!ut", ".crdownload",
	".download", ".partial", ".~tmp", ".swp",
}

var (
	watchMu      sync.Mutex
	watchRunning bool
	watchFailMu  sync.Mutex
	watchFailed  = map[string]bool{}
)

func markWatchFailed(path string, err error) {
	watchFailMu.Lock()
	first := !watchFailed[path]
	watchFailed[path] = true
	watchFailMu.Unlock()
	if first {
		Logf("WARN", fmt.Sprintf("实时监控无法订阅 %s：%v", path, err))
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

// IsWatchablePath 判断一个事件路径是否值得触发增量扫描。
// 返回 (dir, ok)：ok 时 dir 是需要重新扫描的目录。
func IsWatchablePath(path string, cfg core.Obj) (string, bool) {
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
	// Watch 创建/删除目录本身：目录名可能是临时下载目录，按扩展名判断不到，
	// 放行由调用方决定是否递归；这里统一放行目录，交给 ScanLibraryIn 过滤内容。
	if st, err := os.Stat(path); err == nil && st.IsDir() {
		return filepath.Clean(path), true
	}
	ext := strings.ToLower(filepath.Ext(path))
	if !store.IsAudioExt(ext) && ext != ".lrc" {
		return "", false
	}
	// 只监听音乐目录内的路径，避免无关目录（软链指向库外）触发扫描
	dirs := store.MusicDirs(cfg)
	if !store.SafeInside(path, dirs) {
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
func StartMusicWatcher() {
	watchMu.Lock()
	if watchRunning {
		watchMu.Unlock()
		return
	}
	watchRunning = true
	watchMu.Unlock()

	go func() {
		// 永不主动退出：watch 关闭/配置变化时会话自检返回，这里下一轮循环
		// 会以 30 秒间隔重新评估，重新开启时自动恢复监听。
		for {
			cfg := store.LoadConfig()
			w, _ := cfg["watch"].(core.Obj)
			if w == nil || !core.Truthy(w["enabled"]) {
				time.Sleep(30 * time.Second)
				continue
			}
			debounce := int(core.NumOr(w["debounce_seconds"], 30))
			if debounce < 5 {
				debounce = 5
			}
			if debounce > 300 {
				debounce = 300
			}
			// 一次 watcher 会话：订阅当前全部目录，直到配置变化时退出重建。
			runWatchSession(cfg, store.MusicDirs(cfg), time.Duration(debounce)*time.Second)
		}
	}()
}

func AddWatchTree(watcher *fsnotify.Watcher, root string, watched map[string]bool, excludes map[string]bool) {
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil || info == nil || !info.IsDir() {
			return nil
		}
		name := filepath.Base(p)
		if strings.HasPrefix(name, ".") && p != root {
			return filepath.SkipDir
		}
		if excludes[name] {
			return filepath.SkipDir
		}
		if watched[p] {
			return nil
		}
		if err := watcher.Add(p); err == nil {
			watched[p] = true
			clearWatchFailed(p)
		} else {
			// 不能静默丢订阅：inotify 达到上限、权限不足或目录消失都会让
			// 该目录内的变化永久漏掉。记录失败并在会话内周期性重试。
			markWatchFailed(p, err)
		}
		return nil
	})
}

func retryFailedWatches(watcher *fsnotify.Watcher, watched map[string]bool, excludes map[string]bool) {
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
func excludeSig(cfg core.Obj) string {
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

func RemoveWatchTree(watcher *fsnotify.Watcher, root string, watched map[string]bool) {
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

// runWatchSession 订阅 dirs 下的所有子目录，聚合事件并按目录防抖后触发
// StartWatchScan。会话在 configs 的目录集合变化时返回，让上层重建。
func runWatchSession(cfg core.Obj, dirs []string, debounce time.Duration) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		Logf("WARN", "实时监控启动失败："+err.Error())
		time.Sleep(30 * time.Second)
		return
	}
	defer watcher.Close()

	watched := map[string]bool{}
	excludes := store.ExcludeDirs(cfg)
	for _, d := range dirs {
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			AddWatchTree(watcher, d, watched, excludes)
		}
	}
	if len(watched) == 0 {
		// 目录存在但全部订阅失败时不能直接退出等 30 秒：保留会话，
		// configTick 会重试失败目录；inotify 上限释放后即可自动恢复。
		if len(dirs) == 0 {
			Logf("WARN", "实时监控没有可监听的音乐目录")
			time.Sleep(30 * time.Second)
			return
		}
		Logf("WARN", "实时监控暂未订阅到任何目录，将每 30 秒重试")
	}
	Logf("INFO", fmt.Sprintf("实时监控已启动：%d 个目录，防抖 %ds", len(watched), int(debounce.Seconds())))

	// pending 按目录聚合待扫描路径；timer 是「最后一个事件后 debounce 秒」触发。
	pending := map[string]bool{}
	var timer *time.Timer
	var timerC <-chan time.Time
	arm := func() {
		if timer == nil {
			timer = time.NewTimer(debounce)
			timerC = timer.C
			return
		}
		// Go 1.23 之前，timer 已触发但 tick 还没被 select 取走时 Reset 不会
		// 清掉旧 tick，flush 会提前一轮执行。先非阻塞 drain 再 Reset。
		select {
		case <-timerC:
		default:
		}
		timer.Reset(debounce)
	}
	stopTimer := func() {
		if timer != nil {
			timer.Stop()
			timer = nil
			timerC = nil
		}
	}
	flush := func() {
		stopTimer()
		if len(pending) == 0 {
			return
		}
		dirs := make([]string, 0, len(pending))
		for d := range pending {
			dirs = append(dirs, d)
		}
		pending = map[string]bool{}
		sort.Strings(dirs)
		if StartWatchScan(dirs) == nil {
			// 扫描槽位被手动扫描/自动任务占用：目录放回队列稍后重试，
			// 否则这批变化无法入库（定时任务已移除，不能等兜底）。
			for _, d := range dirs {
				pending[d] = true
			}
			arm()
		}
	}
	schedule := func(dir string) {
		pending[dir] = true
		arm()
	}

	configTick := time.NewTicker(30 * time.Second)
	defer configTick.Stop()
	lastDirs := strings.Join(dirs, "\x00")
	lastDebounce := debounce
	lastExcludes := excludeSig(cfg)
	for {
		select {
		case <-configTick.C:
			retryFailedWatches(watcher, watched, excludes)
			cur := store.LoadConfig()
			// 根目录在启动时不存在（NAS 挂载未就绪）或运行中被删除后，会话里
			// 就没有它的订阅；:337 的处理还会把根自己从 watched 摘掉。这里每
			// 30 秒对配置的音乐目录做一次兜底订阅，避免「新文件永不入库」。
			for _, d := range store.MusicDirs(cur) {
				dc := filepath.Clean(d)
				if watched[dc] {
					continue
				}
				if st, err := os.Stat(d); err == nil && st.IsDir() {
					before := len(watched)
					AddWatchTree(watcher, d, watched, excludes)
					if len(watched) > before {
						Logf("INFO", "实时监控补订阅根目录："+d)
						schedule(dc)
					}
				}
			}
			w, _ := cur["watch"].(core.Obj)
			nowDirs := strings.Join(store.MusicDirs(cur), "\x00")
			nowDebounce := 30 * time.Second
			if w != nil {
				nowDebounce = time.Duration(int(core.NumOr(w["debounce_seconds"], 30))) * time.Second
				if nowDebounce < 5*time.Second {
					nowDebounce = 5 * time.Second
				}
				if nowDebounce > 300*time.Second {
					nowDebounce = 300 * time.Second
				}
			}
			// exclude_dirs 变化也要重建会话：已经订阅的目录不会因为被排除
			// 而自动取消订阅，会持续上报事件、触发防抖扫描和日志噪音。
			if w == nil || !core.Truthy(w["enabled"]) || nowDirs != lastDirs ||
				nowDebounce != lastDebounce || excludeSig(cur) != lastExcludes {
				flush()
				return
			}
		case ev, ok := <-watcher.Events:
			if !ok {
				flush() // watcher 意外关闭前先处理已聚合的变化，避免漏扫
				return
			}
			// 纯 Chmod 事件直接过滤：Syncthing / ACL 工具会做纯权限刷新（不改
			// 文件内容），放行会触发一轮只读到空变化的防抖扫描。注意用「等于」
			// 而不是位与：Write|Chmod 组合（部分下载器写完只 chmod 落盘完成）
			// 仍要处理，只有单独的 Chmod 才是噪音。
			if ev.Op == fsnotify.Chmod {
				continue
			}
			// 新目录出现/目录被重命名进库时补订阅，否则该目录内的后续文件
			// 事件会丢失。Rename 也要处理：从库外/其它目录整体拖入一张专辑
			// 时，inotify 只会给 Rename，不会补 Create。
			if ev.Op&(fsnotify.Create|fsnotify.Rename) != 0 {
				if st, err := os.Stat(ev.Name); err == nil && st.IsDir() && store.SafeInside(ev.Name, dirs) {
					base := filepath.Base(ev.Name)
					if !strings.HasPrefix(base, ".") && !excludes[base] {
						AddWatchTree(watcher, ev.Name, watched, excludes)
						// 关键：补订阅前后，目录内可能已经在创建文件（例如一次性
						// 复制整张专辑），这些文件的 Create 事件发生在订阅生效前会
						// 永久丢失。所以每次发现新目录都无条件把该目录纳入防抖重扫，
						// 用一次目录枚举兜住事件空窗期，而不是只依赖后续文件事件。
						schedule(filepath.Clean(ev.Name))
					}
				}
			}
			if ev.Op&watchEventMask == 0 {
				continue
			}
			// 目录被删除/移出库时，事件路径已不存在，按扩展名白名单会被过滤掉。
			// 必须重扫父目录，否则整专辑删除后曲库里会留下幽灵曲目。
			if ev.Op&(fsnotify.Remove|fsnotify.Rename) != 0 && watched[filepath.Clean(ev.Name)] {
				clean := filepath.Clean(ev.Name)
				RemoveWatchTree(watcher, clean, watched)
				if parent := filepath.Dir(clean); store.SafeInside(parent, dirs) {
					schedule(parent)
				}
			}
			if dir, ok := IsWatchablePath(ev.Name, cfg); ok {
				schedule(dir)
			}
		case err, ok := <-watcher.Errors:
			if !ok {
				flush()
				return
			}
			Logf("WARN", "实时监控事件错误："+err.Error())
			retryFailedWatches(watcher, watched, excludes)
			// 任何 watcher 错误都可能已经丢事件；不区分 overflow，统一把配置的
			// 音乐目录纳入一次防抖重扫兜底（错误很少发生，不会变成周期全扫）。
			for _, d := range dirs {
				pending[d] = true
			}
			arm()
		case <-timerC:
			flush()
		}
	}
}

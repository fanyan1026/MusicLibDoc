package scan

// 扫描发现阶段：只负责把配置里的音乐根走成音频/歌词清单与坏根列表。
// 不解析标签、不读旧库、不并发，方便单独测试遍历边界。

import (
	"os"
	"path/filepath"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// discovery 是「把根目录走成文件清单」这一步的全部产出。
type discovery struct {
	roots    []string
	audio    []string
	lrc      []string
	skipped  []skippedDir
	badRoots []string
	stopped  bool
}

// rootWalk 是单个音乐根的遍历结果。
type rootWalk struct {
	audio   []string
	lrc     []string
	skipped []skippedDir
	// bad 表示这个根这次走不通（不存在、软链解析失败或遍历报错），
	// 调用方必须把它记进 BadRoots，不能让结果被当成整库替换的依据。
	bad     bool
	stopped bool
}

// walker 是一次扫描的发现器：配置和取消函数在构造时固定，Discover 可重复调用。
type walker struct {
	cfg        Config
	shouldStop func() bool
}

func newWalker(cfg Config, shouldStop func() bool) walker {
	return walker{cfg: cfg, shouldStop: shouldStop}
}

// Discover 把配置里的音乐根逐个走成音频/歌词清单。
func (w walker) Discover(roots []string) discovery {
	// 扫描开始时清掉上一轮遗留的封面/负缓存；随后 walker 在遍历每个目录时把
	// 找到的封面路径和 mtime 预热回缓存，扫描结束不再整表清空，首屏直接复用。
	CoverClear()
	roots = CanonicalRoots(w.cfg, roots)
	skipHidden := w.cfg.SkipHidden
	excludes := w.cfg.excludeSet()
	d := discovery{roots: roots}
	seenRealRoots := map[string]bool{}
	for _, root := range roots {
		if w.stopped() {
			d.stopped = true
			break
		}
		rw := w.collectRoot(root, roots, skipHidden, excludes, seenRealRoots)
		d.audio = append(d.audio, rw.audio...)
		d.lrc = append(d.lrc, rw.lrc...)
		d.skipped = append(d.skipped, rw.skipped...)
		if rw.bad {
			d.badRoots = append(d.badRoots, root)
		}
		if rw.stopped {
			d.stopped = true
			break
		}
	}
	return d
}

func (w walker) stopped() bool {
	return w.shouldStop != nil && w.shouldStop()
}

// rootPrecheck 返回音乐根预检失败原因；空串表示通过。
// 配置保存只校验新增目录；旧配置或手改 config 仍可能把音乐根配成指向 /
// 或卷根的软链。遍历前按真实路径再校验一次，避免整盘被当成音乐库扫描。
func rootPrecheck(logicalRoot string) string {
	if st, err := os.Stat(logicalRoot); err != nil || !st.IsDir() {
		return "Directory does not exist; skipped: "
	}
	if !store.ValidMusicDir(logicalRoot) {
		return "Music directory resolves to filesystem root; skipped: "
	}
	return ""
}

// collectRoot 走单个音乐根，把音频与歌词按扩展名分流。
func (w walker) collectRoot(root string, allRoots []string, skipHidden bool, excludes map[string]bool, seenRealRoots map[string]bool) rootWalk {
	var rw rootWalk
	logicalRoot := filepath.Clean(root)
	if msg := rootPrecheck(logicalRoot); msg != "" {
		logFallback("WARN", msg+logicalRoot)
		rw.bad = true
		return rw
	}
	// 音乐根自己或它的父目录可能是软链（比如 /vol2/link/music，link 指向
	// 存储池里的真实目录）。os.Stat 会跟随软链所以预检通过，但 filepath.Walk
	// 用 Lstat，看到的是软链本身，整棵树都扫不到、旧记录反被当成已删除。
	// 遍历真实目录，再把路径前缀映射回规范逻辑根，保证 TrackID 与配置一致。
	walkRoot, err := store.ResolveWalkRoot(logicalRoot)
	if err != nil || walkRoot == "" {
		detail := "解析结果为空"
		if err != nil {
			detail = err.Error()
		}
		logFallback("WARN", "Music root symlink cannot be resolved; skipping this result: "+logicalRoot+"："+detail)
		rw.bad = true
		return rw
	}
	canonicalRoot := filepath.Clean(walkRoot)
	if seenRealRoots[canonicalRoot] {
		// 同一真实目录经直接路径和软链别名配置两次时，不能按两个逻辑根
		// 分别生成记录：TrackID 按逻辑路径算，会变成两条不同 ID 的重复曲目。
		logFallback("WARN", "Duplicate music root (same real directory); skipped: "+logicalRoot)
		return rw
	}
	seenRealRoots[canonicalRoot] = true
	allowedRoots := make([]string, 0, len(allRoots)+1)
	allowedRoots = append(allowedRoots, canonicalRoot)
	allowedRoots = append(allowedRoots, allRoots...)
	files, skipped, err := iterFilesIn(walkRoot, allowedRoots, skipHidden, excludes, w.shouldStop)
	if walkRoot != logicalRoot {
		files = remapPaths(files, walkRoot, logicalRoot)
		skipped = remapSkipped(skipped, walkRoot, logicalRoot)
	}
	rw.skipped = skipped
	if err != nil {
		logFallback("WARN", "Directory walk failed; skipping this result: "+root+"："+err.Error())
		rw.bad = true
		return rw
	}
	for _, p := range files {
		ext := fileExt(p)
		if store.IsAudioExt(ext) {
			rw.audio = append(rw.audio, p)
		} else if ext == ".lrc" {
			rw.lrc = append(rw.lrc, p)
		}
	}
	if w.stopped() {
		rw.stopped = true
	}
	return rw
}

package scan

// 封面查找与缓存：按目录深度找 cover.*，带失败 TTL 的目录缓存。
import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/media"
)

var coverNames = []string{
	"cover.jpg", "cover.jpeg", "cover.png", "cover.gif", "cover.webp",
	"folder.jpg", "folder.jpeg", "folder.png", "folder.gif",
	"front.jpg", "front.jpeg", "front.png", "front.gif",
	"poster.jpg", "poster.jpeg", "poster.png",
	"album.jpg", "album.jpeg", "album.png",
	"albumart.jpg", "albumart.png", "album_art.jpg", "album_art.png",
	"封面.jpg", "封面.jpeg", "封面.png", "专辑封面.jpg", "专辑封面.png", "海报.jpg", "海报.png",
}
var coverHints = []string{
	"cover", "front", "folder", "poster", "albumart", "album_art", "artwork",
	"封面", "专辑封面", "海报",
}

// 这些多半是封底、碟面、扫描件或截图；只有目录里没有更像封面的图时才会兜底使用。
var coverLowPriority = []string{
	"back", "disc", "cd", "fanart", "banner", "thumb", "screenshot",
	"sample", "booklet", "scan", "inlay", "tray", "waveform", "spectrogram", "logo",
}
var coverExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true,
}

type coverCacheEntry struct {
	path      string
	dirMod    int64
	checkedAt time.Time
}

type coverFileModEntry struct {
	mod       int64
	checkedAt time.Time
}

const (
	coverReadFailedTTL = 60 * time.Second
	// 命中封面路径后短时间不再 os.Stat 目录：大库每次重建视图要查上千张专辑，
	// 每次 stat 在 NAS 网络盘上是明显开销；扫描开始会 CoverClear 清空旧条目，
	// 扫描期间由 walker 复用目录枚举结果预热命中项与封面文件 mtime。
	coverHitRevalidateTTL = 30 * time.Second
	// 专辑目录没有封面时缓存空结果（仍按目录 mtime 失效），到期再重扫；
	// 单曲目录不缓存，保持补放封面文件后的即时识别。
	coverEmptyRetryTTL = 5 * time.Second
)

var coverSubdirHints = []string{"cd", "disc", "disk", "scan", "cover", "art", "图片", "封面"}

// readAudioForCover 供测试模拟读音频失败/恢复；生产环境就是 media.ReadAudio。
var readAudioForCover = media.ReadAudio

func coverDirMod(dir string) int64 {
	if st, err := os.Stat(dir); err == nil {
		return st.ModTime().UnixNano()
	}
	return 0
}

// coverKey 把 top 一起放进缓存键：同一目录在专辑页（top=true，允许任意图片兜底）
// 与单曲页（top=false，只认常见封面名）可能选出不同封面，不能混用同一条缓存。
func coverKey(dir string, top bool) string {
	if top {
		return dir + "\x00top"
	}
	return dir + "\x00single"
}
func CoverCached(dir string, top bool) (string, bool) {
	now := time.Now()
	key := coverKey(dir, top)
	coverMu.Lock()
	v, ok := coverCache[key]
	if ok && v.path != "" && now.Sub(v.checkedAt) < coverHitRevalidateTTL {
		coverMu.Unlock()
		return v.path, true
	}
	coverMu.Unlock()
	mod := coverDirMod(dir)
	coverMu.Lock()
	defer coverMu.Unlock()
	v, ok = coverCache[key]
	if !ok || v.dirMod != mod {
		return "", false
	}
	if v.path == "" {
		if !top || now.Sub(v.checkedAt) >= coverEmptyRetryTTL {
			return "", false
		}
		return "", true
	}
	v.checkedAt = now
	coverCache[key] = v
	return v.path, true
}
func CoverStore(dir, path string, top bool) {
	coverMu.Lock()
	key := coverKey(dir, top)
	if path == "" && !top {
		// 单曲目录不缓存“没有封面”：目录里随后补了 cover.jpg 时要即时识别。
		delete(coverCache, key)
	} else {
		coverCache[key] = coverCacheEntry{path: path, dirMod: coverDirMod(dir), checkedAt: time.Now()}
	}
	coverMu.Unlock()
}

// coverFileMod 缓存目录封面文件的 mtime：coverURL 每次重建视图都要给 URL 拼版本号，
// 命中缓存后短时间内不再对每张专辑的 cover.jpg 逐个 os.Stat。
func coverFileMod(path string) (int64, bool) {
	now := time.Now()
	coverMu.Lock()
	v, ok := coverFileMods[path]
	coverMu.Unlock()
	if ok && now.Sub(v.checkedAt) < coverHitRevalidateTTL {
		return v.mod, true
	}
	st, err := os.Stat(path)
	if err != nil {
		return 0, false
	}
	mod := st.ModTime().UnixNano()
	coverMu.Lock()
	coverFileMods[path] = coverFileModEntry{mod: mod, checkedAt: now}
	coverMu.Unlock()
	return mod, true
}

func CoverClear() {
	coverMu.Lock()
	coverCache = map[string]coverCacheEntry{}
	coverFileMods = map[string]coverFileModEntry{}
	coverMu.Unlock()
	// sync.Map 不能整体赋值：扫描结束时 HTTP 视图构建可能正在 Load/Store，
	// 整体替换既不是并发安全的，也可能丢掉并发写入的条目。
	coverNoEmbedded.Range(func(k, _ interface{}) bool {
		coverNoEmbedded.Delete(k)
		return true
	})
	coverReadFailed.Range(func(k, _ interface{}) bool {
		coverReadFailed.Delete(k)
		return true
	})
	CoverExistsClear()
}
func hasAnyWord(name string, words []string) bool {
	for _, w := range words {
		if strings.Contains(name, w) {
			return true
		}
	}
	return false
}

// coverCandidate 是当前目录选中的封面路径与文件 mtime。
type coverCandidate struct {
	path string
	mod  int64
}

// pickCoverBoth 单遍扫描目录项，同时选出 top=true（专辑目录，允许任意图片兜底）
// 与 top=false（单曲目录，只认命名/关键字图片）两张封面。两次调用同一份 entries
// 会重复 e.Info()（每个图片多一次 stat），扫描预热必须合并成一遍。
func pickCoverBoth(albumDir string, entries []os.DirEntry) (top, single coverCandidate) {
	type cand struct {
		path string
		rank int
		name string
		mod  int64
	}
	better := func(c, cur cand) bool {
		if c.rank != cur.rank {
			return c.rank < cur.rank
		}
		return c.name < cur.name
	}
	var bestTop, bestSingle cand
	hasTop, hasSingle := false, false
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := strings.ToLower(e.Name())
		if strings.HasPrefix(name, ".") || !coverExts[filepath.Ext(name)] {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > media.CoverMaxSourceBytes {
			continue
		}
		rank := 2
		if isNamedCover(name) {
			rank = 0
		} else if hasAnyWord(name, coverHints) {
			rank = 1
		}
		if hasAnyWord(name, coverLowPriority) {
			rank = 3
		}
		c := cand{path: filepath.Join(albumDir, e.Name()), rank: rank, name: name, mod: info.ModTime().UnixNano()}
		if !hasTop || better(c, bestTop) {
			bestTop, hasTop = c, true
		}
		// rank=2 是任意图片，只允许专辑目录兜底；单曲目录只用命名/关键字图片。
		if rank != 2 && (!hasSingle || better(c, bestSingle)) {
			bestSingle, hasSingle = c, true
		}
	}
	if hasTop {
		top = coverCandidate{path: bestTop.path, mod: bestTop.mod}
	}
	if hasSingle {
		single = coverCandidate{path: bestSingle.path, mod: bestSingle.mod}
	}
	return top, single
}

// pickCoverCandidate 在当前目录选出优先级最高的图片及其 mtime；top 为 true
// 时才允许“任意图片”兜底。
func pickCoverCandidate(albumDir string, entries []os.DirEntry, top bool) coverCandidate {
	t, s := pickCoverBoth(albumDir, entries)
	if top {
		return t
	}
	return s
}

// pickCoverFromEntries 在当前目录选出优先级最高的图片；top 为 true 时才允许
// “任意图片”兜底。返回空表示当前目录没有合适图片。
func pickCoverFromEntries(albumDir string, entries []os.DirEntry, top bool) string {
	return pickCoverCandidate(albumDir, entries, top).path
}

// prefillCoverCache 用扫描遍历时已经读到的目录项预热封面缓存。目录枚举本身
// 是扫描的必经步骤，这里只复用同一份 entries（连同已取到的 mtime），后续
// 首屏骨架构建就不必为每张专辑重复 ReadDir/Stat。只预热「当前目录确实找到
// 封面」的命中项；找不到时留给 FindCover 走子目录/空结果逻辑，避免过早缓存空值。
func prefillCoverCache(dir string, entries []os.DirEntry, dirMod int64) {
	if len(entries) == 0 {
		return
	}
	top, single := pickCoverBoth(dir, entries)
	if top.path == "" && single.path == "" {
		return
	}
	now := time.Now()
	coverMu.Lock()
	if top.path != "" {
		coverCache[coverKey(dir, true)] = coverCacheEntry{path: top.path, dirMod: dirMod, checkedAt: now}
		coverFileMods[top.path] = coverFileModEntry{mod: top.mod, checkedAt: now}
	}
	if single.path != "" {
		coverCache[coverKey(dir, false)] = coverCacheEntry{path: single.path, dirMod: dirMod, checkedAt: now}
		coverFileMods[single.path] = coverFileModEntry{mod: single.mod, checkedAt: now}
	}
	coverMu.Unlock()
}

func isNamedCover(name string) bool {
	for _, n := range coverNames {
		if name == n {
			return true
		}
	}
	return false
}

func coverSubdirs(entries []os.DirEntry) []string {
	var dirs []string
	for _, e := range entries {
		// 只往常见的碟/扫描/封面子目录里找，避免把整棵音乐库当成一张专辑来扫。
		if e.IsDir() {
			if hasAnyWord(strings.ToLower(e.Name()), coverSubdirHints) {
				dirs = append(dirs, e.Name())
			}
		}
	}
	sort.Strings(dirs)
	return dirs
}

func findCoverDepth(albumDir string, depth int, top bool) string {
	if albumDir == "" || depth > 3 {
		return ""
	}
	entries, err := os.ReadDir(albumDir)
	if err != nil {
		return ""
	}
	if p := pickCoverFromEntries(albumDir, entries, top); p != "" {
		return p
	}
	for _, d := range coverSubdirs(entries) {
		if p := findCoverDepth(filepath.Join(albumDir, d), depth+1, false); p != "" {
			return p
		}
	}
	return ""
}

// FindCover 查找专辑目录封面。albumDir 是一张专辑的目录时，任意图片都可以兜底；
// 单曲目录传 top=false，只认常见封面名和关键词名，避免把歌手照、截图当成封面。
func FindCover(albumDir string, top bool) string {
	if p, ok := CoverCached(albumDir, top); ok {
		return p
	}
	path := findCoverDepth(albumDir, 0, top)
	CoverStore(albumDir, path, top)
	return path
}

var (
	coverMu       sync.Mutex
	coverCache    = map[string]coverCacheEntry{}
	coverFileMods = map[string]coverFileModEntry{}
	// coverNoEmbedded 记录「这个文件确实没有内嵌封面」，避免没有封面的专辑
	// 每次刷新页面都重新读一遍音频。键带 mtime，文件变了会再试。
	coverNoEmbedded sync.Map
	// coverReadFailed 记录「读音频失败」的短 TTL：临时权限/IO 错误不能永久
	// 当成没有封面，但也不能每次视图构建都重新解析整首音频。60 秒后自动重试。
	coverReadFailed sync.Map
)

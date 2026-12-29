package library

// 库内路径失效后的自愈索引：按文件名词查找同名音频，用 album_dir 消歧。
// 索引 5 分钟或目录配置变化后重建；遍历在构建锁外进行，避免 SMB/NFS 卡住时
// 所有试听请求一起挂死。

import (
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fswalk"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"github.com/fanyan1026/MusicLibDoc/internal/tagio"
)

const relocateIndexTTL = 5 * time.Minute

type relocIndex struct {
	byName map[string][]string
	at     time.Time
}

// Relocator 是文件名自愈索引。零值不可用，使用 NewRelocator。
// 每个归一后的目录集合各有一份缓存：进程里多个入口用不同顺序/不同目录集合
// 调用时不会互相覆盖、反复全量遍历。
type Relocator struct {
	mu      sync.Mutex
	buildMu sync.Mutex
	indexes map[string]relocIndex
	// gen 在每次 Reset 时递增。构建在锁外进行，写回缓存前必须确认期间没有
	// Reset，避免旧目录/旧配置下构建的索引在清空后被重新写回并保留整个 TTL。
	gen uint64
}

func NewRelocator() *Relocator {
	return &Relocator{}
}

// DefaultRelocator 是进程级共享索引。
var DefaultRelocator = NewRelocator()

// Reset 清空索引，测试或目录配置切换后调用。
func (r *Relocator) Reset() {
	r.mu.Lock()
	r.indexes = nil
	r.gen++
	r.mu.Unlock()
}

// relocateKey 归一目录集合：去空、filepath.Clean、去重、排序后拼键，返回
// 归一后的目录列表。目录顺序不同或尾部分隔符不同不应触发重建。
func relocateKey(dirs []string) (string, []string) {
	clean := make([]string, 0, len(dirs))
	seen := map[string]bool{}
	for _, d := range dirs {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		d = filepath.Clean(d)
		if seen[d] {
			continue
		}
		seen[d] = true
		clean = append(clean, d)
	}
	sort.Strings(clean)
	return strings.Join(clean, "\x00"), clean
}

// Relocate 按文件名重新定位；多份同名时用 album_dir 消歧，无法确定返回空，
// 宁可播不了也不播错歌。
func (r *Relocator) Relocate(name, albumDir string, dirs []string) string {
	name = strings.ToLower(core.ToSimplified(strings.TrimSpace(name)))
	if name == "" || len(dirs) == 0 {
		return ""
	}
	idx := r.ensure(dirs)
	if len(idx) == 0 {
		return ""
	}
	hits := idx[name]
	if len(hits) == 0 {
		return ""
	}
	if len(hits) == 1 {
		return hits[0]
	}
	return pickRelocated(hits, albumDir)
}

func (r *Relocator) ensure(dirs []string) map[string][]string {
	key, clean := relocateKey(dirs)
	if key == "" {
		return nil
	}
	if idx, ok := r.lookup(key); ok {
		return idx
	}
	r.buildMu.Lock()
	defer r.buildMu.Unlock()
	if idx, ok := r.lookup(key); ok {
		return idx
	}
	r.mu.Lock()
	gen := r.gen
	r.mu.Unlock()
	idx := r.buildIndex(clean)
	r.storeBuilt(key, idx, gen)
	return idx
}

// storeBuilt 缓存刚构建好的索引；若构建期间发生过 Reset，则丢弃这次结果，
// 只返回给当前调用方，避免旧索引在清空后重新占位。
func (r *Relocator) storeBuilt(key string, idx map[string][]string, gen uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if gen != r.gen {
		return
	}
	if r.indexes == nil {
		r.indexes = map[string]relocIndex{}
	}
	now := time.Now()
	for k, e := range r.indexes {
		if now.Sub(e.at) > relocateIndexTTL {
			delete(r.indexes, k)
		}
	}
	r.indexes[key] = relocIndex{byName: idx, at: now}
}

func (r *Relocator) lookup(key string) (map[string][]string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.indexes[key]
	if !ok || e.byName == nil || time.Since(e.at) > relocateIndexTTL {
		return nil, false
	}
	return e.byName, true
}

func (r *Relocator) fresh(key string) bool {
	_, ok := r.lookup(key)
	return ok
}

// buildIndex 遍历音乐目录，按「小写繁简归一的文件名」收集音频路径。
func (r *Relocator) buildIndex(dirs []string) map[string][]string {
	idx := map[string][]string{}
	for _, d := range dirs {
		if strings.TrimSpace(d) == "" {
			continue
		}
		walkRoot, werr := store.ResolveWalkRoot(d)
		if werr != nil {
			continue
		}
		logicalRoot := filepath.Clean(d)
		_ = fswalk.Walk(walkRoot, fswalk.Options{
			OnFile: func(e fswalk.Entry) error {
				// 跳过软链文件：库内软链可能指向配置根之外，收进索引会越过音乐根边界。
				// 目录软链由 fswalk 默认不跟进，这里只处理普通文件。
				if e.Kind != fswalk.KindFile {
					return nil
				}
				lp := e.Path
				if walkRoot != logicalRoot && strings.HasPrefix(lp, walkRoot+string(filepath.Separator)) {
					lp = logicalRoot + lp[len(walkRoot):]
				}
				ext := strings.ToLower(filepath.Ext(lp))
				// 主名单统一从能力表派生；.aac 只在重命名索引里作为历史格式保留。
				if store.IsAudioExt(ext) || tagio.CapsFor(ext).Read || ext == ".aac" {
					k := strings.ToLower(core.ToSimplified(filepath.Base(lp)))
					idx[k] = append(idx[k], lp)
				}
				return nil
			},
			OnError: func(fswalk.Entry, error) error { return nil },
		})
	}
	return idx
}

// pickRelocated 从多份同名候选中用 album_dir 选最可能是原曲的那份：
// 先按父目录 basename 精确匹配，再按父目录路径包含匹配；任何一层出现多个
// 候选都视为无法确定并返回空，避免按索引顺序随便播错歌。
func pickRelocated(hits []string, albumDir string) string {
	want := strings.ToLower(core.ToSimplified(strings.TrimSpace(filepath.Base(albumDir))))
	if want == "" {
		return ""
	}
	var exact []string
	for _, p := range hits {
		if strings.ToLower(core.ToSimplified(filepath.Base(filepath.Dir(p)))) == want {
			exact = append(exact, p)
		}
	}
	if len(exact) == 1 {
		return exact[0]
	}
	if len(exact) > 1 {
		return ""
	}
	var loose []string
	for _, p := range hits {
		if strings.Contains(strings.ToLower(core.ToSimplified(filepath.Dir(p))), want) {
			loose = append(loose, p)
		}
	}
	if len(loose) == 1 {
		return loose[0]
	}
	return ""
}

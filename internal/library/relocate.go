package library

// 库内路径失效后的自愈索引：按文件名词查找同名音频，用 album_dir 消歧。
// 索引 5 分钟或目录配置变化后重建；遍历在构建锁外进行，避免 SMB/NFS 卡住时
// 所有试听请求一起挂死。

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"github.com/fanyan1026/MusicLibDoc/internal/tagio"
)

const relocateIndexTTL = 5 * time.Minute

// Relocator 是文件名自愈索引。零值不可用，使用 NewRelocator。
type Relocator struct {
	mu      sync.Mutex
	buildMu sync.Mutex
	byName  map[string][]string
	dirKey  string
	at      time.Time
}

func NewRelocator() *Relocator {
	return &Relocator{}
}

// DefaultRelocator 是进程级共享索引。
var DefaultRelocator = NewRelocator()

// Reset 清空索引，测试或目录配置切换后调用。
func (r *Relocator) Reset() {
	r.mu.Lock()
	r.byName, r.dirKey, r.at = nil, "", time.Time{}
	r.mu.Unlock()
}

// Relocate 按文件名重新定位；多份同名时用 album_dir 消歧，无法确定返回空，
// 宁可播不了也不播错歌。
func (r *Relocator) Relocate(name, albumDir string, dirs []string) string {
	name = strings.ToLower(core.ToSimplified(strings.TrimSpace(name)))
	if name == "" || len(dirs) == 0 {
		return ""
	}
	r.ensure(dirs)
	r.mu.Lock()
	hits := append([]string(nil), r.byName[name]...)
	r.mu.Unlock()
	if len(hits) == 0 {
		return ""
	}
	if len(hits) == 1 {
		return hits[0]
	}
	return pickRelocated(hits, albumDir)
}

func (r *Relocator) ensure(dirs []string) {
	key := strings.Join(dirs, "\x00")
	if r.fresh(key) {
		return
	}
	r.buildMu.Lock()
	defer r.buildMu.Unlock()
	if r.fresh(key) {
		return
	}
	idx := r.buildIndex(dirs)
	r.mu.Lock()
	r.byName, r.dirKey, r.at = idx, key, time.Now()
	r.mu.Unlock()
}

func (r *Relocator) fresh(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.byName != nil && r.dirKey == key && time.Since(r.at) <= relocateIndexTTL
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
		_ = filepath.Walk(walkRoot, func(p string, info os.FileInfo, walkErr error) error {
			if walkErr != nil || info == nil || info.IsDir() {
				return nil
			}
			// 跳过软链文件：库内软链可能指向配置根之外，收进索引会越过音乐根边界。
			if info.Mode()&os.ModeSymlink != 0 {
				return nil
			}
			lp := p
			if walkRoot != logicalRoot && strings.HasPrefix(p, walkRoot+string(os.PathSeparator)) {
				lp = logicalRoot + p[len(walkRoot):]
			}
			ext := strings.ToLower(filepath.Ext(lp))
			// 主名单统一从能力表派生；.aac 只在重命名索引里作为历史格式保留。
			if store.IsAudioExt(ext) || tagio.CapsFor(ext).Read || ext == ".aac" {
				k := strings.ToLower(core.ToSimplified(info.Name()))
				idx[k] = append(idx[k], lp)
			}
			return nil
		})
	}
	return idx
}

// pickRelocated 从多份同名候选中用 album_dir 选最可能是原曲的那份：
// 先按父目录 basename 精确匹配，再按父目录路径包含匹配；都不匹配返回空。
func pickRelocated(hits []string, albumDir string) string {
	want := strings.ToLower(core.ToSimplified(strings.TrimSpace(filepath.Base(albumDir))))
	if want == "" {
		return ""
	}
	for _, p := range hits {
		if strings.ToLower(core.ToSimplified(filepath.Base(filepath.Dir(p)))) == want {
			return p
		}
	}
	for _, p := range hits {
		if strings.Contains(strings.ToLower(core.ToSimplified(filepath.Dir(p))), want) {
			return p
		}
	}
	return ""
}

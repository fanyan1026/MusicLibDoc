package media

// 封面库 GC：临时文件清扫、按引用回收（含中止回调）。
import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 封面缓存的清理窗口：崩溃残留临时文件超过 1 小时才删；自动 GC 保留
// 10 分钟内的派生缩略图，手动清理仍保留 2 分钟「刚写入」保护；文件读失败
// 日志每小时最多打一条，避免大库刷屏。
const (
	coverTmpSweepAge      = time.Hour
	coverGCPinWindow      = 10 * time.Minute
	coverGCPinWindowForce = 2 * time.Minute
	coverErrLogInterval   = time.Hour
)

// coverEntry 是按「哈希 + 单文件大小」记的账：原图和缩略图可能被分别删除，
// 只记总大小会让 total / freed 与实际磁盘变化不一致。
type coverEntry struct {
	orig  int64
	thumb int64
}

// objCandidate 是 obj/ 里一个待回收的内容寻址哈希。
type objCandidate struct {
	hash  string
	orig  int64
	thumb int64
	at    int64
}

// rootCandidate 是 covers/ 根目录下的旧版封面文件。
type rootCandidate struct {
	path       string
	name       string
	isEmbedded bool
	isThumb    bool
}

// coverGC 是一次 GC 的全部状态。GC 分「写锁外枚举 / 写锁内标记、锁外删除」
// 两段，状态都挂在 g 上，避免几十个局部变量在函数体里来回传递。
type coverGC struct {
	refs        map[string]bool
	legacyRefs  map[string]bool
	limit       int64
	now         time.Time
	cutoff      int64
	accessOK    bool
	thumbTTL    int64
	shouldAbort func() bool

	freed        int64
	removed      int
	failed       int
	statFailed   int
	firstErr     error
	firstStatErr error
	// 同一个文件可能在枚举时 Info() 失败、候选阶段 os.Stat 又失败，
	// 按路径去重，保证 statFailed 是「无法检查的文件数」而不是失败次数。
	statFailedPaths map[string]bool

	sizes map[string]coverEntry
	total int64

	// seenThumbs 用来顺手清理内存里的最近命中记录，避免 map 只增不减。
	seenThumbs map[string]bool

	objReadErr  error
	rootReadErr error
	aborted     bool
}

func newCoverGC(refs, legacyRefs map[string]bool, limit int64, abort []func() bool) *coverGC {
	g := &coverGC{
		refs:            refs,
		legacyRefs:      legacyRefs,
		limit:           limit,
		now:             time.Now(),
		statFailedPaths: map[string]bool{},
		sizes:           map[string]coverEntry{},
		seenThumbs:      map[string]bool{},
	}
	g.shouldAbort = func() bool {
		return len(abort) > 0 && abort[0] != nil && abort[0]()
	}
	g.cutoff = g.now.Add(-coverGCPinWindow).Unix()
	if limit <= 0 {
		// 手动 force 也保留一个很短的「刚写入」保护：封面编辑/按需补封面
		// 是先写缓存、后保存曲库，两者之间没有引用，删掉就会让曲库指向 404。
		// 2 分钟足够覆盖「写标签 + 落库」的窗口，又不会让按钮看起来没反应。
		g.cutoff = g.now.Add(-coverGCPinWindowForce).Unix()
	}
	return g
}

func (g *coverGC) noteRemoveFail(err error) {
	g.failed++
	if g.firstErr == nil {
		g.firstErr = err
	}
}

func (g *coverGC) noteStatFail(path string, err error) {
	if g.statFailedPaths[path] {
		return
	}
	g.statFailedPaths[path] = true
	g.statFailed++
	if g.firstStatErr == nil {
		g.firstStatErr = err
	}
}

// CoverStoreGC 清理无引用封面。
// refs = 内容寻址哈希集合（cover_hash / 新 cover_embedded_path 反推）
// legacyRefs = 旧版 embedded-*.jpg 文件名集合（从曲库 cover_embedded_path 提取）
// limit>0: 自动模式，只在超限时删到 <= limit；limit<=0: 手动 force，清所有无引用。
// 与 WriteCoverFileAtomic/PinCoverPath 通过 coverStoreMu + coverDeleting 协调，
// 两个 GC 由独立互斥锁串行执行，但不会为等待中的 GC 堵住封面读写。
// abort 可选：每删一个文件前询问一次，返回 true 立即收手（自动 GC 用它给任务让路，
// 避免占着任务槽位导致用户点扫描被拒）。
// failed 只统计「删除失败」；statFailed 统计「无法读取文件信息/目录」，
// 两者语义不同，接口文案不能混用。
func CoverStoreGC(refs map[string]bool, legacyRefs map[string]bool, limit int64, abort ...func() bool) (freed int64, removed, failed, statFailed int) {
	coverStoreGCRunMu.Lock()
	defer coverStoreGCRunMu.Unlock()
	g := newCoverGC(refs, legacyRefs, limit, abort)
	g.run()
	return g.freed, g.removed, g.failed, g.statFailed
}

// run 按阶段推进一次 GC。中途收手（abort / 目录不可读 / 容量未超限）时不打
// 收尾日志，与原实现的提前 return 保持一致。
func (g *coverGC) run() {
	g.loadAccessTable()
	g.enumerateObjDir()
	// 临时文件的枚举、stat 和删除都不占 coverStoreMu 写锁；同路径写入由
	// coverDeleting 等待，abort 后也不再继续删除。
	if sweepCoverTmpFiles(g.shouldAbort) {
		return
	}
	g.thumbTTL = int64(coverThumbTTL() / time.Second)
	g.gcRootFiles()
	if g.aborted {
		return
	}
	if g.rootReadErr == nil {
		pruneCoverThumbHits(g.seenThumbs)
	}
	if g.objReadErr != nil {
		// 全新安装还没扫描过时 obj/ 不存在，属于「没有可清理的文件」，
		// 不能报成删除失败；顺手把访问表裁剪成空，避免内存里留着已消失的哈希。
		// 非 NotExist 的错误已在锁外 noteStatFail 记过。
		if os.IsNotExist(g.objReadErr) && g.accessOK {
			pruneCoverAccess(map[string]int64{})
		}
		return
	}
	// 自动模式：容量还没超就不动文件，但仍要裁剪一次访问表，
	// 否则已删除哈希的记录会一直留在内存里。
	if g.limit > 0 && g.total <= g.limit {
		if g.accessOK {
			pruneCoverAccess(g.keepHashes())
		}
		return
	}
	g.gcObjCandidates()
	if g.aborted {
		return
	}
	if g.accessOK {
		pruneCoverAccess(g.keepHashes())
	}
	g.logErrors()
}

func (g *coverGC) logErrors() {
	if g.firstErr != nil {
		store.Logf("WARN", fmt.Sprintf("Cover cache cleanup failed to delete %d entries; first error: %s", g.failed, g.firstErr.Error()))
	}
	if g.firstStatErr != nil {
		store.Logf("WARN", fmt.Sprintf("Cannot stat %d cover-cache files/directories; first error: %s", g.statFailed, g.firstStatErr.Error()))
	}
}

func (g *coverGC) loadAccessTable() {
	// 访问表预加载放在写锁外：只受 coverAccessMu 保护，不需要和删除互斥；
	// 放在写锁内只会多占封面请求的排队时间。
	coverAccessMu.Lock()
	g.accessOK = ensureCoverAccessLoadedLocked()
	coverAccessMu.Unlock()
}

// keepHashes 构造 pruneCoverAccess 的 keep 集合（只关心哈希是否还存在）。
func (g *coverGC) keepHashes() map[string]int64 {
	keep := make(map[string]int64, len(g.sizes))
	for h := range g.sizes {
		keep[h] = 0
	}
	return keep
}

// enumerateObjDir 在写锁外枚举 obj/，统计每个哈希的原图/缩略图大小与总量。
// 这一步在 NAS 机械盘上可能最慢（每个文件一次 Info），放在写锁内会让所有
// 封面请求排队。纯只读：coverPinned/coverAccessAt 各自有锁，refs 是快照。
func (g *coverGC) enumerateObjDir() {
	dir := CoverStoreDir()
	ents, err := readCoverDir(dir)
	g.objReadErr = err
	if err != nil && !os.IsNotExist(err) {
		g.noteStatFail(dir, err)
	}
	if err != nil {
		return
	}
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jpg") {
			continue
		}
		stem := strings.TrimSuffix(e.Name(), ".jpg")
		hash := strings.TrimSuffix(stem, coverThumbSuffix)
		if !IsCoverHash(hash) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			// 单个文件 stat 失败（权限/ACL）：计入「无法检查」，否则手动清理会显示
			// 「0 个、0 失败」，用户以为没有可清理文件。
			if !os.IsNotExist(err) {
				g.noteStatFail(filepath.Join(dir, e.Name()), err)
				// 文件还在，只是 stat 不到：把它留在 keep 集合里，
				// 否则 pruneCoverAccess 会把它的热访问记录删掉。
				if _, ok := g.sizes[hash]; !ok {
					g.sizes[hash] = coverEntry{}
				}
			}
			continue
		}
		ent := g.sizes[hash]
		if strings.HasSuffix(stem, coverThumbSuffix) {
			ent.thumb = info.Size()
		} else {
			ent.orig = info.Size()
		}
		g.sizes[hash] = ent
		g.total += info.Size()
	}
}

// hashFreshness 返回某哈希当前可用的新鲜度时间戳；statBad 表示有文件
// 读不到信息（只补统计，不改变删除决策）。
func (g *coverGC) hashFreshness(hash string) (at int64, statBad bool) {
	if g.limit > 0 {
		// 访问时间只用于自动回收；手动 force 的语义是「只保护刚生成的文件」，
		// 与根目录专辑缩略图一致，避免刚看过的旧封面让 force 清不掉。
		if g.accessOK {
			at, _ = coverAccessAt(hash)
		} else {
			// 访问表读不了时仍使用本进程刚记录的热点（纯内存，不再读盘），
			// 否则 ACL 异常期间刚看过的封面会被当成冷门删掉。
			at = coverAccessAtMemory(hash)
		}
	}
	// 访问时间可能来自「同内容旧文件」的历史记录（甚至被 prune 成 0），
	// 不能完全替代文件本身的新鲜度；原图与缩略图都取较大值，
	// 避免「刚生成缩略图、原图很旧」的新缓存被误判成旧文件删掉。
	for _, p := range []string{CoverStorePath(hash), CoverStoreThumbPath(hash)} {
		info, err := os.Stat(p)
		if err != nil {
			// 枚举之后 ACL 临时变化：只补统计，不改变删除决策；
			// 同一路径若在 Info() 阶段已经计过，这里会被去重。
			if !os.IsNotExist(err) {
				g.noteStatFail(p, err)
				statBad = true
			}
			continue
		}
		if mt := info.ModTime().Unix(); mt > at {
			at = mt
		}
	}
	return at, statBad
}

// buildObjCandidates 构建 obj/ 的删除候选，并按访问时间排序。
// 容量没超限时不构建候选，省掉这轮磁盘访问（与原实现一致）。
func (g *coverGC) buildObjCandidates() []objCandidate {
	var cands []objCandidate
	for hash, ent := range g.sizes {
		if g.refs[hash] || coverPinned(hash) {
			continue
		}
		at, _ := g.hashFreshness(hash)
		// 自动/手动都跳过刚写入的文件，避免与正在落盘、尚未进曲库的新封面抢删。
		if at >= g.cutoff {
			continue
		}
		cands = append(cands, objCandidate{hash: hash, orig: ent.orig, thumb: ent.thumb, at: at})
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].at < cands[j].at })
	return cands
}

// gcObjCandidates 逐个回收 obj/ 里的哈希；返回 true 表示被 abort 打断。
func (g *coverGC) gcObjCandidates() bool {
	for _, c := range g.buildObjCandidates() {
		// 任务已开始：立刻收手，避免和正在落盘/落库的新引用抢删。
		if g.shouldAbort() {
			g.aborted = true
			return true
		}
		// 手动 force 不设上限，把所有候选都清掉。
		if g.limit > 0 && g.total <= g.limit {
			break
		}
		if g.gcOneHash(c) {
			return true
		}
	}
	return false
}

// gcOneHash 回收单个哈希的原图与缩略图；返回 true 表示被 abort 打断。
func (g *coverGC) gcOneHash(c objCandidate) bool {
	paths := []string{CoverStoreThumbPath(c.hash), CoverStorePath(c.hash)}
	// refs 和 pin 都必须在设置删除标记的同一写锁内复核。标记完成后，
	// 同组文件的写入、读取和新 pin 会等待，慢速 stat/remove 不再占全局写锁。
	coverStoreMu.Lock()
	skip := g.refs[c.hash] || coverPinned(c.hash)
	marked := false
	if !skip {
		marked = beginCoverFileDelete(paths...)
	}
	coverStoreMu.Unlock()
	if skip || !marked {
		return false
	}
	// 候选构建后文件可能被替换或重新访问，删除前按当前状态再判断一次新鲜度。
	at, statBad := g.hashFreshness(c.hash)
	if statBad || at >= g.cutoff {
		endCoverFileDelete(paths...)
		return false
	}
	if g.shouldAbort() {
		endCoverFileDelete(paths...)
		g.aborted = true
		return true
	}
	deletedBytes, clearedBytes, deletedFiles, removeErr := g.removeHashPair(paths, c)
	endCoverFileDelete(paths...)
	// total 始终按实际占用调整，否则「两个都不在」会让自动模式继续多删，
	// 「只删掉一半」又会让它提前停止；freed 只加真正删除的字节。
	g.total -= clearedBytes
	g.freed += deletedBytes
	if removeErr != nil {
		// 保留底层错误：EACCES / EBUSY / EROFS 的修法完全不同，只报哈希无法排障。
		g.noteRemoveFail(fmt.Errorf("无法删除封面 %s：%w", c.hash, removeErr))
		// 哈希没删干净：保留在 keep 集合里，下一轮继续处理剩余文件。
		return false
	}
	delete(g.sizes, c.hash)
	// 用文件个数而不是字节数判断：0 字节的残留文件也算清理掉一个封面。
	if deletedFiles == 0 {
		// 两个文件都已经不在：只校正 total 与访问表，不算一次「已删除」。
		return false
	}
	g.removed++
	return false
}

// removeHashPair 先删缩略图、再删原图，且遇到第一个真实错误就停：
// Windows 上文件被占用时，如果先删原图就会留下「原图没了、缩略图还在」；
// 现在是缩略图删不掉就保留原图，原图删不掉时缩略图先没，但下次 GC 仍能自愈。
// deletedBytes 是本次真正删掉的字节，计入 freed；clearedBytes 还包含
// 「本来就已经不在了」的文件，只用来校正 total。
func (g *coverGC) removeHashPair(paths []string, c objCandidate) (deletedBytes, clearedBytes int64, deletedFiles int, removeErr error) {
	for _, f := range []struct {
		path string
		size int64
	}{
		{paths[0], c.thumb},
		{paths[1], c.orig},
	} {
		err := removeCoverFile(f.path)
		if err == nil {
			deletedBytes += f.size
			clearedBytes += f.size
			deletedFiles++
			continue
		}
		if os.IsNotExist(err) {
			// 枚举之后被别的进程删掉：缓存里本来就没有它了，total 要跟着减，
			// 但不能算成本次释放的字节。
			clearedBytes += f.size
			continue
		}
		removeErr = err
		break
	}
	return deletedBytes, clearedBytes, deletedFiles, removeErr
}

// thumbFresh 判断根目录缩略图是否还在保护窗口内（自动模式按 TTL + 最近命中，
// 手动 force 只保护 cutoff 之后的文件）。
func (g *coverGC) thumbFresh(path string, mtime int64) bool {
	if g.limit > 0 {
		at := mtime
		if hit, ok := coverThumbHitAt(path); ok && hit > at {
			at = hit
		}
		return g.now.Unix()-at < g.thumbTTL
	}
	return mtime >= g.cutoff
}

// gcRootFiles 枚举并回收 covers/ 根目录下的旧版封面。
func (g *coverGC) gcRootFiles() {
	rootCands, rootReadErr := g.enumerateRootFiles()
	g.rootReadErr = rootReadErr
	// 旧版文件不计入新 obj/ 的 2 GiB 软上限。无引用 embedded-* 自动清；
	// hex 专辑缩略图是像浏览器缓存一样的派生文件：自动模式按 TTL 回收，
	// 手动 force 直接清空（保留 2 分钟刚生成保护）。
	for _, c := range rootCands {
		if g.shouldAbort() {
			g.aborted = true
			return
		}
		if g.gcOneRootFile(c) {
			g.aborted = true
			return
		}
	}
}

// enumerateRootFiles 列出根目录下的 embedded-*/专辑缩略图候选。
func (g *coverGC) enumerateRootFiles() ([]rootCandidate, error) {
	rootEnts, err := os.ReadDir(CoverRoot())
	if err != nil {
		if !os.IsNotExist(err) {
			// covers/ 本身不可读（权限/ACL）：计入「无法检查」，接口会提示而不是装作清理成功。
			g.noteStatFail(CoverRoot(), err)
		}
		return nil, err
	}
	var cands []rootCandidate
	for _, e := range rootEnts {
		if g.shouldAbort() {
			g.aborted = true
			return cands, nil
		}
		name := e.Name()
		isEmbedded := strings.HasPrefix(name, "embedded-")
		isThumb := isCoverThumbFileName(name)
		if e.IsDir() || !strings.HasSuffix(name, ".jpg") || (!isEmbedded && !isThumb) {
			continue
		}
		if isEmbedded && g.legacyRefs[name] {
			continue
		}
		p := filepath.Join(CoverRoot(), name)
		info, err := os.Stat(p)
		if err != nil {
			if !os.IsNotExist(err) {
				g.noteStatFail(p, err)
			}
			continue
		}
		// 先在锁外过滤明显需要保留的缩略图，删除前还会再按最新状态复核。
		if isThumb && g.thumbFresh(p, info.ModTime().Unix()) {
			g.seenThumbs[p] = true
			continue
		}
		cands = append(cands, rootCandidate{
			path: p, name: name, isEmbedded: isEmbedded, isThumb: isThumb,
		})
	}
	return cands, nil
}

// gcOneRootFile 回收单个根目录文件；返回 true 表示被 abort 打断。
// 每个文件只在「复核引用 + 设置删除标记」时短暂持写锁。
func (g *coverGC) gcOneRootFile(c rootCandidate) bool {
	coverStoreMu.Lock()
	skip := c.isEmbedded && g.legacyRefs[c.name]
	marked := false
	if !skip {
		marked = beginCoverFileDelete(c.path)
	}
	coverStoreMu.Unlock()
	if skip || !marked {
		return false
	}
	// 标记后同路径写入/读取会等待，因此可以在全局写锁外安全地重新 stat。
	info, err := os.Stat(c.path)
	if err != nil {
		endCoverFileDelete(c.path)
		if !os.IsNotExist(err) {
			g.noteStatFail(c.path, err)
			if c.isThumb {
				g.seenThumbs[c.path] = true
			}
		}
		return false
	}
	if c.isThumb && g.thumbFresh(c.path, info.ModTime().Unix()) {
		g.seenThumbs[c.path] = true
		endCoverFileDelete(c.path)
		return false
	}
	if g.shouldAbort() {
		endCoverFileDelete(c.path)
		return true
	}
	err = removeCoverFile(c.path)
	endCoverFileDelete(c.path)
	if err == nil {
		g.freed += info.Size()
		g.removed++
	} else if !os.IsNotExist(err) {
		g.noteRemoveFail(err)
		// 删不掉说明文件还在，命中记录本轮继续保留；已删除的不再残留。
		if c.isThumb {
			g.seenThumbs[c.path] = true
		}
	}
	return false
}

func sweepCoverTmpFiles(shouldAbort func() bool) (aborted bool) {
	cutoff := time.Now().Add(-coverTmpSweepAge)
	removed := 0
	var lastErr error
	defer func() {
		if removed > 0 {
			store.Logf("INFO", fmt.Sprintf("Cleaned %d leftover cover-cache temporary files", removed))
		}
		if lastErr != nil {
			store.Logf("WARN", "Failed to clean leftover cover-cache temporary files: "+lastErr.Error())
		}
	}()
	for _, dir := range []string{CoverRoot(), CoverStoreDir()} {
		ents, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, ent := range ents {
			if shouldAbort() {
				return true
			}
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".tmp") {
				continue
			}
			info, err := ent.Info()
			if err != nil || info.ModTime().After(cutoff) {
				continue
			}
			p := filepath.Join(dir, ent.Name())
			// 标记本身必须与写入互斥；stat/remove 都在标记后的锁外执行。
			coverStoreMu.Lock()
			marked := beginCoverFileDelete(p)
			coverStoreMu.Unlock()
			if !marked {
				continue
			}
			current, err := os.Stat(p)
			if err != nil || current.ModTime().After(cutoff) {
				endCoverFileDelete(p)
				continue
			}
			if shouldAbort() {
				endCoverFileDelete(p)
				return true
			}
			err = removeCoverFile(p)
			endCoverFileDelete(p)
			if err == nil {
				removed++
			} else if !os.IsNotExist(err) {
				lastErr = err
			}
		}
	}
	return false
}

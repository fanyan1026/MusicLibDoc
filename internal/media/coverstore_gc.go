package media

// 封面库 GC：统计、临时文件清扫、按引用回收（含中止回调）。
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

// CoverStoreStats 统计缓存文件数与字节数。
// newFiles/newBytes = 内容寻址子目录 obj/（新实现）
// legacyFiles/legacyBytes = 根目录下旧版 embedded-*.jpg 与 32/64 位 hex 专辑缩略图
// （都是可重建的派生缓存，手动清理会删除，自动清理按 TTL 回收）。
// dirErr 非空表示「目录本身读不了」（权限/ACL），此时计数为 0 不代表缓存为空，
// 调用方应展示错误而不是「空缓存」。fileErrCount 是「单个文件 Info() 读不了」
// 的数量：目录本身可读、只是个别缓存文件异常，两者文案要分开，不能把单个
// 文件 ACL 异常误报成“整个目录不可读”。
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
	shouldAbort := func() bool {
		return len(abort) > 0 && abort[0] != nil && abort[0]()
	}
	var firstErr, firstStatErr error
	// 同一个文件可能在枚举时 Info() 失败、候选阶段 os.Stat 又失败，
	// 按路径去重，保证 statFailed 是「无法检查的文件数」而不是失败次数。
	statFailedPaths := map[string]bool{}
	noteRemoveFail := func(err error) {
		failed++
		if firstErr == nil {
			firstErr = err
		}
	}
	noteStatFail := func(path string, err error) {
		if statFailedPaths[path] {
			return
		}
		statFailedPaths[path] = true
		statFailed++
		if firstStatErr == nil {
			firstStatErr = err
		}
	}
	// 旧版文件不计入新 obj/ 的 2 GiB 软上限。无引用 embedded-* 自动清；
	// hex 专辑缩略图是像浏览器缓存一样的派生文件：自动模式按 TTL 回收，
	// 手动 force 直接清空（保留 2 分钟刚生成保护）。
	now := time.Now()
	cutoff := now.Add(-coverGCPinWindow).Unix()
	if limit <= 0 {
		// 手动 force 也保留一个很短的「刚写入」保护：封面编辑/按需补封面
		// 是先写缓存、后保存曲库，两者之间没有引用，删掉就会让曲库指向 404。
		// 2 分钟足够覆盖「写标签 + 落库」的窗口，又不会让按钮看起来没反应。
		cutoff = now.Add(-coverGCPinWindowForce).Unix()
	}
	// 访问表预加载放在写锁外：只受 coverAccessMu 保护，不需要和删除互斥；
	// 放在写锁内只会多占封面请求的排队时间。
	coverAccessMu.Lock()
	accessOK := ensureCoverAccessLoadedLocked()
	coverAccessMu.Unlock()

	// --- 写锁外：枚举 obj/ 并统计每个哈希的原图/缩略图大小与总量 ---
	// 这一步在 NAS 机械盘上可能最慢（每个文件一次 Info），放在写锁内会让所有
	// 封面请求排队。纯只读：coverPinned/coverAccessAt 各自有锁，refs 是快照。
	dir := CoverStoreDir()
	ents, readErr := readCoverDir(dir)
	if readErr != nil && !os.IsNotExist(readErr) {
		noteStatFail(dir, readErr)
	}
	// 按「哈希 + 单文件大小」记账：原图和缩略图可能被分别删除，
	// 只记总大小会让 total / freed 与实际磁盘变化不一致。
	type coverEntry struct {
		orig  int64
		thumb int64
	}
	sizes := map[string]coverEntry{}
	var total int64
	if readErr == nil {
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
					noteStatFail(filepath.Join(dir, e.Name()), err)
					// 文件还在，只是 stat 不到：把它留在 keep 集合里，
					// 否则 pruneCoverAccess 会把它的热访问记录删掉。
					if _, ok := sizes[hash]; !ok {
						sizes[hash] = coverEntry{}
					}
				}
				continue
			}
			ent := sizes[hash]
			if strings.HasSuffix(stem, coverThumbSuffix) {
				ent.thumb = info.Size()
			} else {
				ent.orig = info.Size()
			}
			sizes[hash] = ent
			total += info.Size()
		}
	}
	// pruneCoverAccess 只关心哈希是否还存在，这里统一构造 keep 集合。
	keepHashes := func() map[string]int64 {
		keep := make(map[string]int64, len(sizes))
		for h := range sizes {
			keep[h] = 0
		}
		return keep
	}

	// --- 写锁外：构建删除候选（再对每个哈希 stat 一次取 mtime）---
	// 容量没超限时不构建候选，省掉这轮磁盘访问（与原实现一致）。
	type candidate struct {
		hash  string
		orig  int64
		thumb int64
		at    int64
	}
	var cands []candidate
	if readErr == nil && !(limit > 0 && total <= limit) {
		for hash, ent := range sizes {
			if refs[hash] || coverPinned(hash) {
				continue
			}
			at := int64(0)
			if limit > 0 {
				// 访问时间只用于自动回收；手动 force 的语义是「只保护刚生成的文件」，
				// 与根目录专辑缩略图一致，避免刚看过的旧封面让 force 清不掉。
				if accessOK {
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
						noteStatFail(p, err)
					}
					continue
				}
				if mt := info.ModTime().Unix(); mt > at {
					at = mt
				}
			}
			// 自动/手动都跳过刚写入的文件，避免与正在落盘、尚未进曲库的新封面抢删。
			if at >= cutoff {
				continue
			}
			cands = append(cands, candidate{hash: hash, orig: ent.orig, thumb: ent.thumb, at: at})
		}
		sort.Slice(cands, func(i, j int) bool { return cands[i].at < cands[j].at })
	}

	// 临时文件的枚举、stat 和删除都不占 coverStoreMu 写锁；同路径写入由
	// coverDeleting 等待，abort 后也不再继续删除。
	if sweepCoverTmpFiles(shouldAbort) {
		return freed, removed, failed, statFailed
	}

	// 缩略图 TTL 只读一次环境变量，避免在逐文件循环里反复取环境。
	thumbTTL := int64(coverThumbTTL() / time.Second)
	// --- 写锁外：枚举 covers/ 根目录并构建旧图候选 ---
	type rootCandidate struct {
		path       string
		name       string
		isEmbedded bool
		isThumb    bool
	}
	var rootCands []rootCandidate
	// seenThumbs 用来顺手清理内存里的最近命中记录，避免 map 只增不减。
	seenThumbs := map[string]bool{}
	rootEnts, rootReadErr := os.ReadDir(CoverRoot())
	if rootReadErr == nil {
		for _, e := range rootEnts {
			if shouldAbort() {
				return freed, removed, failed, statFailed
			}
			name := e.Name()
			isEmbedded := strings.HasPrefix(name, "embedded-")
			isThumb := isCoverThumbFileName(name)
			if e.IsDir() || !strings.HasSuffix(name, ".jpg") || (!isEmbedded && !isThumb) {
				continue
			}
			if isEmbedded && legacyRefs[name] {
				continue
			}
			p := filepath.Join(CoverRoot(), name)
			info, err := os.Stat(p)
			if err != nil {
				if !os.IsNotExist(err) {
					noteStatFail(p, err)
				}
				continue
			}
			// 先在锁外过滤明显需要保留的缩略图，删除前还会再按最新状态复核。
			if isThumb {
				if limit > 0 {
					at := info.ModTime().Unix()
					if hit, ok := coverThumbHitAt(p); ok && hit > at {
						at = hit
					}
					if now.Unix()-at < thumbTTL {
						seenThumbs[p] = true
						continue
					}
				} else if info.ModTime().Unix() >= cutoff {
					seenThumbs[p] = true
					continue
				}
			}
			rootCands = append(rootCands, rootCandidate{
				path: p, name: name, isEmbedded: isEmbedded, isThumb: isThumb,
			})
		}
	} else if !os.IsNotExist(rootReadErr) {
		// covers/ 本身不可读（权限/ACL）：计入「无法检查」，接口会提示而不是装作清理成功。
		noteStatFail(CoverRoot(), rootReadErr)
	}

	// 每个根目录文件只在「复核引用 + 设置删除标记」时短暂持写锁。
	for _, c := range rootCands {
		if shouldAbort() {
			return freed, removed, failed, statFailed
		}
		coverStoreMu.Lock()
		skip := c.isEmbedded && legacyRefs[c.name]
		marked := false
		if !skip {
			marked = beginCoverFileDelete(c.path)
		}
		coverStoreMu.Unlock()
		if skip || !marked {
			continue
		}

		// 标记后同路径写入/读取会等待，因此可以在全局写锁外安全地重新 stat。
		info, err := os.Stat(c.path)
		if err != nil {
			endCoverFileDelete(c.path)
			if !os.IsNotExist(err) {
				noteStatFail(c.path, err)
				if c.isThumb {
					seenThumbs[c.path] = true
				}
			}
			continue
		}
		keep := false
		if c.isThumb {
			if limit > 0 {
				at := info.ModTime().Unix()
				if hit, ok := coverThumbHitAt(c.path); ok && hit > at {
					at = hit
				}
				keep = now.Unix()-at < thumbTTL
			} else {
				keep = info.ModTime().Unix() >= cutoff
			}
		}
		if keep {
			seenThumbs[c.path] = true
			endCoverFileDelete(c.path)
			continue
		}
		if shouldAbort() {
			endCoverFileDelete(c.path)
			return freed, removed, failed, statFailed
		}
		err = removeCoverFile(c.path)
		endCoverFileDelete(c.path)
		if err == nil {
			freed += info.Size()
			removed++
		} else if !os.IsNotExist(err) {
			noteRemoveFail(err)
			// 删不掉说明文件还在，命中记录本轮继续保留；已删除的不再残留。
			if c.isThumb {
				seenThumbs[c.path] = true
			}
		}
	}
	if rootReadErr == nil {
		pruneCoverThumbHits(seenThumbs)
	}

	if readErr != nil {
		// 全新安装还没扫描过时 obj/ 不存在，属于「没有可清理的文件」，
		// 不能报成删除失败；顺手把访问表裁剪成空，避免内存里留着已消失的哈希。
		// 非 NotExist 的错误已在锁外 noteStatFail 记过。
		if os.IsNotExist(readErr) && accessOK {
			pruneCoverAccess(map[string]int64{})
		}
		return freed, removed, failed, statFailed
	}
	// 自动模式：容量还没超就不动文件，但仍要裁剪一次访问表，
	// 否则已删除哈希的记录会一直留在内存里。
	if limit > 0 && total <= limit {
		if accessOK {
			pruneCoverAccess(keepHashes())
		}
		return freed, removed, failed, statFailed
	}

	for _, c := range cands {
		// 任务已开始：立刻收手，避免和正在落盘/落库的新引用抢删。
		if shouldAbort() {
			return freed, removed, failed, statFailed
		}
		// 手动 force 不设上限，把所有候选都清掉。
		if limit > 0 && total <= limit {
			break
		}
		paths := []string{CoverStoreThumbPath(c.hash), CoverStorePath(c.hash)}
		// refs 和 pin 都必须在设置删除标记的同一写锁内复核。标记完成后，
		// 同组文件的写入、读取和新 pin 会等待，慢速 stat/remove 不再占全局写锁。
		coverStoreMu.Lock()
		skip := refs[c.hash] || coverPinned(c.hash)
		marked := false
		if !skip {
			marked = beginCoverFileDelete(paths...)
		}
		coverStoreMu.Unlock()
		if skip || !marked {
			continue
		}

		// 候选构建后文件可能被替换或重新访问，删除前按当前状态再判断一次新鲜度。
		at := int64(0)
		if limit > 0 {
			if accessOK {
				at, _ = coverAccessAt(c.hash)
			} else {
				at = coverAccessAtMemory(c.hash)
			}
		}
		statBad := false
		for _, p := range paths {
			info, err := os.Stat(p)
			if err != nil {
				if !os.IsNotExist(err) {
					noteStatFail(p, err)
					statBad = true
				}
				continue
			}
			if mt := info.ModTime().Unix(); mt > at {
				at = mt
			}
		}
		if statBad || at >= cutoff {
			endCoverFileDelete(paths...)
			continue
		}
		if shouldAbort() {
			endCoverFileDelete(paths...)
			return freed, removed, failed, statFailed
		}

		// deletedBytes 是本次真正删掉的字节，计入 freed；
		// clearedBytes 还包含「本来就已经不在了」的文件，只用来校正 total。
		var deletedBytes, clearedBytes int64
		deletedFiles := 0
		failedRemove := false
		var removeErr error
		// 先删缩略图、再删原图，且遇到第一个真实错误就停：
		// Windows 上文件被占用时，如果先删原图就会留下「原图没了、缩略图还在」；
		// 现在是缩略图删不掉就保留原图，原图删不掉时缩略图先没，但下次 GC 仍能自愈。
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
			failedRemove = true
			break
		}
		endCoverFileDelete(paths...)
		// total 始终按实际占用调整，否则「两个都不在」会让自动模式继续多删，
		// 「只删掉一半」又会让它提前停止；freed 只加真正删除的字节。
		total -= clearedBytes
		freed += deletedBytes
		if failedRemove {
			// 保留底层错误：EACCES / EBUSY / EROFS 的修法完全不同，只报哈希无法排障。
			noteRemoveFail(fmt.Errorf("无法删除封面 %s：%w", c.hash, removeErr))
			// 哈希没删干净：保留在 keep 集合里，下一轮继续处理剩余文件。
			continue
		}
		delete(sizes, c.hash)
		// 用文件个数而不是字节数判断：0 字节的残留文件也算清理掉一个封面。
		if deletedFiles == 0 {
			// 两个文件都已经不在：只校正 total 与访问表，不算一次「已删除」。
			continue
		}
		removed++
	}
	if accessOK {
		pruneCoverAccess(keepHashes())
	}
	if firstErr != nil {
		store.Logf("WARN", fmt.Sprintf("Cover cache cleanup failed to delete %d entries; first error: %s", failed, firstErr.Error()))
	}
	if firstStatErr != nil {
		store.Logf("WARN", fmt.Sprintf("Cannot stat %d cover-cache files/directories; first error: %s", statFailed, firstStatErr.Error()))
	}
	return freed, removed, failed, statFailed
}

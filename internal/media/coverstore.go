package media

// 内容寻址封面缓存：内嵌封面按「图片内容 sha256 前 8 字节（16 位 hex）」命名，
// 同一张图全库只存一份原图 + 一份 500px 缩略图；同专辑 20 首、跨专辑的相同
// 内嵌图都共用同一份文件。
//
// 专辑目录里的 cover.jpg/folder.jpg/front.jpg 仍按专辑共用，不复制进缓存。
//
// 容量：默认 2 GiB，可用Config key cover_cache_max_mb 调整。GC 只在「超限 / 启动
// 延迟 / 手动」时执行，删除「曲库里没有任何引用、且最久未访问」的旧图；不会
// 在整理完立即清空缓存。访问时间只记在内存，GC 时随引用裁剪批量落盘；
// 不给每次看图都 touch 文件，也不因首次看图立刻唤醒数据盘。

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

const (
	// CoverStoreSubdir 内容寻址封面在 data/covers 下的子目录。
	CoverStoreSubdir = "obj"
	// CoverStoreOrigMax 内嵌封面原图落盘上限。超出的只保留 1000px 预览，
	// 既避免扫描期把十几 MB 原图常驻内存，也省掉永远用不到的磁盘占用。
	CoverStoreOrigMax = 1 << 20
	// CoverStorePreviewWidth 大图落盘时保留的宽度（中小图原样保留）。
	CoverStorePreviewWidth = 1000
	// CoverStoreThumbWidth 缓存缩略图宽度，首次访问时懒生成。
	CoverStoreThumbWidth = 500
	// DefaultCoverCacheBytes 封面缓存默认总容量上限（2 GiB）。
	DefaultCoverCacheBytes int64 = 2 << 30
	// coverThumbSuffix 缩略图文件名后缀：<hash>_w500.jpg。
	coverThumbSuffix = "_w500"
)

// CoverThumbSuffix 暴露缩略图命名后缀，供路径反解（scan.CoverHashOfPath）
// 与 GC 共用同一套命名规则，避免缩略图被当成无引用文件清掉。
const CoverThumbSuffix = coverThumbSuffix

// coverThumbTTL 专辑目录缩略图在自动清理时的保留期。它和浏览器缓存一样是
// 可随时重建的派生文件，按「生成时间与内存最近命中时间取较大值」轮换：
// 生成超过这个时间、且期间没人再看过的缩略图会被回收。命中时间只记内存，
// 刻意不 os.Chtimes——那会让 NAS 机械盘被每次看图唤醒。
// 默认 30 天，允许用环境变量按天调整，避免大库/小盘场景只能改代码。
const defaultCoverThumbTTLDays = 30

func coverThumbTTL() time.Duration {
	raw := strings.TrimSpace(os.Getenv(envkeys.CoverThumbTTLDays))
	if raw != "" {
		if days, err := strconv.Atoi(raw); err == nil {
			if days < 7 {
				days = 7
			}
			if days > 3650 {
				days = 3650
			}
			return time.Duration(days) * 24 * time.Hour
		}
	}
	return defaultCoverThumbTTLDays * 24 * time.Hour
}

// 封面缓存的清理窗口：崩溃残留临时文件超过 1 小时才删；自动 GC 保留
// 10 分钟内的派生缩略图，手动清理仍保留 2 分钟「刚写入」保护；文件读失败
// 日志每小时最多打一条，避免大库刷屏。
const (
	coverTmpSweepAge      = time.Hour
	coverGCPinWindow      = 10 * time.Minute
	coverGCPinWindowForce = 2 * time.Minute
	coverErrLogInterval   = time.Hour
)

// 专辑缩略图的最近命中时间只放内存：用于自动 GC 判断「这张图最近还有人看」，
// 避免删掉常用热图。刻意不 os.Chtimes——那会让 NAS 机械盘被每次看图唤醒。
var (
	coverThumbHitsMu sync.Mutex
	coverThumbHits   = map[string]int64{}
)

func touchCoverThumb(path string) {
	coverThumbHitsMu.Lock()
	coverThumbHits[path] = time.Now().Unix()
	coverThumbHitsMu.Unlock()
}

func coverThumbHitAt(path string) (int64, bool) {
	coverThumbHitsMu.Lock()
	defer coverThumbHitsMu.Unlock()
	at, ok := coverThumbHits[path]
	return at, ok
}

// pruneCoverThumbHits 丢掉已经不存在的缩略图记录，避免 map 随浏览历史无限增长。
func pruneCoverThumbHits(seen map[string]bool) {
	coverThumbHitsMu.Lock()
	for p := range coverThumbHits {
		if !seen[p] {
			delete(coverThumbHits, p)
		}
	}
	coverThumbHitsMu.Unlock()
}

// coverStoreMu 协调「写缓存文件」与「GC 删除标记」：写入持读锁，GC 只在
// 复核引用/pin 并标记路径时持写锁, got 磁盘删除由 coverDeleting 继续隔离。
// 只靠 ScanJobBusy 挡不住封面编辑/按需补封面，force GC 会把刚写入、
// 还没进曲库引用的新封面当成无引用删掉，随后曲库落盘就指向 404。
var coverStoreMu sync.RWMutex

// coverStoreGCRunMu 只串行化多轮 GC，不参与封面读写，避免 GC 等待期间堵住请求。
var coverStoreGCRunMu sync.Mutex

// coverDeleting 标记已经通过引用/pin 复核、正在锁外删除的具体路径。
// 写入、读取和 pin 在 coverStoreMu 读锁内等待对应通道；GC 则必须在写锁内
// 完成复核并设置标记。这样 os.Remove 不必占全局写锁，也不会和同路径操作竞态。
var (
	coverDeletingMu sync.Mutex
	coverDeleting   = map[string]chan struct{}{}
)

func waitCoverFileDelete(path string) {
	path = filepath.Clean(path)
	for {
		coverDeletingMu.Lock()
		done := coverDeleting[path]
		coverDeletingMu.Unlock()
		if done == nil {
			return
		}
		<-done
	}
}

// beginCoverFileDelete 原子标记一组路径；任一文件已在删除时整组跳过。
func beginCoverFileDelete(paths ...string) bool {
	coverDeletingMu.Lock()
	defer coverDeletingMu.Unlock()
	for _, path := range paths {
		if _, ok := coverDeleting[filepath.Clean(path)]; ok {
			return false
		}
	}
	for _, path := range paths {
		coverDeleting[filepath.Clean(path)] = make(chan struct{})
	}
	return true
}

func endCoverFileDelete(paths ...string) {
	coverDeletingMu.Lock()
	for _, path := range paths {
		path = filepath.Clean(path)
		if done := coverDeleting[path]; done != nil {
			delete(coverDeleting, path)
			close(done)
		}
	}
	coverDeletingMu.Unlock()
}

// coverPins 保护「已选定封面文件、但还没写入曲库引用」的窗口：编辑封面时
// PickEmbeddedCover 可能直接返回几天前就存在的旧缓存（不写盘），手动 force GC
// 会把它当无引用删掉，随后 DB 落库就 404。只靠 mtime 判断保护不了这种旧文件。
var (
	coverPinsMu sync.Mutex
	coverPins   = map[string]int{}
)

// PinCoverPath 在「选中封面 → 写入曲库」之间钉住该缓存文件，返回幂等的 unpin。
// GC 会跳过所有 pinned 哈希；写库成功后调用方必须 unpin。
// 文件不存在/为空（例如刚被 GC 删掉）时返回 nil，调用方应把这次封面视为失败，
// 不能把不存在的路径写进曲库。
//
// 只支持内容寻址命名（<16hex>.jpg / <16hex>_w500.jpg，即 obj/ 与新缩略图）。
// 根目录旧图（embedded-*.jpg、32/64 位 hex 专辑缩略图）反解不出 16 位哈希，
// 这里返回 nil；它们由「删除标记 + 请求等待」保证不并发删除，不走 pin 契约。
//
// stat 与计数必须持 coverStoreMu 读锁，且先等待同路径删除结束：否则 GC 可以在
// 「stat 成功」与「加计数」之间把文件删掉，调用方随后把失效路径写进曲库。
func PinCoverPath(p string) func() {
	hash := coverHashFromPath(p)
	if hash == "" {
		return nil
	}
	coverStoreMu.RLock()
	defer coverStoreMu.RUnlock()
	waitCoverFileDelete(p)
	if st, err := os.Stat(p); err != nil || st.Size() == 0 {
		return nil
	}
	coverPinsMu.Lock()
	coverPins[hash]++
	coverPinsMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			coverPinsMu.Lock()
			if coverPins[hash] <= 1 {
				delete(coverPins, hash)
			} else {
				coverPins[hash]--
			}
			coverPinsMu.Unlock()
		})
	}
}

func coverPinned(hash string) bool {
	coverPinsMu.Lock()
	defer coverPinsMu.Unlock()
	return coverPins[hash] > 0
}

// coverHashFromPath 从 <16hex>.jpg / <16hex>_w500.jpg 反推哈希；其它命名返回空串。
func coverHashFromPath(p string) string {
	stem := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
	stem = strings.TrimSuffix(stem, coverThumbSuffix)
	if IsCoverHash(stem) {
		return stem
	}
	return ""
}

// CoverHash 返回图片内容的短哈希（sha256 前 16 位十六进制）。
func CoverHash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

// IsCoverHash 判断字符串是否是本缓存使用的 16 位十六进制哈希。
func IsCoverHash(s string) bool {
	if len(s) != 16 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// CoverStoreDir 返回内容寻址封面目录。
func CoverStoreDir() string {
	return filepath.Join(store.DataDir(), "covers", CoverStoreSubdir)
}

// CoverStorePath 返回哈希对应的原图（或预览图）路径。
func CoverStorePath(hash string) string {
	return filepath.Join(CoverStoreDir(), hash+".jpg")
}

// CoverStoreThumbPath 返回哈希对应的缩略图路径。
func CoverStoreThumbPath(hash string) string {
	return filepath.Join(CoverStoreDir(), hash+coverThumbSuffix+".jpg")
}

// WriteCoverFileAtomic 用临时文件 + rename 原子写入封面缓存，避免并发读到半截图。
// tmp 清理：失败路径上必须删 tmp，否则 obj 目录里会留下不计入 GC 的 .tmp 残骸。
// 写入持读锁，并通过 coverDeleting 等待同路径 GC 删除结束。
func WriteCoverFileAtomic(path string, data []byte) error {
	coverStoreMu.RLock()
	defer coverStoreMu.RUnlock()
	return writeCoverFileAtomicNoLock(path, data)
}

// writeCoverFileAtomicNoLock 供已持有 coverStoreMu 读锁的调用方使用。
// 目标路径与临时路径都可能正在被 GC 锁外清理，写入前必须等对应删除结束。
func writeCoverFileAtomicNoLock(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	tmp := path + "." + strconv.FormatInt(time.Now().UnixNano(), 10) + ".tmp"
	waitCoverFileDelete(path)
	waitCoverFileDelete(tmp)
	removed := false
	defer func() {
		if !removed {
			_ = os.Remove(tmp)
		}
	}()
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	removed = true
	return nil
}

// PreviewJPEG 把大图缩到落盘预览宽度；失败返回 nil（调用方回退原图）。
func PreviewJPEG(data []byte) []byte {
	return ThumbnailJPEGWidth(data, CoverStorePreviewWidth)
}

// ServeCoverHash 直接按内容哈希返回缩略图（首次访问懒生成），命中后长缓存。
// 不再重建曲库视图、不逐首 DbWrite。
// 返回 false 表示缓存文件不存在/为空（被 GC 或人工误删、恢复备份缺 data/covers），
// 调用方应继续尝试音频内嵌封面或专辑目录封面，而不是直接给用户 404。
func ServeCoverHash(w http.ResponseWriter, r *http.Request, hash string) bool {
	if !IsCoverHash(hash) {
		return false
	}
	orig := CoverStorePath(hash)
	thumb := CoverStoreThumbPath(hash)
	// 缩略图生成在 store 读锁之外完成（finishCoverThumb 内部会拿写缓存锁），
	// 否则 RWMutex 在有等待写者时递归读锁可能卡住。
	if st, err := os.Stat(thumb); err != nil || st.Size() == 0 {
		e := coverGenLock("hash:" + hash)
		// 闭包 + defer：即使 finishCoverThumb 因畸形图 panic，锁也会释放；
		// 否则这把锁会永久留在 coverGenKey 里，该哈希的后续请求全部卡死
		// （与 ServeCover 用同一套保护）。
		func() {
			e.mu.Lock()
			defer coverGenUnlock(e)
			if st, err := os.Stat(thumb); err == nil && st.Size() > 0 {
				return
			}
			if st, err := os.Stat(orig); err == nil && st.Size() > 0 {
				_ = finishCoverThumb(orig, thumb, CoverStoreThumbWidth)
			}
		}()
	}
	// 锁内把小封面读进内存即释放：慢客户端不再占着读锁阻塞 GC 拿写锁；
	// 读进内存而非持有 fd，避免 Windows 上 GC 并发删除时出现“文件被占用”
	// 的假性失败（那种失败会被记成删除失败并打 WARN）。
	coverStoreMu.RLock()
	data, modTime, ok := readCoverForServe(thumb)
	if !ok {
		data, modTime, ok = readCoverForServe(orig)
	}
	coverStoreMu.RUnlock()
	if !ok {
		return false
	}
	// 确认文件存在后再记访问时间：否则 404 的哈希也会留下假命中。
	touchCover(hash)
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeContent(w, r, "cover.jpg", modTime, bytes.NewReader(data))
	return true
}

// readCoverForServe 在调用方持有的 coverStoreMu 读锁内把缓存封面读进内存，
// 返回内容与修改时间。缩略图很小（≤500px）；内容寻址原图超过 1MiB 时通常只
// 存预览，且写入前最多 CoverEmbedMax。专辑目录原图由 ServeCover 流式发送，
// 不经过这里。读完即释放锁，让慢客户端不阻塞 GC；不持有 fd 也避免了 Windows
// 删除语义带来的“被占用”假失败。
func readCoverForServe(path string) ([]byte, time.Time, bool) {
	waitCoverFileDelete(path)
	st, err := os.Stat(path)
	if err != nil || st.Size() == 0 {
		return nil, time.Time{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return nil, time.Time{}, false
	}
	return data, st.ModTime(), true
}

// CoverRoot 是封面缓存根目录（data/covers）。
func CoverRoot() string {
	return filepath.Join(store.DataDir(), "covers")
}

// isCoverThumbFileName 识别旧版专辑目录封面的 hex 缩略图文件名：
// 32 位 hex（早期实现）与 64 位 hex（CoverThumbPath 用完整 sha256）。
// 它们是按源路径/mtime/缩略图版本派生的缓存，没有曲库引用字段，
// 手动清理后可按需重建。
func isCoverThumbFileName(name string) bool {
	if !strings.HasSuffix(name, ".jpg") {
		return false
	}
	stem := strings.TrimSuffix(name, ".jpg")
	if len(stem) != 32 && len(stem) != 64 {
		return false
	}
	_, err := hex.DecodeString(stem)
	return err == nil
}

// CoverStoreStats 统计缓存文件数与字节数。
// newFiles/newBytes = 内容寻址子目录 obj/（新实现）
// legacyFiles/legacyBytes = 根目录下旧版 embedded-*.jpg 与 32/64 位 hex 专辑缩略图
// （都是可重建的派生缓存，手动清理会删除，自动清理按 TTL 回收）。
// dirErr 非空表示「目录本身读不了」（权限/ACL），此时计数为 0 不代表缓存为空，
// 调用方应展示错误而不是「空缓存」。fileErrCount 是「单个文件 Info() 读不了」
// 的数量：目录本身可读、只是个别缓存文件异常，两者文案要分开，不能把单个
// 文件 ACL 异常误报成“整个目录不可读”。
func CoverStoreStats() (newFiles int, newBytes int64, legacyFiles int, legacyBytes int64, fileErrCount int, dirErr error) {
	if ents, e := os.ReadDir(CoverStoreDir()); e == nil {
		for _, ent := range ents {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".jpg") {
				continue
			}
			info, e2 := ent.Info()
			if e2 != nil {
				if !os.IsNotExist(e2) {
					noteCoverFileReadErr(filepath.Join(CoverStoreDir(), ent.Name()), e2)
					fileErrCount++
				}
				continue
			}
			newFiles++
			newBytes += info.Size()
		}
	} else {
		noteCoverRootReadErr("obj/", CoverStoreDir(), e)
		if !os.IsNotExist(e) {
			dirErr = e
		}
	}
	if ents, e := os.ReadDir(CoverRoot()); e == nil {
		for _, ent := range ents {
			name := ent.Name()
			if ent.IsDir() || !strings.HasSuffix(name, ".jpg") ||
				(!strings.HasPrefix(name, "embedded-") && !isCoverThumbFileName(name)) {
				continue
			}
			info, e2 := ent.Info()
			if e2 != nil {
				if !os.IsNotExist(e2) {
					noteCoverFileReadErr(filepath.Join(CoverRoot(), ent.Name()), e2)
					fileErrCount++
				}
				continue
			}
			legacyFiles++
			legacyBytes += info.Size()
		}
	} else {
		noteCoverRootReadErr("统计", CoverRoot(), e)
		if !os.IsNotExist(e) && dirErr == nil {
			dirErr = e
		}
	}
	return newFiles, newBytes, legacyFiles, legacyBytes, fileErrCount, dirErr
}

// noteCoverRootReadErr 把缓存目录不可读（权限/ACL，不含「还不存在」）记录出来，
// 否则设置页会把「读不了」显示成「0 个文件」，手动清理也像是什么都没做。
// 按小时限流，避免 /api/cache 刷新时刷屏。目录级与文件级各自独立限流：
// 共用同一个时间戳会让先出现的那类错误把另一类完全吞掉。
var (
	coverRootErrLogAt atomic.Int64
	coverFileErrLogAt atomic.Int64
)

func noteCoverRootReadErr(op, dir string, err error) {
	if err == nil || os.IsNotExist(err) {
		return
	}
	now := time.Now().Unix()
	prev := coverRootErrLogAt.Load()
	if now-prev < 3600 {
		return
	}
	if !coverRootErrLogAt.CompareAndSwap(prev, now) {
		return
	}
	store.Logf("WARN", fmt.Sprintf("Cover cache directory unreadable (%s %s): %v", op, dir, err))
}

// noteCoverFileReadErr 记录单个缓存文件读不了的具体路径，与目录级错误各自按小时限流，
// 让设置页的「详见服务端日志」确实能查到是哪个文件。
func noteCoverFileReadErr(path string, err error) {
	if err == nil || os.IsNotExist(err) {
		return
	}
	now := time.Now().Unix()
	prev := coverFileErrLogAt.Load()
	if now-prev < int64(coverErrLogInterval/time.Second) || !coverFileErrLogAt.CompareAndSwap(prev, now) {
		return
	}
	store.Logf("WARN", fmt.Sprintf("Cover cache file unreadable: %s: %v", path, err))
}

// sweepCoverTmpFiles 清掉进程被 kill/崩溃时留下的 .tmp 残骸。
// WriteCoverFileAtomic 的临时文件名是「<目标>.<纳秒>.tmp」，正常失败会自己删；
// 但崩溃后残留既不计入 CoverStoreStats（只统计 .jpg），也不会被 GC 枚举命中，
// 会一直占磁盘且不进入容量上限。只删超过 1 小时的，避免误删正在写的那份。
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

// ---------------- 访问时间（内存 + 批量落盘） ----------------

var (
	coverAccessMu     sync.Mutex
	coverAccess       = map[string]int64{}
	coverAccessLoaded bool
	// 访问表有未落盘的改动（读取合并或上次写盘失败），下一轮 GC 要重试写入。
	coverAccessDirty bool
	// 读失败后的退避时间点：避免每个封面请求/每个 GC 候选都重读打不开的 access.json。
	coverAccessNextLoadAt int64
	// coverAccessTouchGen 每次 touchCover 递增。pruneCoverAccess 在「快照 → 写盘」
	// 之间会短暂释放锁，写盘成功后要用它判断期间是否有新命中（否则会把新命中
	// 置的 dirty 清掉，值永远不落盘）。
	coverAccessTouchGen int64
)

const coverAccessRetryInterval = 30 * time.Second

// readCoverAccessFile 供测试统计真实读盘次数；生产环境就是 os.ReadFile。
var readCoverAccessFile = os.ReadFile

// removeCoverFile 供测试模拟文件已消失；生产环境就是 os.Remove。
var removeCoverFile = os.Remove

// readCoverDir 供测试注入 DirEntry（例如模拟 Info 失败）；生产环境就是 os.ReadDir。
var readCoverDir = os.ReadDir

func coverAccessFile() string {
	return filepath.Join(store.DataDir(), "covers", "access.json")
}

// ensureCoverAccessLoadedLocked 返回访问表是否可用。
// 失败时有 30 秒退避，期间不再读盘；成功加载时磁盘旧值不会覆盖内存里更新的命中。
func ensureCoverAccessLoadedLocked() bool {
	if coverAccessLoaded {
		return true
	}
	now := time.Now().Unix()
	if now < coverAccessNextLoadAt {
		return false
	}
	// 在读之前先记录退避点：即使这次失败，30 秒内也不会再有第二次磁盘读。
	coverAccessNextLoadAt = now + int64(coverAccessRetryInterval/time.Second)
	b, err := readCoverAccessFile(coverAccessFile())
	if err != nil {
		if os.IsNotExist(err) {
			// 还没有 access.json：视为空表，后续 GC 正常写入即可。
			coverAccessLoaded = true
			return true
		}
		// 其它错误（权限/IO）：保持「未加载」，本次调用方应跳过 access 读写；
		// 不能直接标记已加载，否则 GC 会用空表覆盖掉原有访问时间。
		noteCoverFileReadErr(coverAccessFile(), err)
		return false
	}
	var m map[string]int64
	if err := json.Unmarshal(b, &m); err != nil {
		// 内容损坏无法恢复：记一条日志后按空表继续，GC 会重写一份。
		store.Logf("WARN", "Cover cache access table corrupted; rebuilt as empty: "+err.Error())
		coverAccessLoaded = true
		// 即使 keep 恰好和内存表一致也要重写，避免损坏文件一直留着。
		coverAccessDirty = true
		return true
	}
	for k, v := range m {
		cur, ok := coverAccess[k]
		if !ok {
			// 磁盘独有：直接加载，不算内存/磁盘不一致。
			coverAccess[k] = v
			continue
		}
		if v > cur {
			// 磁盘更新的值优先；内存表因此需要回写。
			coverAccess[k] = v
			coverAccessDirty = true
		} else if v != cur {
			// 读失败期间 touchCover 记的新命中更晚，保留内存值并等待回写。
			coverAccessDirty = true
		}
	}
	// 内存里有、磁盘里没有的命中同样需要落盘。
	for k := range coverAccess {
		if _, ok := m[k]; !ok {
			coverAccessDirty = true
			break
		}
	}
	coverAccessLoaded = true
	return true
}

func writeCoverAccessFile(m map[string]int64) error {
	if err := os.MkdirAll(filepath.Dir(coverAccessFile()), 0o750); err != nil {
		store.Logf("WARN", "Failed to write the cover cache access table: "+err.Error())
		return err
	}
	b, err := json.Marshal(m)
	if err != nil {
		store.Logf("WARN", "Failed to serialize the cover cache access table: "+err.Error())
		return err
	}
	// GC 的实际文件删除已在锁外进行；访问表写入仍走统一的读锁与路径等待，
	// 避免和 tmp 清理或另一份 access.json 写入交错。
	if err := WriteCoverFileAtomic(coverAccessFile(), b); err != nil {
		store.Logf("WARN", "Failed to write the cover cache access table: "+err.Error())
		return err
	}
	return nil
}

func touchCover(hash string) {
	if !IsCoverHash(hash) {
		return
	}
	// 只更新内存，不读盘：封面请求路径上不能因为 access.json 读不了而卡住。
	coverAccessMu.Lock()
	coverAccess[hash] = time.Now().Unix()
	// 标记待回写：即使已经加载过 access.json，新命中也要在下次 GC 末尾落盘，
	// 否则进程重启后热点保护丢失，刚看过的无引用封面可能被自动回收。
	coverAccessDirty = true
	coverAccessTouchGen++
	coverAccessMu.Unlock()
	// 不在这里落盘：首次访问或第 200 次访问都不应唤醒数据盘。
	// access.json 由 GC 末尾的 pruneCoverAccess 一次性写入；进程异常退出时
	// 丢失近期访问时间只会影响回收顺序，文件 mtime 仍是可用兜底。
}

func coverAccessAt(hash string) (int64, bool) {
	coverAccessMu.Lock()
	defer coverAccessMu.Unlock()
	if !ensureCoverAccessLoadedLocked() {
		return 0, false
	}
	v, ok := coverAccess[hash]
	return v, ok
}

// coverAccessAtMemory 只看内存命中，不触发读盘：访问表不可读时用它兜底。
func coverAccessAtMemory(hash string) int64 {
	coverAccessMu.Lock()
	defer coverAccessMu.Unlock()
	return coverAccess[hash]
}

// pruneCoverAccess 丢弃已不存在的哈希记录，并在有变化时落盘。
// 访问表读不出来时直接跳过：不能用不完整数据覆盖 access.json。
func pruneCoverAccess(keep map[string]int64) {
	coverAccessMu.Lock()
	if !ensureCoverAccessLoadedLocked() {
		coverAccessMu.Unlock()
		store.Logf("WARN", "Cover cache access table temporarily unreadable; skipping access pruning this time (no write)")
		return
	}
	snap := make(map[string]int64, len(keep))
	for h := range keep {
		if at, ok := coverAccess[h]; ok {
			snap[h] = at
			continue
		}
		snap[h] = 0
	}
	changed := len(coverAccess) != len(snap)
	if !changed {
		for h, at := range snap {
			if old, ok := coverAccess[h]; !ok || old != at {
				changed = true
				break
			}
		}
	}
	// 上次写盘失败（coverAccessDirty）时，即使本轮内容没变也要重试一次。
	needWrite := changed || coverAccessDirty
	// 记下写盘代次：写盘期间可能有人 touchCover（并发看图），它的命中不在
	// out 里，不能在这之后把 dirty 当成已回写清掉。
	gen := coverAccessTouchGen
	coverAccess = snap
	out := make(map[string]int64, len(snap))
	for k, v := range snap {
		out[k] = v
	}
	coverAccessMu.Unlock()
	if needWrite {
		if err := writeCoverAccessFile(out); err != nil {
			coverAccessMu.Lock()
			coverAccessDirty = true
			coverAccessMu.Unlock()
			return
		}
		coverAccessMu.Lock()
		if coverAccessTouchGen == gen {
			coverAccessDirty = false
		} else {
			// 写盘期间有新命中：保持待回写，下一轮 GC 会把它一起落盘。
			coverAccessDirty = true
		}
		coverAccessMu.Unlock()
	}
}

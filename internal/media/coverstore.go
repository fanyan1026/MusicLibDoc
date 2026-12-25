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
	"net/http"
	"os"
	"path/filepath"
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

// CoverThumbSuffix 暴露缩略图命名后缀，供路径反解（scan 包的 CoverHashOfPath）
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

// coverHashMemo 记录「同目录 + 同长度 + 同样本」的封面哈希。
// 一张专辑里十几首曲子内嵌的是同一张图，逐首完整 sha256 是纯浪费 ——
// 实测这一项在扫描里占 14% CPU。键取目录 + 字节长度，再用首尾各 2KB 的
// 样本确认是同一张图，避免同长度不同图的极小概率串号。
type coverHashMemoEntry struct {
	sample [32]byte
	hash   string
}

var (
	coverHashMemo   sync.Map // map[string]coverHashMemoEntry
	coverHashMemoN  atomic.Int64
	coverHashMemoMu sync.Mutex
)

const (
	coverSampleBytes = 2048
	coverHashMemoMax = 8192 // 超过就整体清空：一个库的专辑数远到不了这个量级
)

// coverSample 取首尾各 2KB 拼起来的指纹，用于快速判断两张图是否同一份。
// 只在本文件里用来给缓存键做二次校验，不外露。
func coverSample(data []byte) [32]byte {
	n := coverSampleBytes
	if len(data) < n {
		n = len(data)
	}
	h := sha256.New()
	h.Write(data[:n])
	h.Write(data[len(data)-n:])
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

// CoverHashReuse 按「目录 + 长度 + 样本」复用内嵌封面的完整哈希：命中就省掉
// 一次全量 sha256，未命中才真算，并记进缓存。dir 传封面所属目录（专辑目录）。
func CoverHashReuse(dir string, data []byte) string {
	if len(data) == 0 {
		return CoverHash(data)
	}
	sample := coverSample(data)
	key := dir + "|" + strconv.Itoa(len(data))
	if v, ok := coverHashMemo.Load(key); ok {
		if e, ok := v.(coverHashMemoEntry); ok && e.sample == sample {
			return e.hash
		}
	}
	h := CoverHash(data)
	if coverHashMemoN.Load() >= coverHashMemoMax {
		coverHashMemoMu.Lock()
		if coverHashMemoN.Load() >= coverHashMemoMax {
			coverHashMemo.Range(func(k, _ interface{}) bool {
				coverHashMemo.Delete(k)
				return true
			})
			coverHashMemoN.Store(0)
		}
		coverHashMemoMu.Unlock()
	}
	// 键相同就只覆盖值、不计数：同一专辑目录里重复出现的同一张图不该把缓存
	// 预算提前耗尽。Swap 的 loaded 直接告诉我们这个键是不是已经在了。
	if _, loaded := coverHashMemo.Swap(key, coverHashMemoEntry{sample: sample, hash: h}); !loaded {
		coverHashMemoN.Add(1)
	}
	return h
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
	unlock := store.LockPath(path)
	defer unlock()
	return writeCoverFileAtomicNoLock(path, data)
}

// writeCoverFileAtomicNoLock 供已持有 coverStoreMu 读锁与 store.LockPath(path) 的调用方使用。
// 目标路径与临时路径都可能正在被 GC 锁外清理，写入前必须等对应删除结束。
func writeCoverFileAtomicNoLock(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	waitCoverFileDelete(path)
	// 随机临时名避免并发撞名；同路径互斥（由调用方 LockPath）避免 Windows 上
	// 两个 rename 替换同一目标时出现 Access denied / 互相覆盖。
	tmpFile, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := tmpFile.Name()
	removed := false
	defer func() {
		if !removed {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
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
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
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
	data, err := os.ReadFile(path) // #nosec G304 -- path 是封面缓存/专辑目录下的路径，已由上层校验在库内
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

// ---------------- 访问时间（内存 + 批量落盘） ----------------

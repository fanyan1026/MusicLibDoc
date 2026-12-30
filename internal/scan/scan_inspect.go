package scan

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/coverlib"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/storage"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"github.com/fanyan1026/MusicLibDoc/internal/trackissue"
)

var (
	// coverOnce 确保封面缓存目录只创建一次
	coverOnce sync.Once
)

// embeddedCoverPathIn 是带目录的版本：同专辑十几首曲子里嵌的往往是同一张图，
// 按「目录 + 长度 + 首尾样本」复用已算好的完整 sha256，省掉重复的全量哈希。
func embeddedCoverPathIn(dir string, data []byte) string {
	return coverlib.EmbeddedCoverPathIn(dir, data)
}

// CoverExistsClear 清空封面文件与音频内嵌封面的内存缓存。
// GC 物理删除文件后必须同时清掉 embeddedCoverMemo，否则下一次扫描或视图重建
// 会把 memo 中已删除的路径重新写回曲库。
func CoverExistsClear() {
	coverlib.ClearExistsCache()
	embeddedCoverMemo.Range(func(k, _ interface{}) bool {
		embeddedCoverMemo.Delete(k)
		return true
	})
}

// PickEmbeddedCover 扫描阶段算出内嵌封面的落地路径，并返回真正需要落盘的字节。
// 实现已迁至 internal/coverlib，这里保留扫描流程与测试兼容包装。
func PickEmbeddedCover(audioPath string, data []byte) (string, []byte) {
	return coverlib.PickEmbeddedCover(audioPath, data)
}

// EmbeddedCoverWork 保留给 InspectTrack 的单曲调用方。全库扫描使用独立
// embeddedCoverSession，避免一次取消扫描的暂存字节残留到下一次扫描。
var EmbeddedCoverWork sync.Map

// embeddedCoverSession 保存一次扫描的封面暂存与 pin。复用旧文件时 Pick 只
// 返回路径、不写盘，mtime 保护不到这种文件，必须在曲库引用提交前显式 pin。
type embeddedCoverSession struct {
	work   sync.Map
	pinsMu sync.Mutex
	pins   map[string]func()
}

func newEmbeddedCoverSession() *embeddedCoverSession {
	return &embeddedCoverSession{pins: map[string]func(){}}
}

func (s *embeddedCoverSession) pick(audioPath string, data []byte) (string, []byte) {
	// Pin 与 Pick 的 stat 之间文件可能被 GC 删除；失败后重取一次，让 Pick
	// 返回待写入字节。仍失败就不把失效路径交给曲目记录。
	for attempt := 0; attempt < 2; attempt++ {
		path, payload := PickEmbeddedCover(audioPath, data)
		if path == "" {
			return "", nil
		}
		if len(payload) > 0 {
			s.work.Store(path, payload)
			return path, payload
		}
		if s.pin(path) {
			return path, nil
		}
	}
	return "", nil
}

func (s *embeddedCoverSession) pin(path string) bool {
	s.pinsMu.Lock()
	if _, ok := s.pins[path]; ok {
		s.pinsMu.Unlock()
		return true
	}
	s.pinsMu.Unlock()
	unpin := media.PinCoverPath(path)
	if unpin == nil {
		return false
	}
	s.pinsMu.Lock()
	if _, exists := s.pins[path]; exists {
		s.pinsMu.Unlock()
		unpin()
		return true
	}
	s.pins[path] = unpin
	s.pinsMu.Unlock()
	return true
}

func (s *embeddedCoverSession) release() {
	// 未提交的暂存字节直接丢弃；已落盘文件是否回收由 DB 引用与后续 GC 决定。
	s.work.Range(func(k, _ interface{}) bool {
		s.work.Delete(k)
		return true
	})
	s.pinsMu.Lock()
	pins := make([]func(), 0, len(s.pins))
	for path, unpin := range s.pins {
		pins = append(pins, unpin)
		delete(s.pins, path)
	}
	s.pinsMu.Unlock()
	for _, unpin := range pins {
		unpin()
	}
}

// FlushEmbeddedCoverPath 只落盘单曲暂存里的指定封面，返回该路径是否可用。
// 单曲复检必须用它而不是整表 FlushEmbeddedCovers：整表 flush 会把并发请求
// 刚登记、还没写库的封面一起消费掉，其中一个失败就再也拿不到自己的字节。
// 这里不 pin：pin 必须由「写库的人」在写库后释放，否则调用方提前返回就永久泄漏。
// 落盘到写库之间的 GC 窗口改为「刷新 mtime」来覆盖：封面 GC 只保护最近写入的
// 文件，复用一份旧文件时可能正好落在删除窗口里，写库后曲库就会指向失效路径。
func FlushEmbeddedCoverPath(path string) bool {
	if path == "" {
		return false
	}
	if st, err := os.Stat(path); err == nil && st.Size() > 0 {
		// 复用旧文件时刷新失败就放弃它：mtime 保护失效意味着 force GC 可能在
		// 写库前删掉，返回 true 会让曲库落到 404 路径，比暂时没有封面更糟。
		return refreshCoverFreshness(path, st)
	}
	v, ok := EmbeddedCoverWork.LoadAndDelete(path)
	if !ok {
		return false
	}
	data, _ := v.([]byte)
	if len(data) == 0 {
		return false
	}
	if err := media.WriteCoverFileAtomic(path, data); err != nil {
		store.Logf("WARN", "Failed to save cover ("+path+"): "+storage.DescribeFSAccessError(err, filepath.Dir(path), true))
		return false
	}
	st, err := os.Stat(path)
	if err != nil || st.Size() == 0 {
		return false
	}
	if !refreshCoverFreshness(path, st) {
		return false
	}
	coverlib.RememberCachedCover(path)
	return true
}

// refreshCoverFreshness 把「已存在但 mtime 较旧」的封面刷新成当前时间，让封面 GC
// 的最近写入保护覆盖「落盘 → 写库」这段窗口。已经足够新的不碰，避免在 NAS 上
// 无谓唤醒机械盘。返回 false 表示刷新失败、保护没有生效，调用方不应再把这个
// 路径当成可用封面（否则写库后可能正好被 force GC 删掉，页面上就是 404）。
func refreshCoverFreshness(path string, st os.FileInfo) bool {
	const freshWindow = 2 * time.Minute
	if st == nil || time.Since(st.ModTime()) < freshWindow {
		return true
	}
	now := time.Now()
	if err := os.Chtimes(path, now, now); err != nil {
		// ACL 允许删除却不允许改 mtime 时保护会静默失效，日志带上完整路径与授权提示。
		store.Logf("WARN", "Failed to refresh cover mtime; not referencing this cover: "+path+" "+
			storage.DescribeFSAccessError(err, filepath.Dir(path), true))
		return false
	}
	return true
}

// flushEmbeddedCoverWork 单 goroutine 批量落盘内嵌封面。pin 非空时，复用或
// 新写入的文件都必须成功 pin 才算可用，防止曲库提交前被 GC 删除。
func flushEmbeddedCoverWork(work *sync.Map, pin func(string) bool) (failed int, failedPaths map[string]bool) {
	failedPaths = map[string]bool{}
	coverOnce.Do(func() { _ = os.MkdirAll(filepath.Join(store.DataDir(), "covers"), 0o750) })
	work.Range(func(k, v interface{}) bool {
		// 落盘后立刻从暂存表移除，避免封面字节在进程生命周期内常驻。
		defer work.Delete(k)
		path := k.(string)
		data := v.([]byte)
		if coverlib.HasCachedCover(path) {
			if st, err := os.Stat(path); err == nil && st.Size() > 0 {
				if pin == nil || pin(path) {
					return true
				}
			}
			coverlib.ForgetCachedCover(path)
		}
		if st, err := os.Stat(path); err == nil && st.Size() > 0 {
			if pin == nil || pin(path) {
				coverlib.RememberCachedCover(path)
				return true
			}
		}
		if err := media.WriteCoverFileAtomic(path, data); err == nil {
			if pin == nil || pin(path) {
				coverlib.RememberCachedCover(path)
				return true
			}
			failed++
			failedPaths[path] = true
			if failed <= 5 {
				store.Logf("WARN", "Cover cache file disappeared after writing ("+path+"); check for concurrent cache cleanup")
			}
		} else {
			failed++
			failedPaths[path] = true
			// WARN 会立即刷盘。目录整体不可写时逐张记录会形成日志/磁盘风暴，
			// 只保留前 5 条具体路径；完整失败数由 ScanResult.Stats.cover_failed 汇总。
			if failed <= 5 {
				store.Logf("WARN", "Failed to save cover ("+path+"): "+storage.DescribeFSAccessError(err, filepath.Dir(path), true))
			}
		}
		return true
	})
	return failed, failedPaths
}

// DropFailedEmbeddedCovers 清掉落盘失败曲目的封面字段：曲库不能指向
// 不存在的缓存文件，否则封面接口必然 404，GC 还会把它当成有效引用。
// 返回被清空的曲目数。
func DropFailedEmbeddedCovers(tracks []model.Track, failedPaths map[string]bool) int {
	if len(failedPaths) == 0 {
		return 0
	}
	dropped := 0
	for i := range tracks {
		t := &tracks[i]
		p := t.CoverEmbeddedPath
		if p == "" || !failedPaths[p] {
			continue
		}
		t.ClearCoverRef()
		dropped++
	}
	return dropped
}

// writePlaceholderLrc 写纯音乐占位歌词。新建文件没有留底，所以只做“写后读回校验”：
// 写入报错或内容不一致时由 TxWrite 删除半成品，并把错误返回给调用方记录，
// 不再像旧的硬链接直写那样静默失败。
func writePlaceholderLrc(target, text string) error {
	return store.TxWrite(target, func() error {
		return store.AtomicWrite(target, text)
	}, func(p string) error {
		got, err := os.ReadFile(p) // #nosec G304 -- p 为刚写入的占位歌词
		if err != nil {
			return err
		}
		if string(got) != text {
			return fmt.Errorf("读回内容与写入不一致（写入 %d 字节，读回 %d 字节）", len(text), len(got))
		}
		return nil
	})
}

// 问题列表读写、标签与状态重算的实现已迁至 internal/trackissue；这里保留扫描
// 包内部与测试使用的薄包装。

func IssueList(rec model.Track) []model.Issue { return trackissue.List(rec) }

func SetIssues(rec *model.Track, issues []model.Issue) { trackissue.Set(rec, issues) }

func GetExtra(i model.Issue) model.NoteParams { return trackissue.Extra(i) }

func RecomputeStatus(rec *model.Track) *model.Track { return trackissue.RecomputeStatus(rec) }

func DropIssue(rec *model.Track, code string) { trackissue.Drop(rec, code) }

func AddIssue(rec *model.Track, code, level, detail, fix string, extra model.NoteParams) {
	trackissue.Add(rec, code, level, detail, fix, extra)
}

// ---------------- 逐曲检测 ----------------

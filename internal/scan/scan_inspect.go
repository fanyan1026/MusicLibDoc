package scan

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/storage"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

var (
	// coverOnce 确保封面缓存目录只创建一次
	coverOnce sync.Once
	// coverExists 内存缓存已落盘的封面 md5，避免每首都 os.Stat
	coverExists sync.Map // map[string]struct{}
)

// embeddedCoverPathIn 是带目录的版本：同专辑十几首曲子里嵌的往往是同一张图，
// 按「目录 + 长度 + 首尾样本」复用已算好的完整 sha256，省掉重复的全量哈希。
func embeddedCoverPathIn(dir string, data []byte) string {
	return media.CoverStorePath(media.CoverHashReuse(dir, data))
}

// CoverExistsClear 清空封面文件与音频内嵌封面的内存缓存。
// GC 物理删除文件后必须同时清掉 embeddedCoverMemo，否则下一次扫描或视图重建
// 会把 memo 中已删除的路径重新写回曲库。
func CoverExistsClear() {
	coverExists.Range(func(k, _ interface{}) bool {
		coverExists.Delete(k)
		return true
	})
	embeddedCoverMemo.Range(func(k, _ interface{}) bool {
		embeddedCoverMemo.Delete(k)
		return true
	})
}

// PickEmbeddedCover 扫描阶段算出内嵌封面的落地路径，并返回真正需要落盘的字节。
// 真正写盘由 FlushEmbeddedCovers 在扫描结束后统一做（单 goroutine 批量写入，
// 避免 4 worker 并发 os.MkdirAll / os.Stat / os.WriteFile 打 NAS）。
// 超过 1MiB 的封面只保留 1000px 预览，避免整张原图常驻内存导致大库爆内存。
func PickEmbeddedCover(audioPath string, data []byte) (string, []byte) {
	if len(data) == 0 || len(data) > media.CoverEmbedMax {
		return "", nil
	}
	norm, ok := media.NormalizeEmbeddedCoverForCache(data)
	if !ok {
		// 不识别的坏封面/不支持且无法转码的格式直接跳过：落盘后也会被
		// ServeCoverHash 的读时校验删除，导致下次扫描重复写入的 404 循环。
		return "", nil
	}
	data = norm
	p := embeddedCoverPathIn(filepath.Dir(audioPath), data)
	if _, done := coverExists.Load(p); done {
		// 缓存命中后仍二次确认文件确实存在：进程内曾发生过 GC，
		// coverExists 还留着但物理文件已经被删；直接返回会让曲库指向 404。
		if st, err := os.Stat(p); err == nil && st.Size() > 0 {
			return p, nil
		}
		coverExists.Delete(p)
	}
	if st, err := os.Stat(p); err == nil && st.Size() > 0 {
		coverExists.Store(p, struct{}{})
		return p, nil
	}
	payload := data
	if len(data) > media.CoverStoreOrigMax {
		if prev := media.PreviewJPEG(data); len(prev) > 0 {
			payload = prev
		}
		// 缩略失败（头部与尾部完整但内部数据损坏）时仍原样落盘（已受
		// CoverEmbedMax 限制），读时结构校验能通过，缓存链路仍有原始字节可回退。
	}
	return p, append([]byte(nil), payload...)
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
	coverExists.Store(path, struct{}{})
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
		if _, done := coverExists.Load(path); done {
			if st, err := os.Stat(path); err == nil && st.Size() > 0 {
				if pin == nil || pin(path) {
					return true
				}
			}
			coverExists.Delete(path)
		}
		if st, err := os.Stat(path); err == nil && st.Size() > 0 {
			if pin == nil || pin(path) {
				coverExists.Store(path, struct{}{})
				return true
			}
		}
		if err := media.WriteCoverFileAtomic(path, data); err == nil {
			if pin == nil || pin(path) {
				coverExists.Store(path, struct{}{})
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
		p := core.Str(t.Extra["cover_embedded_path"])
		if p == "" || !failedPaths[p] {
			continue
		}
		t.DeleteExtra("cover_embedded_path")
		t.DeleteExtra("cover_hash")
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

// IssueList 返回曲目的类型化问题列表；没有问题时返回空切片。
func IssueList(rec model.Track) []model.Issue {
	if rec.Issues == nil {
		return []model.Issue{}
	}
	return rec.Issues
}

// SetIssues 写回类型化问题列表，并把 nil 归一为空切片。
func SetIssues(rec *model.Track, issues []model.Issue) {
	if rec == nil {
		return
	}
	// nil slice 序列化成 JSON null，前端直接 t.issues.length 会崩。
	// 统一在这里归一成空数组，所有调用点都受益（含已标记/去重后清空的情况）。
	if issues == nil {
		issues = []model.Issue{}
	}
	rec.Issues = issues
}

// GetExtra 返回问题记录携带的扩展参数（problems[].extra 协议载荷）。
// 参数与返回值都是类型化/命名载荷：未知字段仍保留在 Issue.Extra 中。
func GetExtra(i model.Issue) model.NoteParams {
	if i.Extra != nil {
		if m, ok := i.Extra["extra"].(map[string]any); ok {
			return model.NoteParams(m)
		}
	}
	return model.NoteParams{}
}

// RecomputeStatus 按问题列表、人工可见性与重命名开关重算曲目状态与 issue_count。
func RecomputeStatus(rec *model.Track) *model.Track {
	if rec == nil {
		return nil
	}
	renameOn := renameAudioOn()
	vis := 0
	hasHigh := false
	for _, i := range IssueList(*rec) {
		extra := GetExtra(i)
		if b, _ := extra["hidden"].(bool); b {
			continue
		}
		if i.Code == "instrumental" {
			continue
		}
		if i.Level == "info" {
			continue
		}
		if b, _ := extra["rename_only"].(bool); b && !renameOn {
			continue
		}
		vis++
		if i.Level == "high" {
			hasHigh = true
		}
	}
	rec.SetExtra("issue_count", vis)
	switch {
	case hasHigh:
		rec.Status = "bad"
	case vis > 0:
		rec.Status = "warn"
	default:
		rec.Status = "ok"
	}
	return rec
}

var renameAudioCache struct {
	mu  sync.Mutex
	at  time.Time
	val bool
}

// renameAudioCacheTTL 控制 rename_audio_with_lrc 配置的内存缓存刷新间隔。
const renameAudioCacheTTL = 3 * time.Second

func renameAudioOn() bool {
	renameAudioCache.mu.Lock()
	defer renameAudioCache.mu.Unlock()
	if time.Since(renameAudioCache.at) < renameAudioCacheTTL {
		return renameAudioCache.val
	}
	v := store.LoadConfigSnapshot().RenameAudioWithLRC
	renameAudioCache.at = time.Now()
	renameAudioCache.val = v
	return v
}

// invalidateRenameAudioCache 在设置变更后同时清空时间与值，避免 3 秒窗口内读到旧值。
func InvalidateRenameAudioCache() {
	renameAudioCache.mu.Lock()
	renameAudioCache.at = time.Time{}
	renameAudioCache.val = false
	renameAudioCache.mu.Unlock()
}

func DropIssue(rec *model.Track, code string) {
	if rec == nil {
		return
	}
	// 同 dropLyricIssues：nil slice 会序列化成 null 让前端 t.issues.length 崩溃。
	keep := []model.Issue{}
	for _, i := range IssueList(*rec) {
		if i.Code != code {
			keep = append(keep, i)
		}
	}
	SetIssues(rec, keep)
}

func AddIssue(rec *model.Track, code, level, detail, fix string, extra model.NoteParams) {
	if rec == nil {
		return
	}
	DropIssue(rec, code)
	nested := map[string]any{}
	for k, v := range extra {
		nested[k] = v
	}
	label := issueLabels[code]
	if label == "" {
		label = code
	}
	SetIssues(rec, append(IssueList(*rec), model.Issue{
		Code: code, Level: level, Detail: detail, Fix: fix,
		Extra: map[string]any{"label": label, "extra": nested},
	}))
	RecomputeStatus(rec)
}

// 以下 raw 辅助只服务扫描内部尚未类型化的构建/持久化管线；
// 对外与业务调用统一使用上面的 model.Track / model.Issue 接口。
func issueListRaw(rec map[string]any) []map[string]any {
	if v, ok := rec["issues"].([]interface{}); ok {
		out := make([]map[string]any, 0, len(v))
		for _, x := range v {
			if m, ok := x.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	if v, ok := rec["issues"].([]map[string]any); ok {
		return v
	}
	return []map[string]any{}
}

func setIssuesRaw(rec map[string]any, issues []map[string]any) {
	if issues == nil {
		issues = []map[string]any{}
	}
	rec["issues"] = issues
}

func issueExtraRaw(i map[string]any) map[string]any {
	if m, ok := i["extra"].(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

func recomputeStatusRaw(rec map[string]any) map[string]any {
	renameOn := renameAudioOn()
	vis := 0
	hasHigh := false
	for _, i := range issueListRaw(rec) {
		code := core.Str(i["code"])
		extra := issueExtraRaw(i)
		if b, _ := extra["hidden"].(bool); b {
			continue
		}
		if code == "instrumental" {
			continue
		}
		if core.Str(i["level"]) == "info" {
			continue
		}
		if b, _ := extra["rename_only"].(bool); b && !renameOn {
			continue
		}
		vis++
		if core.Str(i["level"]) == "high" {
			hasHigh = true
		}
	}
	rec["issue_count"] = vis
	switch {
	case hasHigh:
		rec["status"] = "bad"
	case vis > 0:
		rec["status"] = "warn"
	default:
		rec["status"] = "ok"
	}
	return rec
}

func dropIssueRaw(rec map[string]any, code string) {
	keep := []map[string]any{}
	for _, i := range issueListRaw(rec) {
		if core.Str(i["code"]) != code {
			keep = append(keep, i)
		}
	}
	setIssuesRaw(rec, keep)
}

func addIssueRaw(rec map[string]any, code, level, detail, fix string, extra map[string]any) {
	dropIssueRaw(rec, code)
	if extra == nil {
		extra = map[string]any{}
	}
	label := issueLabels[code]
	if label == "" {
		label = code
	}
	setIssuesRaw(rec, append(issueListRaw(rec), map[string]any{
		"code": code, "label": label, "level": level, "detail": detail, "fix": fix, "extra": extra,
	}))
	recomputeStatusRaw(rec)
}

// ---------------- 逐曲检测 ----------------

package scan

import (
	"fmt"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

var (
	// coverOnce 确保封面缓存目录只创建一次
	coverOnce sync.Once
	// coverExists 内存缓存已落盘的封面 md5，避免每首都 os.Stat
	coverExists sync.Map // map[string]struct{}
)

// embeddedCoverPath 只算路径、不写盘。内容寻址：同一张图全库共用一份文件，
// 换封面自然换哈希，不会再命中旧图。
func embeddedCoverPath(data []byte) string {
	return media.CoverStorePath(media.CoverHash(data))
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
	_ = audioPath // 内容寻址后与音频路径无关：同一张图跨曲目/跨专辑共用
	if len(data) == 0 || len(data) > media.CoverEmbedMax {
		return "", nil
	}
	p := embeddedCoverPath(data)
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
		// 缩略失败（畸形图、解码器不认识）时原样落盘（已受 CoverEmbedMax 限制），
		// ServeCoverHash 仍能发出原图，至少不会白板。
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

// FlushEmbeddedCovers 落盘 InspectTrack 单曲调用登记的全局暂存。
// 全库扫描走 ScanResult.FlushEmbeddedCovers，使用本次扫描独立的暂存与 pin。
func FlushEmbeddedCovers() (failed int, failedPaths map[string]bool) {
	return flushEmbeddedCoverWork(&EmbeddedCoverWork, nil)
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
		store.Logf("WARN", "Failed to save cover ("+path+"): "+store.DescribeFSAccessError(err, filepath.Dir(path), true))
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
			store.DescribeFSAccessError(err, filepath.Dir(path), true))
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
				store.Logf("WARN", "Failed to save cover ("+path+"): "+store.DescribeFSAccessError(err, filepath.Dir(path), true))
			}
		}
		return true
	})
	return failed, failedPaths
}

// DropFailedEmbeddedCovers 清掉落盘失败曲目的封面字段：曲库不能指向
// 不存在的缓存文件，否则封面接口必然 404，GC 还会把它当成有效引用。
// 返回被清空的曲目数。
func DropFailedEmbeddedCovers(tracks []Obj, failedPaths map[string]bool) int {
	if len(failedPaths) == 0 {
		return 0
	}
	dropped := 0
	for _, t := range tracks {
		p := core.Str(t["cover_embedded_path"])
		if p == "" || !failedPaths[p] {
			continue
		}
		delete(t, "cover_embedded_path")
		delete(t, "cover_hash")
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

func IssueList(rec Obj) []Obj {
	if v, ok := rec["issues"].([]interface{}); ok {
		out := make([]Obj, 0, len(v))
		for _, x := range v {
			if m, ok := x.(Obj); ok {
				out = append(out, m)
			}
		}
		return out
	}
	if v, ok := rec["issues"].([]Obj); ok {
		return v
	}
	return []Obj{}
}

func SetIssues(rec Obj, issues []Obj) {
	// nil slice 序列化成 JSON null，前端直接 t.issues.length 会崩。
	// 统一在这里归一成空数组，所有调用点都受益（含已标记/去重后清空的情况）。
	if issues == nil {
		issues = []Obj{}
	}
	rec["issues"] = issues
}

func GetExtra(i Obj) Obj {
	if m, ok := i["extra"].(Obj); ok {
		return m
	}
	return Obj{}
}

func RecomputeStatus(rec Obj) Obj {
	renameOn := renameAudioOn()
	vis := 0
	hasHigh := false
	for _, i := range IssueList(rec) {
		code := core.Str(i["code"])
		extra := GetExtra(i)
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
	cfg := store.LoadConfig()
	v, _ := cfg["rename_audio_with_lrc"].(bool)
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

func DropIssue(rec Obj, code string) {
	// 同 dropLyricIssues：nil slice 会序列化成 null 让前端 t.issues.length 崩溃。
	keep := []Obj{}
	for _, i := range IssueList(rec) {
		if core.Str(i["code"]) != code {
			keep = append(keep, i)
		}
	}
	SetIssues(rec, keep)
}

func AddIssue(rec Obj, code, level, detail, fix string, extra Obj) {
	DropIssue(rec, code)
	if extra == nil {
		extra = Obj{}
	}
	label := issueLabels[code]
	if label == "" {
		label = code
	}
	SetIssues(rec, append(IssueList(rec), Obj{
		"code": code, "label": label, "level": level, "detail": detail, "fix": fix, "extra": extra,
	}))
	RecomputeStatus(rec)
}

// ---------------- 逐曲检测 ----------------

func lyricSig(entries []Entry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, fmt.Sprintf("%.1f|%s", math.Round(e.Start*10)/10, core.NormLine(e.Text)))
	}
	return out
}

func lyricDiff(entries []Entry, inlineText string) (int, int, int, bool) {
	other := core.ParseText(core.NormalizeText(inlineText))
	if len(other.Entries) == 0 {
		return 0, 0, 0, false
	}
	a := lyricSig(entries)
	b := lyricSig(other.Entries)
	sa, sb := map[string]bool{}, map[string]bool{}
	for _, x := range a {
		sa[x] = true
	}
	for _, x := range b {
		sb[x] = true
	}
	diff := 0
	for x := range sa {
		if !sb[x] {
			diff++
		}
	}
	for x := range sb {
		if !sa[x] {
			diff++
		}
	}
	limit := int(0.03 * float64(core.MaxInt(len(a), len(b))))
	if limit < 1 {
		limit = 1
	}
	if diff <= limit {
		return len(b), len(a), diff, false
	}
	return len(b), len(a), diff, true
}

func InspectTrack(path, lrcPath string, cfg Obj) Obj {
	return inspectTrackWithCovers(path, lrcPath, cfg, nil)
}

// audioReadErrorKey 是 InspectTrack 的内部状态，不写曲库。RecheckTrack 需要知道
// 「这条记录是读音频失败后的兜底记录」才能避免把旧封面当成主动删除。
const audioReadErrorKey = "_audio_read_error"

// AudioReadFailed 判断本次 InspectTrack 是否读音频失败。
func AudioReadFailed(rec Obj) bool {
	if rec == nil {
		return false
	}
	_, ok := rec[audioReadErrorKey]
	return ok
}

// ClearAudioReadError 清掉内部标记，避免它被写进曲库或参与三方合并。
func ClearAudioReadError(rec Obj) {
	delete(rec, audioReadErrorKey)
}

func inspectTrackWithCovers(path, lrcPath string, cfg Obj, covers *embeddedCoverSession) Obj {
	biMode := core.NormalizeBiMode(core.Str(cfg["bi"]))
	audio, err := media.ReadAudio(path)
	if err != nil {
		// 仍然生成记录，避免整个库里少一首
		audio = &media.AudioInfo{Path: path, Format: strings.TrimPrefix(fileExt(path), ".")}
	}
	title := strings.TrimSpace(audio.Title)
	artist := strings.TrimSpace(audio.Artist)
	album := strings.TrimSpace(audio.Album)
	// 保存音频标签原值：补 LRC 抬头和抬头一致性检测只认元数据，
	// 不能用下面按文件名/目录兜底后的显示值（title/artist/album）。
	tagTitle, tagArtist, tagAlbum := title, artist, album
	tagTrack := normTrackNo(audio.Track)
	dirArtist, dirAlbum, dirDisc, dirAlbumRaw, discDir := ParseArtistDir(path)
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	albumTagBase, albumTagDisc := splitDisc(album)
	disc := dirDisc
	if disc == 0 {
		disc = albumTagDisc
	}
	trackNo := ""
	m := trackNoRe.FindString(stem)
	if m == "" {
		m = trackNoHeadRe.FindString(stem)
	}
	if m != "" {
		trackNo = normTrackNo(m)
	}
	if title == "" {
		title = titleFromStem(stem, artist, dirArtist)
	}
	if artist == "" {
		artist = dirArtist
	}
	if album == "" {
		album = dirAlbum
	}
	// 专辑显示名：标签优先，目录只做兜底。裸目录名不再直接当专辑名，
	// 避免平铺目录（如 /音乐/2）被显示成一张叫「2」的专辑。
	albumDisplay := AlbumDisplayName(albumTagBase, dirAlbum)
	albumRoot := filepath.Dir(path)
	if discDir != "" {
		albumRoot = filepath.Dir(filepath.Dir(path))
	}
	inlineKey, inlineText := "", ""
	for _, l := range audio.Lyrics {
		if inlineKey == "" {
			inlineKey = l.Key
			inlineText = l.Text
		}
	}
	tagSource := audio.Format
	// FLAC/MP3/M4A/WAV/APE 可完整写回；DSF 走完整 ID3；DFF 仅支持标题/歌手。
	tagWritable := tagSource == "flac" || tagSource == "mp3" ||
		tagSource == "m4a" || tagSource == "m4b" || tagSource == "mp4" ||
		tagSource == "wav" || tagSource == "ape" ||
		tagSource == "dsf" || tagSource == "dff"
	var coverPath string
	if covers != nil {
		coverPath, _ = covers.pick(path, audio.Cover)
	} else {
		var coverBytes []byte
		coverPath, coverBytes = PickEmbeddedCover(path, audio.Cover)
		if coverPath != "" && len(coverBytes) > 0 {
			// 单曲调用沿用全局暂存；全库扫描由独立 session 管理，避免跨扫描残留。
			EmbeddedCoverWork.Store(coverPath, coverBytes)
		}
	}
	coverHash := ""
	if coverPath != "" {
		coverHash = strings.TrimSuffix(filepath.Base(coverPath), ".jpg")
	}
	rec := Obj{
		"id":                  TrackID(path),
		"path":                path,
		"name":                filepath.Base(path),
		"title":               title,
		"artist":              artist,
		"album":               album,
		"tag_title":           tagTitle,
		"tag_artist":          tagArtist,
		"tag_album":           tagAlbum,
		"tag_track":           tagTrack,
		"album_display":       albumDisplay,
		"disc":                disc,
		"disc_dir":            discDir,
		"track_no":            trackNo,
		"duration":            math.Round(audio.Duration*100) / 100,
		"dir_artist":          dirArtist,
		"dir_album":           dirAlbum,
		"album_dir":           albumRoot,
		"artist_id":           "",
		"album_id":            "",
		"tag_source":          tagSource,
		"tag_writable":        tagWritable,
		"cover_embedded_path": coverPath,
		"cover_hash":          coverHash,
		"lrc_path":            lrcPath,
		"lrc_name":            core.LrcNameOf(lrcPath),
		"inline_key":          inlineKey,
		"lrc_encoding":        "",
		"lrc_lines":           0,
		"issues":              []interface{}{},
		"status":              "ok",
		"fixed_actions":       []interface{}{},
		"mtime":               audio.MTime,
	}
	if err != nil {
		// 只作单曲复检的内部信号：读音频失败时封面字段是空的，不能据此判断
		// 用户真的删掉了内嵌封面。全库扫描会在写库前清掉这个字段。
		rec[audioReadErrorKey] = err.Error()
	}
	if st, err := os.Stat(path); err == nil {
		rec["mtime"] = st.ModTime().Unix()
	}
	issues := []Obj{}
	push := func(code, level, detail, fix string, extra Obj) {
		label := issueLabels[code]
		if label == "" {
			label = code
		}
		issues = append(issues, Obj{"code": code, "label": label, "level": level,
			"detail": detail, "fix": fix, "extra": extra})
	}
	writeInst, _ := cfg["write_instrumental_lrc"].(bool)
	rawArtist := artist
	if rawArtist == "" {
		if dirArtist != "" && !LooksLikeAlbumFolder(dirArtist) {
			rawArtist = dirArtist
		}
	}
	inst, instHit := isInstrumentalName(title, filepath.Base(path), rawArtist)
	rec["instrumental"] = inst
	by := ""
	if inst {
		by = "名目标注"
		if instHit != "" {
			by += "：" + instHit
		}
	}
	rec["instrumental_by"] = by
	if inst && lrcPath == "" && writeInst {
		// 占位歌词必须跟音频同名：用标签标题会撞到同目录里同名的其它 .lrc，
		// 甚至把“纯音乐”挂到别的曲目的歌词上。
		name := stem
		if name == "" {
			name = title
		}
		target := filepath.Join(filepath.Dir(path), core.SafeFilename(name)+".lrc")
		unlock := store.LockPath(target)
		if _, err := os.Stat(target); os.IsNotExist(err) {
			text := fmt.Sprintf(InstrumentalLrc, name, artist, albumDisplay)
			// 走写入事务：写临时文件 → 顶替 → 读回逐字节比对，失败自动删掉半成品。
			// 以前这里是“硬链接直写 + 失败静默”，在 exFAT/SMB 这类不支持硬链接的盘上
			// 会永远建不出占位歌词且不留任何痕迹。
			if werr := writePlaceholderLrc(target, text); werr == nil {
				rec["lrc_path"] = target
				rec["lrc_name"] = core.LrcNameOf(target)
				lrcPath = target
				Logf("INFO", "Instrumental: writing placeholder lyrics: "+target)
			} else {
				Logf("WARN", "Failed to write placeholder lyrics for instrumental: "+target+"："+werr.Error())
				rec["lrc_write_error"] = werr.Error()
			}
		}
		unlock()
	}
	if inst {
		push("instrumental", "low", fmt.Sprintf("纯音乐（%s），无需歌词", core.OrDefault(by, "名目标注")), "", Obj{"instrumental": true})
	}
	if lrcPath == "" && !inst && inlineKey == "" {
		push("lyric_missing", "high", "未找到同名 .lrc 歌词文件", "download_lyric", nil)
	} else if lrcPath == "" && !inst && inlineKey != "" {
		push("inline_only", "info",
			fmt.Sprintf("音频内嵌有歌词（%s），但没有同名 .lrc（仅提醒，可导出一份 .lrc）", inlineKey),
			"export_inline_lyrics", Obj{"inline_key": inlineKey})
		issues[len(issues)-1]["manual"] = true
	}
	if lrcPath != "" {
		if raw, err := os.ReadFile(lrcPath); err == nil { // #nosec G304 -- lrcPath 由已入库音频路径推导，且仅用于读取歌词
			info := core.DetectEncoding(raw)
			text := info.Text
			rec["lrc_encoding"] = info.Encoding
			parsed := core.ParseText(text)
			rec["lrc_lines"] = len(parsed.Entries)
			// 判重（DuplicateLyrics）用的指纹在这里顺手算掉：扫描本来就要读
			// 歌词正文，存进记录后判重不必再逐首 os.ReadFile 一遍，
			// 增量扫描「不读全部歌词」的优化才不会被判重抵消。
			rec["lrc_fp"] = lyricFingerprint(text)
			if inlineText != "" && len(parsed.Entries) > 0 {
				if a, b, diff, mismatch := lyricDiff(parsed.Entries, inlineText); mismatch {
					push("inline_mismatch", "info",
						fmt.Sprintf("内嵌歌词与外挂 .lrc 不一致（内嵌 %d 行 / 外挂 %d 行，差异约 %d 行，仅提醒）", a, b, diff),
						"write_inline_lyrics", Obj{"inline_key": inlineKey})
					issues[len(issues)-1]["manual"] = true
				}
			}
			if info.NeedsConvert {
				push("encoding_bad", "high", fmt.Sprintf("编码为 %s：%s", info.Encoding, info.Note),
					"convert_encoding", Obj{"encoding": info.Encoding})
			}
			if !parsed.HasTimeline {
				push("no_timeline", "high", "歌词没有时间轴，无法滚动同步", "download_lyric",
					Obj{"fallback_fix": "report"})
			}
			// 不再生成 timeline_invalid（「时间轴异常」）提醒：该判定把长尾奏/纯音乐
			// 结尾的正常留白误报成错位，却放过真正整体错位的场景，方向偏且价值低。
			// 保留 CheckTimeline / repair_timeline 等代码以兼容历史库里已存的同类提醒。
			if mp := core.MetaMismatch(parsed, tagTitle, tagArtist, tagAlbum); len(mp) > 0 {
				push("tag_mismatch", "low", strings.Join(mp, "；"), "fix_lrc_meta", nil)
			}
			ti := strings.TrimSpace(parsed.Meta["ti"])
			kTitle := ""
			if tagTitle != "" {
				kTitle = core.NormKey(tagTitle)
			}
			if kTitle != "" && !core.PlaceholderTiRe.MatchString(kTitle) {
				if ti == "" {
					push("lrc_no_title", "low", "歌词抬头没有歌名（[ti:] 缺失或为占位值）", "fix_lrc_meta",
						Obj{"target_title": tagTitle})
				} else {
					kTi := core.NormKey(ti)
					if core.PlaceholderTiRe.MatchString(kTi) && kTi != kTitle {
						push("lrc_no_title", "low", fmt.Sprintf("歌词抬头是曲号占位「%s」，不是歌名", ti),
							"fix_lrc_meta", Obj{"target_title": tagTitle})
					}
				}
			}
			var missMeta []string
			if strings.TrimSpace(tagArtist) != "" && strings.TrimSpace(parsed.Meta["ar"]) == "" {
				missMeta = append(missMeta, "歌手 [ar:]")
			}
			if strings.TrimSpace(tagAlbum) != "" && strings.TrimSpace(parsed.Meta["al"]) == "" {
				missMeta = append(missMeta, "专辑 [al:]")
			}
			if len(missMeta) > 0 {
				push("lrc_meta_missing", "low", "歌词抬头缺少"+strings.Join(missMeta, "、"),
					"fix_lrc_meta", nil)
			}
			if len(parsed.Entries) > 0 {
				bp := core.BilingualProblems(parsed.Entries, core.BilingualGap)
				if biMode == "merge" {
					// 用户选择“合并”时，中英写在同一行就是目标形态，不再报未统一。
					var keep []pair
					for _, p := range bp {
						if p.Kind != "inline" {
							keep = append(keep, p)
						}
					}
					bp = keep
				}
				dups := core.DuplicateLines(parsed.Entries, core.DupTsTol)
				if len(bp) > 0 {
					inlines, gaps, orders := 0, 0, 0
					for _, p := range bp {
						switch p.Kind {
						case "inline":
							inlines++
						case "gap":
							gaps++
						case "order":
							orders++
						}
					}
					var bits []string
					if inlines > 0 {
						bits = append(bits, fmt.Sprintf("%d 处中英写在同一行", inlines))
					}
					if gaps > 0 {
						bits = append(bits, fmt.Sprintf("%d 处中英两句各占一条时间轴", gaps))
					}
					if orders > 0 {
						bits = append(bits, fmt.Sprintf("%d 处中文在上（应为英文在上）", orders))
					}
					push("bilingual_unmerged", "low", "中英双语未统一："+strings.Join(bits, "；"),
						"merge_bilingual", Obj{"pairs": len(bp), "dups": len(dups)})
				}
				if len(dups) > 0 {
					push("lyric_duplicated", "low",
						fmt.Sprintf("%d 处歌词重复（同一时间轴出现相同内容）", len(dups)),
						"merge_bilingual", Obj{"dups": len(dups)})
				}
			}
			if n, samples := core.CountTraditional(text); n >= 5 {
				push("traditional_text", "low",
					fmt.Sprintf("歌词正文有 %d 个繁体字（如 %s）", n, strings.Join(samples, "、")),
					"to_simplified", Obj{"count": n})
			}
		} else {
			push("encoding_bad", "high", "歌词读取失败："+err.Error(), "report", nil)
		}
	}
	audioStem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if lrcPath != "" {
		lrcName := filepath.Base(lrcPath)
		lrcStem := strings.TrimSuffix(lrcName, filepath.Ext(lrcName))
		if !strings.EqualFold(lrcStem, audioStem) {
			target := audioStem + ".lrc"
			fix := "rename_lrc"
			extra := Obj{"expected_name": target}
			detail := fmt.Sprintf("歌词文件名「%s」与音频「%s」不一致", filepath.Base(lrcPath), filepath.Base(path))
			targetPath := filepath.Join(filepath.Dir(lrcPath), target)
			if _, err := os.Stat(targetPath); err == nil && !core.AbsEqual(targetPath, lrcPath) {
				fix = "adopt_named_lrc"
				extra = Obj{"target_lrc": targetPath}
				detail = fmt.Sprintf("歌词文件名「%s」与音频「%s」不一致；同目录已有同名歌词「%s」，可直接改用",
					filepath.Base(lrcPath), filepath.Base(path), target)
			}
			push("filename_mismatch", "low", detail, fix, extra)
		}
	}
	// 音频文件名与标题标签的差异不再单独提示；文件名只保留
	// 「歌词主文件名与音频主文件名」这一条确定性检查。
	// 只有当「文件夹名确实像一个歌手目录」且和标签歌手明显不同时才提醒。
	// 目录层级错位（文件夹其实是专辑名/歌名/曲号前缀）时不报，避免误点把歌手标签改坏。
	// 不再生成「文件夹名 vs 音频标签」的 tag_mismatch 纯提醒（歌手/专辑两个维度）。
	// 命名习惯（中英文别名、群星合辑等）差异导致该类提醒价值低且无法自动修复。
	// LRC 抬头 vs 标签不符（core.MetaMismatch，low 级、可修复）仍然保留。
	dirArtistOK := dirArtist != "" && !LooksLikeAlbumFolder(dirArtist)
	rawArtist = strings.TrimSpace(artist)
	if rawArtist == "" && dirArtistOK {
		rawArtist = strings.TrimSpace(dirArtist)
	}
	pa := parseArtist(rawArtist)
	rec["artist_raw"] = rawArtist
	rec["artist_main"] = pa.Main
	rec["artist_feat"] = pa.Feat
	rec["artist_kind"] = pa.Kind
	rec["artist_id"] = shortHash(ArtistNormKey(pa.Main))
	rec["album_id"] = shortHash(ArtistNormKey(pa.Main) + "|" + groupKey(albumDisplay))
	rec["album_artist"] = pa.Main
	rec["album_artist_tag"] = strings.TrimSpace(audio.AlbumArtist)
	rec["album_name"] = albumDisplay
	rec["dir_album_raw"] = dirAlbumRaw
	SetIssues(rec, issues)
	RecomputeStatus(rec)
	return rec
}

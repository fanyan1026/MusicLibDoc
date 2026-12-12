package scan

// 曲库视图：歌手 → 专辑 → 曲目。字段名与前端 app.js 完全对齐。

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// readAudioTitleForView 供曲库视图按需读取文件真实 TITLE 标签；可替换便于测试。
// titleViewCache 缓存「按需读音频真实 TITLE」的结果（命中与空结果都缓存），
// 键是 path + mtime。老库里 title 被写成歌手名时，每次重建视图都会命中这段
// 纠错逻辑；以前每命中一首就整文件读一次音频，几千首能把首屏从毫秒拖到几十秒。
var titleViewCache sync.Map

var readAudioTitleForView = func(path string) string {
	if path == "" {
		return ""
	}
	key := path
	if st, err := os.Stat(path); err == nil {
		key = path + "\x00" + strconv.FormatInt(st.ModTime().UnixNano(), 10)
	} else {
		return ""
	}
	if v, ok := titleViewCache.Load(key); ok {
		return v.(string)
	}
	title := ""
	if info, err := media.ReadAudio(path); err == nil && info != nil {
		title = core.Str(info.Title)
	}
	titleViewCache.Store(key, title)
	return title
}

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

type albumLoc struct {
	dir    string
	single bool
}

var (
	albumLocMu  sync.Mutex
	albumLocIdx map[string]albumLoc
	albumLocVer uint64
)

type coverCacheEntry struct {
	path   string
	dirMod int64
}

var (
	coverMu    sync.Mutex
	coverCache = map[string]coverCacheEntry{}
	// coverNoEmbedded 记录「这个文件确实没有内嵌封面」，避免没有封面的专辑
	// 每次刷新页面都重新读一遍音频。键带 mtime，文件变了会再试。
	coverNoEmbedded sync.Map
	// coverReadFailed 记录「读音频失败」的短 TTL：临时权限/IO 错误不能永久
	// 当成没有封面，但也不能每次视图构建都重新解析整首音频。60 秒后自动重试。
	coverReadFailed sync.Map
)

const coverReadFailedTTL = 60 * time.Second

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
	mod := coverDirMod(dir)
	coverMu.Lock()
	defer coverMu.Unlock()
	v, ok := coverCache[coverKey(dir, top)]
	if !ok || v.dirMod != mod {
		return "", false
	}
	return v.path, true
}

func CoverStore(dir, path string, top bool) {
	coverMu.Lock()
	key := coverKey(dir, top)
	if path == "" {
		// 不缓存“没有封面”。目录里随后补了 cover.jpg 时，mtime 可能还在同一时间粒度内，
		// 缓存空结果会让新图片一直识别不到。
		delete(coverCache, key)
	} else {
		coverCache[key] = coverCacheEntry{path: path, dirMod: coverDirMod(dir)}
	}
	coverMu.Unlock()
}

func CoverClear() {
	coverMu.Lock()
	coverCache = map[string]coverCacheEntry{}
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

// findCoverInPick 在当前目录选出优先级最高的图片；top 为 true 时才允许“任意图片”兜底。
// 返回空表示当前目录没有合适图片。
func findCoverInPick(albumDir string, top bool) string {
	entries, err := os.ReadDir(albumDir)
	if err != nil {
		return ""
	}
	type cand struct {
		path string
		rank int
		name string
	}
	var cands []cand
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := strings.ToLower(e.Name())
		if strings.HasPrefix(name, ".") {
			continue
		}
		ext := strings.ToLower(filepath.Ext(name))
		if !coverExts[ext] {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > media.CoverMaxSourceBytes {
			continue
		}
		rank := 2
		for _, n := range coverNames {
			if name == n {
				rank = 0
				break
			}
		}
		if rank != 0 && hasAnyWord(name, coverHints) {
			rank = 1
		}
		if hasAnyWord(name, coverLowPriority) {
			rank = 3
		}
		if rank == 2 && !top {
			continue
		}
		cands = append(cands, cand{path: filepath.Join(albumDir, e.Name()), rank: rank, name: name})
	}
	if len(cands) == 0 {
		return ""
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].rank != cands[j].rank {
			return cands[i].rank < cands[j].rank
		}
		return cands[i].name < cands[j].name
	})
	return cands[0].path
}

func findCoverDepth(albumDir string, depth int, top bool) string {
	if albumDir == "" || depth > 3 {
		return ""
	}
	if p := findCoverInPick(albumDir, top); p != "" {
		return p
	}
	entries, err := os.ReadDir(albumDir)
	if err != nil {
		return ""
	}
	var dirs []string
	for _, e := range entries {
		// 只往常见的碟/扫描/封面子目录里找，避免把整棵音乐库当成一张专辑来扫。
		if e.IsDir() {
			n := strings.ToLower(e.Name())
			if hasAnyWord(n, []string{"cd", "disc", "disk", "scan", "cover", "art", "图片", "封面"}) {
				dirs = append(dirs, e.Name())
			}
		}
	}
	sort.Strings(dirs)
	for _, d := range dirs {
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

func visibleIssues(t Obj) []Obj {
	renameOn := renameAudioOn()
	var out []Obj
	for _, i := range IssueList(t) {
		extra := GetExtra(i)
		if b, _ := extra["hidden"].(bool); b {
			continue
		}
		if b, _ := extra["rename_only"].(bool); b && !renameOn {
			continue
		}
		if core.Str(i["label"]) == "" {
			// 复制一份再补 label：库里这条 issue 可能正被别的请求读，原地改会撞 map 并发
			cp := core.CopyObj(i)
			cp["label"] = issueLabels[core.Str(i["code"])]
			out = append(out, cp)
			continue
		}
		out = append(out, i)
	}
	return out
}

func albumStats(tracks []Obj) Obj {
	stat := Obj{"tracks": len(tracks), "ok": 0, "bad": 0, "warn": 0, "missing": 0, "no_timeline": 0,
		"encoding": 0, "timeline": 0, "filename": 0, "tag": 0, "issues": 0, "instrumental": 0,
		"verified": 0, "verify_bad": 0, "info": 0}
	inc := func(k string) {
		v, _ := stat[k].(int)
		stat[k] = v + 1
	}
	for _, t := range tracks {
		switch core.Str(t["status"]) {
		case "ok":
			inc("ok")
		case "bad":
			inc("bad")
		case "warn":
			inc("warn")
		}
		if b, _ := t["instrumental"].(bool); b {
			inc("instrumental")
		}
		if v, ok := t["verify"].(Obj); ok && core.Str(v["status"]) != "" {
			inc("verified")
			st := core.Str(v["status"])
			if st == "wrong" || st == "warn" {
				inc("verify_bad")
			}
		}
		vis := visibleIssues(t)
		for range vis {
			inc("issues")
		}
		hasInfo := false
		for _, i := range vis {
			if core.Str(i["level"]) == "info" {
				hasInfo = true
			}
			switch core.Str(i["code"]) {
			case "lyric_missing":
				inc("missing")
			case "no_timeline":
				inc("no_timeline")
			case "encoding_bad":
				inc("encoding")
			case "timeline_invalid":
				inc("timeline")
			case "filename_mismatch":
				inc("filename")
			case "tag_mismatch":
				inc("tag")
			}
		}
		if hasInfo {
			inc("info")
		}
	}
	return stat
}

// CoverURL 返回专辑封面 URL。先搜目录独立文件，目录没有时兜底从音频文件内嵌封面读取。
func CoverURL(albumID, dir string, top bool, tracks []Obj) string {
	return coverURL(albumID, dir, top, tracks, nil)
}

func coverURL(albumID, dir string, top bool, tracks []Obj, refs *legacyCoverRefBatch) string {
	cover := FindCover(dir, top)
	if cover == "" {
		cover = coverFromEmbedded(tracks, refs)
	}
	if cover == "" {
		if len(tracks) == 0 {
			return ""
		}
		// 老库里可能因为旧版缩略图逻辑丢过内嵌封面路径。这里仍给出封面地址，
		// 由 /api/cover 按需从音频里读取内嵌图；没有图的专辑会 404，前端回退占位符。
		return "/api/cover?album=" + albumID + "&v=0"
	}
	mt := "0"
	if h := CoverHashOfPath(cover); h != "" {
		// 内容寻址封面：用内容哈希做版本号，换封面后 URL 必然变化，
		// 不会被浏览器按 immutable 长缓存锁在旧图上。
		mt = h
	} else if st, err := os.Stat(cover); err == nil {
		// 纳秒级版本号：同一秒内替换封面时浏览器不会继续拿旧的缓存图。
		mt = strconv.FormatInt(st.ModTime().UnixNano(), 10)
	}
	return "/api/cover?album=" + albumID + "&v=" + mt
}

// CoverFromEmbedded 从专辑曲目中取第一首有内嵌封面的 track，落地成缓存并返回路径。
// 单曲请求立即回写引用；buildLibrary 传入 batch，整份视图只批量写库一次。
func CoverFromEmbedded(tracks []Obj) string {
	return coverFromEmbedded(tracks, nil)
}

func coverFromEmbedded(tracks []Obj, refs *legacyCoverRefBatch) string {
	if len(tracks) == 0 {
		return ""
	}
	for _, t := range tracks {
		// 新格式：cover_embedded_path = 落地文件路径（string）
		if p := core.Str(t["cover_embedded_path"]); p != "" {
			if st, err := os.Stat(p); err == nil && st.Size() > 0 {
				return p
			}
		}
		// 兼容旧库：cover_embedded 是 []byte，json roundtrip 后变成 base64 string
		// 或 []interface{}。此时就地落地文件 + 回写路径。
		var data []byte
		switch v := t["cover_embedded"].(type) {
		case []byte:
			data = v
		case []interface{}:
			buf := make([]byte, 0, len(v))
			for _, x := range v {
				if n, ok := x.(float64); ok {
					buf = append(buf, byte(n))
				}
			}
			data = buf
		case string:
			// json.Unmarshal([]byte) → base64 string
			if b, err := base64.StdEncoding.DecodeString(v); err == nil {
				data = b
			}
		}
		if len(data) == 0 || len(data) > 200*1024 {
			// 旧库内存兜底仍用 200KB 上限：这里要把整张图读进内存，阈值不能
			// 直接按新扫描路径的 1MiB 改，否则旧库首屏可能一次解压上千张大图。
			continue
		}
		path := embeddedCoverPath(data)
		if st, err := os.Stat(path); err == nil && st.Size() > 0 {
			// 文件已存在也必须补写曲库引用：否则 GC 看不到这条引用，
			// 会反复把它当无引用删掉，下次视图又重建，形成无效写盘。
			if refs.save(t, path) {
				return path
			}
			continue
		}
		if err := media.WriteCoverFileAtomic(path, data); err == nil {
			if refs.save(t, path) {
				return path
			}
		}
	}
	return ""
}

// legacyCoverRefBatch 收集视图构建期间的旧库封面引用。每个文件从选中起
// 保持 pin，整份视图完成后一次 UpdateTracks，避免「专辑数 × 全库深拷贝」。
type legacyCoverRefBatch struct {
	refs map[string]string
	pins []func()
}

func newLegacyCoverRefBatch() *legacyCoverRefBatch {
	return &legacyCoverRefBatch{refs: map[string]string{}}
}

func (b *legacyCoverRefBatch) save(t Obj, path string) bool {
	if b == nil {
		return legacyCoverRef(t, path)
	}
	id := core.Str(t["id"])
	if id == "" {
		return false
	}
	if _, exists := b.refs[id]; exists {
		return true
	}
	unpin := media.PinCoverPath(path)
	if unpin == nil {
		return false
	}
	b.refs[id] = path
	b.pins = append(b.pins, unpin)
	return true
}

func (b *legacyCoverRefBatch) flush() {
	if b == nil || len(b.refs) == 0 {
		return
	}
	err := store.UpdateTracks(func(tracks Obj) {
		for id, path := range b.refs {
			rec, _ := tracks[id].(Obj)
			if rec == nil {
				continue
			}
			if !coverRefWritable(rec, path) {
				continue
			}
			next := core.CopyObj(rec)
			next["cover_embedded_path"] = path
			next["cover_hash"] = CoverHashOfPath(path)
			tracks[id] = next
		}
	})
	if err != nil {
		store.Logf("WARN", "Failed to write back old-library cover references in bulk: "+err.Error())
	}
}

// coverRefWritable 判断这条记录现在还能不能补写内嵌封面引用。视图构建到批量
// 写库之间用户可能刚手工换过封面：当前记录已经有别的路径/哈希时必须让用户
// 的选择优先，不能再把旧缓存路径覆盖回去。
func coverRefWritable(rec Obj, path string) bool {
	hash := CoverHashOfPath(path)
	if cur := core.Str(rec["cover_hash"]); cur != "" && cur != hash {
		return false
	}
	if cur := core.Str(rec["cover_embedded_path"]); cur != "" && cur != path {
		return false
	}
	return true
}

func (b *legacyCoverRefBatch) release() {
	if b == nil {
		return
	}
	for _, unpin := range b.pins {
		unpin()
	}
	b.pins = nil
}

// legacyCoverRef 单曲请求立即回写引用，并在写库完成前 pin 住文件。
func legacyCoverRef(t Obj, path string) bool {
	unpin := media.PinCoverPath(path)
	if unpin == nil {
		return false
	}
	defer unpin()
	id := core.Str(t["id"])
	if id == "" {
		return false
	}
	found := false
	err := store.UpdateTracks(func(tracks Obj) {
		if rec, ok := tracks[id].(Obj); ok {
			found = true
			// 用户在这期间手工改过封面时保留用户的选择，不回退成旧缓存路径。
			if !coverRefWritable(rec, path) {
				return
			}
			next := core.CopyObj(rec)
			next["cover_embedded_path"] = path
			next["cover_hash"] = CoverHashOfPath(path)
			tracks[id] = next
		}
	})
	return err == nil && found
}

// ensureEmbeddedCoverFromAudio 在曲库里没有内嵌封面路径时，直接从音频文件读一次。
// 老版本扫描遇到大封面会丢掉 cover_embedded_path，修好代码后不必全库重扫也能显示。
// embeddedCoverMemo 缓存「这个音频文件的内嵌封面落地路径」（空串表示没有），
// 键是 path + mtime。以前每次重建视图都重新读音频，靠回写 cover_embedded_path
// 才不用再读；旧库第一次访问时仍要读，这里保证同一文件只读一次。
var embeddedCoverMemo sync.Map

// ensureEmbeddedCoverFromAudio 在曲库里没有内嵌封面路径时，直接从音频文件读一次。
// 老版本扫描遇到大封面会丢掉 cover_embedded_path，修好代码后不必全库重扫也能显示。
// 只有「读音频成功且确实没有封面」才写负缓存：临时权限/IO 错误如果也被记成
// 「没有封面」，权限恢复后只要 mtime 没变就永远不会重试，封面一直不出现。
func ensureEmbeddedCoverFromAudio(t Obj) (cover string) {
	audioPath := core.Str(t["path"])
	if audioPath == "" {
		return ""
	}
	// statKey 默认用一个不依赖 mtime 的稳定键：父目录权限/ACL 导致 stat 失败时，
	// 仍然要能记「读音频失败」的 60 秒 TTL，否则整库不可读时每次视图构建都会重试。
	statKey := audioPath + "\x00stat"
	if st, err := os.Stat(audioPath); err == nil {
		statKey = audioPath + "\x00" + strconv.FormatInt(st.ModTime().UnixNano(), 10)
	}
	if v, ok := embeddedCoverMemo.Load(statKey); ok {
		memoPath := v.(string)
		if memoPath == "" {
			return ""
		}
		// memo 只证明上次落盘成功；GC 可能已把文件删掉。
		// 命中后仍确认一次，不存在就丢弃 memo 并重新读音频、重建缓存。
		if st, err := os.Stat(memoPath); err == nil && st.Size() > 0 {
			return memoPath
		}
		embeddedCoverMemo.Delete(statKey)
	}
	if _, done := coverNoEmbedded.Load(statKey); done {
		return ""
	}
	if v, ok := coverReadFailed.Load(statKey); ok {
		if time.Since(time.Unix(0, v.(int64))) < coverReadFailedTTL {
			return ""
		}
		coverReadFailed.Delete(statKey)
	}
	info, err := readAudioForCover(audioPath)
	if err != nil || info == nil {
		// 读取失败（权限/IO/临时占用）：不写「没有封面」负缓存，但记 60 秒 TTL，
		// 避免整库无权限时每次视图构建都重复解析音频。
		coverReadFailed.Store(statKey, time.Now().UnixNano())
		return ""
	}
	if len(info.Cover) == 0 {
		coverNoEmbedded.Store(statKey, struct{}{})
		return ""
	}
	coverPath, payload := PickEmbeddedCover(audioPath, info.Cover)
	if coverPath == "" {
		return ""
	}
	if len(payload) > 0 {
		if err := media.WriteCoverFileAtomic(coverPath, payload); err != nil {
			// 落盘失败同样不缓存：存储恢复后应能重新生成，而不是一直 404。
			return ""
		}
	}
	if st, err := os.Stat(coverPath); err != nil || st.Size() == 0 {
		return ""
	}
	id := core.Str(t["id"])
	if id == "" {
		// 没有 id 无法把路径写进曲库，返回它会被 GC 当成无引用缓存删掉。
		if statKey != "" {
			embeddedCoverMemo.Delete(statKey)
		}
		return ""
	}
	// 回写路径与内容哈希，后续请求/重建曲库不再重复读音频，GC 也能据此保留引用。
	// 回写完成前钉住文件：写库是异步的，force GC 可能在这个窗口把旧缓存删掉。
	unpin := media.PinCoverPath(coverPath)
	if unpin == nil {
		// 文件在写缓存与回写之间被删掉了（例如并发 GC）：本次不要返回失效路径。
		if statKey != "" {
			embeddedCoverMemo.Delete(statKey)
		}
		return ""
	}
	found := false
	err = store.UpdateTracks(func(tracks Obj) {
		if rec, ok := tracks[id].(Obj); ok {
			// 用户可能正在 /api/cover 换封面：当前引用与本次缓存路径不同就放弃
			// 回写，否则会把刚选的封面覆盖回旧内嵌图（和批量回写同一道防线）。
			if !coverRefWritable(rec, coverPath) {
				return
			}
			found = true
			next := core.CopyObj(rec)
			next["cover_embedded_path"] = coverPath
			next["cover_hash"] = CoverHashOfPath(coverPath)
			tracks[id] = next
		}
	})
	unpin()
	if err != nil || !found {
		// 曲库里找不到这条记录时不能把路径交出去：GC 看不到引用会删掉它。
		if statKey != "" {
			embeddedCoverMemo.Delete(statKey)
		}
		return ""
	}
	// memo 只能在曲库引用提交成功后发布，否则并发请求会拿到 GC 看不见
	// 引用的路径，文件被回收后形成 404。
	embeddedCoverMemo.Store(statKey, coverPath)
	return coverPath
}

// isSingleAlbum 与 buildLibrary 共用同一套单曲判定：除了原始 is_single 标记，
// 只有一首曲目且没有 album_artist_tag 时也按单曲处理。必须让封面定位
// （AlbumCoverLocator）和曲库视图构建走同一口径，否则缺标记的旧库单曲会被
// 当成合集，FindCover(top=true) 会把歌手照/截图当成封面。
func isSingleAlbum(first Obj, trackCount int) bool {
	if v, _ := first["is_single"].(bool); v {
		return true
	}
	return trackCount == 1 && strings.TrimSpace(core.Str(first["album_artist_tag"])) == ""
}

// AlbumCoverLocator 只从曲库 tracks 里取 album_id → {album_dir, single}，
// 不构建整份曲库视图。封面接口以前用 LibraryCache.Get()，缓存被 Reset 后
// 浏览器并发拉几十张封面会各触发一次全库视图构建。
func AlbumCoverLocator(albumID string) (dir string, single bool, ok bool) {
	if albumID == "" {
		return "", false, false
	}
	albumLocMu.Lock()
	defer albumLocMu.Unlock()
	ver := store.DataVersion()
	if albumLocIdx != nil && albumLocVer == ver {
		if v, has := albumLocIdx[albumID]; has {
			return v.dir, v.single, true
		}
		return "", false, false
	}
	idx := map[string]albumLoc{}
	// 先统计每首曲目的出现次数，并保留首个曲目：单曲兜底判定需要「这张专辑
	// 只有一首歌」，不能只看首个曲目的 is_single（buildLibrary 也是先有 ts
	// 全部再算 single）。重建也持同一把锁，避免缓存失效时并发全表扫描。
	//
	// 代表曲目必须固定：buildLibrary 的 ts[0] 来自按曲目键排序的 TrackList，
	// 而 map 遍历顺序每次随机；同一专辑内 is_single / album_artist_tag /
	// album_dir 不一致时，随机挑代表会让 single、dir 在两次重建之间翻转，
	// 封面接口就会时而放行文件夹里任意图（歌手照/碟面），时而只认内嵌图。
	// 这里取「曲目键最小」的那首，和视图口径完全一致。
	counts := map[string]int{}
	firsts := map[string]Obj{}
	firstKeys := map[string]string{}
	coverIndexDBRead(func(db Obj) {
		for key, raw := range store.DbTracks(db) {
			t, isObj := raw.(Obj)
			if !isObj {
				continue
			}
			aid := core.Str(t["album_id"])
			if aid == "" {
				continue
			}
			counts[aid]++
			if prev, has := firstKeys[aid]; has && prev < key {
				continue
			}
			firstKeys[aid] = key
			firsts[aid] = t
		}
	})
	for aid, first := range firsts {
		idx[aid] = albumLoc{
			dir:    core.Str(first["album_dir"]),
			single: isSingleAlbum(first, counts[aid]),
		}
	}
	// 版本在构建期间改变时，不把旧快照发布成新版本缓存。
	if store.DataVersion() == ver {
		albumLocIdx = idx
		albumLocVer = ver
	}
	if v, has := idx[albumID]; has {
		return v.dir, v.single, true
	}
	return "", false, false
}

// CoverEmbeddedForAlbumID 按 album_id 直接从曲库取内嵌封面，不依赖视图对象。
// 按曲目键排序后再收集：coverEmbeddedForTracks 取「第一首有封面」的曲目，
// map 遍历顺序随机会让同一专辑在不同重建之间换图。
func CoverEmbeddedForAlbumID(albumID string) string {
	if albumID == "" {
		return ""
	}
	var full []Obj
	store.DbRead(func(db Obj) {
		tracks := store.DbTracks(db)
		keys := make([]string, 0, len(tracks))
		for key := range tracks {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			t, isObj := tracks[key].(Obj)
			if !isObj || core.Str(t["album_id"]) != albumID {
				continue
			}
			full = append(full, t)
		}
	})
	return coverEmbeddedForTracks(full)
}

// CoverEmbeddedForAlbum 从 album view 对象（曲库视图缓存里的裁剪结果）出发，
// 用其中的 track ids 去完整 tracks 库里查 track → 取 cover_embedded → 落地兜底。
func CoverEmbeddedForAlbum(al Obj) string {
	// al["tracks"] 是 buildLibrary 里 L571 放的裁剪 view 对象，只有 id/name 等。
	views, ok := al["tracks"].([]interface{})
	if !ok || len(views) == 0 {
		return ""
	}
	ids := make([]string, 0, len(views))
	for _, v := range views {
		if o, ok := v.(Obj); ok {
			ids = append(ids, core.Str(o["id"]))
		}
	}
	if len(ids) == 0 {
		return ""
	}
	// 从完整 tracks 库按需取目标 track 的 cover_embedded。
	var fullTracks []Obj
	store.DbRead(func(db Obj) {
		for _, id := range ids {
			t := store.DbTracks(db)
			if raw, ok := t[id]; ok {
				if rec, ok := raw.(Obj); ok {
					fullTracks = append(fullTracks, rec)
				}
			}
		}
	})
	return coverEmbeddedForTracks(fullTracks)
}

// coverEmbeddedForTracks 先查库里的 cover_embedded_path，缺失时按需读音频；
// 回写由 ensureEmbeddedCoverFromAudio 自己完成（带 pin），这里不再重复写库。
func coverEmbeddedForTracks(fullTracks []Obj) string {
	if len(fullTracks) == 0 {
		return ""
	}
	if cover := CoverFromEmbedded(fullTracks); cover != "" {
		return cover
	}
	for _, t := range fullTracks {
		if cover := ensureEmbeddedCoverFromAudio(t); cover != "" {
			return cover
		}
	}
	return ""
}

type albumIdentityKey struct {
	dir        string
	source     string
	platformID string
}

// coalesceAlbumIDs 把「同一目录 + 同一个平台专辑 ID」的多个 album_id 归到一张卡。
//
// 自动匹配把曲目拆成两张卡的典型场景：同一路径下，部分曲目有 album 标签、
// 部分没有，扫描时 album_id 按「艺人 + 专辑显示名」算就分成两组；但用户已经
// 给两组选了同一个平台版本（meta.id 相同）。此时按标签再分组没有意义，
// 直接在这里合并视图，不改音频文件、不改 album_id 的扫描口径。
func coalesceAlbumIDs(albumOrder []string, byAlbum map[string][]Obj, albumMeta Obj) ([]string, map[string][]Obj, map[string][]string) {
	groups := map[albumIdentityKey][]string{}
	var order []albumIdentityKey
	for _, id := range albumOrder {
		ts := byAlbum[id]
		if len(ts) == 0 {
			continue
		}
		m, _ := albumMeta[id].(Obj)
		pid := strings.TrimSpace(core.Str(m["id"]))
		if pid == "" {
			continue
		}
		dir := strings.TrimSpace(core.Str(ts[0]["album_dir"]))
		if dir == "" {
			dir = filepath.Dir(core.Str(ts[0]["path"]))
		}
		if dir == "" {
			continue
		}
		// CD1/CD2 这类分盘目录是同一张实体专辑：匹配到同一个平台 ID 时
		// 应合成一张卡。把分盘目录归一到父目录，让同专辑的不同分盘落到同一 key；
		// 普通目录（两份拷贝）保持原样，不会被误合并。
		keyDir := dir
		if base := filepath.Base(dir); base != "" && LooksLikeAlbumFolder(base) {
			if _, disc := splitDisc(base); disc > 0 {
				keyDir = filepath.Dir(dir)
			}
		}
		k := albumIdentityKey{dir: keyDir, source: core.Str(m["source"]), platformID: pid}
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], id)
	}
	alias := map[string]string{}
	merged := map[string][]string{}
	for _, k := range order {
		ids := groups[k]
		if len(ids) < 2 {
			continue
		}
		canonical := ids[0]
		for _, id := range ids[1:] {
			if len(byAlbum[id]) > len(byAlbum[canonical]) ||
				(len(byAlbum[id]) == len(byAlbum[canonical]) && id < canonical) {
				canonical = id
			}
		}
		for _, id := range ids {
			if id == canonical {
				continue
			}
			alias[id] = canonical
			merged[canonical] = append(merged[canonical], id)
		}
	}
	if len(alias) == 0 {
		return albumOrder, byAlbum, nil
	}
	nextOrder := make([]string, 0, len(albumOrder))
	nextBy := make(map[string][]Obj, len(byAlbum))
	for _, id := range albumOrder {
		target := alias[id]
		if target == "" {
			target = id
		}
		if _, seen := nextBy[target]; !seen {
			nextOrder = append(nextOrder, target)
		}
		nextBy[target] = append(nextBy[target], byAlbum[id]...)
	}
	return nextOrder, nextBy, merged
}

func buildLibrary(tracks []Obj, orphans []string, albumMeta Obj) Obj {
	coverRefs := newLegacyCoverRefBatch()
	defer coverRefs.release()
	if albumMeta == nil {
		albumMeta = Obj{}
	}
	aliases := loadArtistAliasMap()
	artistsMap := Obj{}
	albumsMap := Obj{}
	byAlbum := map[string][]Obj{}
	albumOrder := []string{}
	for _, t := range tracks {
		aid := core.Str(t["album_id"])
		if aid == "" {
			continue
		}
		if _, ok := byAlbum[aid]; !ok {
			albumOrder = append(albumOrder, aid)
		}
		byAlbum[aid] = append(byAlbum[aid], t)
	}
	albumOrder, byAlbum, mergedIDs := coalesceAlbumIDs(albumOrder, byAlbum, albumMeta)
	for _, albumID := range albumOrder {
		ts := byAlbum[albumID]
		first := ts[0]
		aa := AlbumArtistOf(ts, aliases)
		// 正常标签直接用；只有标签被写成专辑目录名（如「2006 - Forever 新歌+精选
		// 2CD」「2019 - The Fame Monster」）才需要纠正，否则专辑目录会越级成顶级
		// 歌手节点，真实艺人（元数据里的 S.H.E）反而只出现在详情里。
		existing := strings.TrimSpace(core.Str(first["album_artist"]))
		name := ""
		badTag := existing != "" && looksLikeAlbumAsArtist(existing, core.Str(first["album_dir"]))
		if existing != "" && !badTag {
			name = canonicalArtistName(parseArtist(existing).Main, aliases)
		}
		if name == "" && badTag {
			// 已刮削的专辑优先用平台真实艺人；未匹配的从目录层级往上找歌手目录。
			if m, ok := albumMeta[albumID].(Obj); ok {
				if real := strings.TrimSpace(core.Str(m["artist"])); real != "" {
					name = canonicalArtistName(parseArtist(real).Main, aliases)
				}
			}
			if name == "" {
				if fromDir := inferArtistFromAlbumDir(core.Str(first["album_dir"])); fromDir != "" {
					name = canonicalArtistName(parseArtist(fromDir).Main, aliases)
				}
			}
		}
		if name == "" {
			name = aa.Main
		}
		kind := core.Str(first["album_artist_kind"])
		if kind == "" {
			kind = aa.Kind
		}
		artistID := shortHash(ArtistNormKey(name))
		if _, ok := artistsMap[artistID]; !ok {
			artistsMap[artistID] = Obj{"id": artistID, "name": name, "albums": []interface{}{}, "cover": ""}
		}
		var meta Obj
		if m, ok := albumMeta[albumID].(Obj); ok {
			meta = m
		} else {
			meta = Obj{}
		}
		dir := core.Str(first["album_dir"])
		artistName := name
		if core.Str(meta["artist"]) != "" {
			artistName = core.Str(meta["artist"])
		}
		single := isSingleAlbum(first, len(ts))
		alb := Obj{
			"id": albumID, "artist": artistName, "artist_id": artistID,
			"artist_kind": kind, "dir": dir, "tracks": []interface{}{},
			"single": single,
		}
		albumsMap[albumID] = alb
		a := artistsMap[artistID].(Obj)
		a["albums"] = append(a["albums"].([]interface{}), albumID)
	}
	for _, albumID := range albumOrder {
		ts := byAlbum[albumID]
		var meta Obj
		if m, ok := albumMeta[albumID].(Obj); ok {
			meta = m
		} else {
			meta = Obj{}
		}
		a := albumsMap[albumID].(Obj)
		dirName := core.Str(ts[0]["album_name"])
		if dirName == "" {
			dirName = core.Str(ts[0]["album"])
		}
		if dirName == "" {
			dirName = "未知专辑"
		}
		applied := false
		if b, _ := meta["manual"].(bool); b {
			applied = true
		}
		if st := core.Str(meta["state"]); st == "auto" || st == "auto_version" {
			applied = true
		}
		if core.Str(meta["name"]) != "" && meta["state"] == nil {
			// 只有名字没有平台映射不是「已匹配」：标签编辑拆分专辑时会把
			// 少数派卡的平台字段清掉、只留 name/artist，若仅凭 name 判定
			// applied，那张卡会显示「已自动匹配」却没有封面和 platform_id。
			// 必须同时有 id 或 source 才算真正匹配到平台。
			if b, _ := meta["ambiguous"].(bool); !b &&
				(core.Str(meta["id"]) != "" || core.Str(meta["source"]) != "") {
				applied = true
			}
		}
		name := dirName
		suggest := ""
		if applied && core.Str(meta["name"]) != "" {
			name = core.Str(meta["name"])
		} else if core.Str(meta["name"]) != "" {
			suggest = core.Str(meta["name"])
		}
		state := core.Str(meta["state"])
		if state == "" {
			if core.Str(meta["name"]) != "" && applied {
				state = "auto"
			} else if len(meta) == 0 {
				state = "none"
			} else {
				state = "review"
			}
		}
		a["name"] = name
		a["suggest"] = suggest
		a["state"] = state
		a["version_diff"] = core.NumOr(meta["version_diff"], 0)
		// 文件夹名只用于说明专辑来自哪个目录，不能带「未分类专辑（…）」这类
		// 扫描兜底标记——否则匹配成功后详情页仍显示「未分类专辑」，像没匹配上。
		a["dir_name"] = stripAlbumFallbackMarker(dirName)
		a["name_source"] = core.Str(meta["source"])
		a["platform_id"] = core.Str(meta["id"])
		a["merged_ids"] = core.ToAnySlice(mergedIDs[albumID])
		a["manual"] = meta["manual"] == true
		a["tag_locked"] = meta["tag_locked"] == true
		a["ambiguous"] = meta["ambiguous"] == true
		a["title_rate"] = core.NumOr(meta["title_rate"], 0)
		a["title_hits"] = core.NumOr(meta["title_hits"], 0)
		a["version_count"] = core.NumOr(meta["version_count"], 0)
		a["year"] = core.NumOr(meta["year"], 0)
		a["tracks_total"] = core.NumOr(meta["tracks_total"], 0)
		songs := 0
		if s, ok := meta["songs"].([]interface{}); ok {
			songs = len(s)
		}
		a["songs_total"] = songs
		a["meta_score"] = core.NumOr(meta["score"], 0)
		a["cover"] = ""
	}
	albums := make([]Obj, 0, len(albumsMap))
	for _, albumID := range albumOrder {
		a := albumsMap[albumID].(Obj)
		tr := append([]Obj{}, byAlbum[albumID]...)
		sort.SliceStable(tr, func(i, j int) bool {
			di, dj := core.NumOr(tr[i]["disc"], 0), core.NumOr(tr[j]["disc"], 0)
			if di != dj {
				return di < dj
			}
			ti, tj := core.Str(tr[i]["track_no"]), core.Str(tr[j]["track_no"])
			if ti != tj {
				return ti < tj
			}
			return core.Str(tr[i]["name"]) < core.Str(tr[j]["name"])
		})
		discs := map[float64]bool{}
		for _, x := range tr {
			if d := core.NumOr(x["disc"], 0); d != 0 {
				discs[d] = true
			}
		}
		a["discs"] = len(discs)
		views := make([]interface{}, 0, len(tr))
		for _, x := range tr {
			verify := Obj{"status": "", "sim": 0, "source": "", "at": 0}
			if v, ok := x["verify"].(Obj); ok {
				verify = Obj{"status": core.Str(v["status"]), "sim": core.NumOr(v["sim"], 0),
					"source": core.Str(v["source"]), "at": core.NumOr(v["at"], 0)}
			}
			compare := Obj{"verdict": "", "cov": 0, "detail": "", "at": 0}
			if v, ok := x["compare"].(Obj); ok {
				compare = Obj{"verdict": core.Str(v["verdict"]), "cov": core.NumOr(v["cov"], 0),
					"detail": core.Str(v["detail"]), "at": core.NumOr(v["at"], 0)}
			}
			instrumental, _ := x["instrumental"].(bool)
			title := core.Str(x["title"])
			// 老库 title 可能是旧版本写坏的（空、或误写成歌手名）。以音频文件的
			// 真实 TITLE 标签为准纠正，不依赖文件名格式；只在疑似出错时才读文件，
			// 避免整库几千首都做磁盘 IO。读不到标签才退回库值/文件名。
			if title == "" || SameAudioName(title, core.Str(x["artist"])) ||
				SameAudioName(title, core.Str(x["tag_artist"])) {
				if real := readAudioTitleForView(core.Str(x["path"])); real != "" {
					title = real
				}
			}
			if title == "" {
				title = core.Str(x["name"])
			}
			artistRaw := core.Str(x["artist_raw"])
			if artistRaw == "" {
				artistRaw = core.Str(x["artist"])
			}
			// 曲目行的「艺人」若也是被目录名兜底写坏的旧值（如
			// 「2006 - Forever 新歌+精选 2CD」），用这张专辑已纠正的真实歌手
			// 替换；正常标签（含客串艺人）一律不动。
			realArtist := core.Str(a["artist"])
			if artistRaw != "" && looksLikeAlbumAsArtist(artistRaw, core.Str(x["album_dir"])) && realArtist != "" {
				artistRaw = realArtist
			}
			var feat interface{} = x["artist_feat"]
			if feat == nil {
				feat = ""
			}
			issues := visibleIssues(x)
			issList := make([]interface{}, 0, len(issues))
			for _, i := range issues {
				issList = append(issList, i)
			}
			trackArtist := core.Str(x["artist"])
			if trackArtist != "" && looksLikeAlbumAsArtist(trackArtist, core.Str(x["album_dir"])) && realArtist != "" {
				trackArtist = realArtist
			}
			views = append(views, Obj{
				"id":               core.Str(x["id"]),
				"name":             core.Str(x["name"]),
				"title":            title,
				"artist":           trackArtist,
				"artist_raw":       artistRaw,
				"artist_feat":      feat,
				"album":            core.Str(x["album"]),
				"album_name":       core.Str(x["album_name"]),
				"album_artist_tag": core.Str(x["album_artist_tag"]),
				"tag_writable":     x["tag_writable"] == true,
				"instrumental":     instrumental,
				"verify":           verify,
				"compare":          compare,
				"duration":         core.NumOr(x["duration"], 0),
				"status":           core.Str(x["status"]),
				"disc":             core.NumOr(x["disc"], 0),
				"track_no":         core.Str(x["track_no"]),
				"lrc_name":         core.OrDefault(core.Str(x["lrc_name"]), core.LrcNameOf(core.Str(x["lrc_path"]))),
				"lrc_lines":        core.NumOr(x["lrc_lines"], 0),
				"inline_key":       core.Str(x["inline_key"]),
				"lyric_review":     core.Str(x["lyric_review"]),
				"issues":           issList,
			})
		}
		a["tracks"] = views
		a["stats"] = albumStats(tr)
		single, _ := a["single"].(bool)
		a["cover"] = coverURL(albumID, core.Str(a["dir"]), !single, tr, coverRefs)
		ids := make([]interface{}, 0, len(tr))
		for _, x := range tr {
			ids = append(ids, core.Str(x["id"]))
		}
		a["track_ids"] = ids
		a["path"] = a["dir"]
		albums = append(albums, a)
	}
	var artists []Obj
	for _, v := range artistsMap {
		a := v.(Obj)
		var albs []Obj
		for _, al := range albums {
			if core.Str(al["artist_id"]) == core.Str(a["id"]) {
				albs = append(albs, al)
			}
		}
		a["albums"] = albs
		a["album_count"] = len(albs)
		cover := ""
		for _, al := range albs {
			if core.Str(al["cover"]) != "" {
				cover = core.Str(al["cover"])
				break
			}
		}
		a["cover"] = cover
		var ids []interface{}
		for _, al := range albs {
			ids = append(ids, core.Str(al["id"]))
		}
		a["album_ids"] = ids
		artists = append(artists, a)
	}
	sort.Slice(artists, func(i, j int) bool { return core.Str(artists[i]["name"]) < core.Str(artists[j]["name"]) })
	for _, a := range artists {
		total, missing, issues := 0, 0, 0
		albs, _ := a["albums"].([]Obj)
		for _, al := range albs {
			st, _ := al["stats"].(Obj)
			total += int(core.NumOr(st["tracks"], 0))
			missing += int(core.NumOr(st["missing"], 0))
			issues += int(core.NumOr(st["issues"], 0))
		}
		a["stats"] = Obj{"albums": len(albs), "tracks": total, "missing": missing, "issues": issues}
	}
	sort.Slice(albums, func(i, j int) bool {
		if core.Str(albums[i]["artist"]) != core.Str(albums[j]["artist"]) {
			return core.Str(albums[i]["artist"]) < core.Str(albums[j]["artist"])
		}
		return core.Str(albums[i]["name"]) < core.Str(albums[j]["name"])
	})
	orph := orphans
	if len(orph) > 200 {
		orph = orph[:200]
	}
	orphView := make([]interface{}, 0, len(orph))
	for _, p := range orph {
		orphView = append(orphView, Obj{"path": p, "name": filepath.Base(p)})
	}
	// 整份视图共享一次曲库版本递增，AlbumCoverLocator/Hash 也不会再按专辑
	// 数量反复失效重建；pin 由上面的 defer 在写库结束后统一释放。
	coverRefs.flush()
	return Obj{"artists": artists, "albums": albums, "orphans": orphView, "orphan_count": len(orphans)}
}

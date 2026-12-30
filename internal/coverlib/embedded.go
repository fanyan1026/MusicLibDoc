package coverlib

// 内嵌封面：内容寻址落盘、按需从音频补读、专辑级封面定位与索引缓存。
import (
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/albumview"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

var coverExists sync.Map // map[string]struct{}

// ClearExistsCache 清空已落盘封面路径缓存与内嵌封面 memo。
// GC 物理删除文件后必须调用，否则下一次扫描或视图重建会把已删除的路径重新写回曲库。
func ClearExistsCache() {
	coverExists.Range(func(k, _ interface{}) bool {
		coverExists.Delete(k)
		return true
	})
	embeddedCoverMemo.Range(func(k, _ interface{}) bool {
		embeddedCoverMemo.Delete(k)
		return true
	})
}

// HasCachedCover 判断路径是否在已落盘封面缓存中。
func HasCachedCover(path string) bool {
	_, ok := coverExists.Load(path)
	return ok
}

// RememberCachedCover 记录已确认落盘的封面路径。
func RememberCachedCover(path string) { coverExists.Store(path, struct{}{}) }

// ForgetCachedCover 移除已落盘封面路径缓存。
func ForgetCachedCover(path string) { coverExists.Delete(path) }

const coverReadFailedTTL = 60 * time.Second

var (
	// embeddedCoverMemo 缓存「音频文件的内嵌封面落地路径」（空串表示没有），键是 path + mtime。
	embeddedCoverMemo sync.Map
	coverNoEmbedded   sync.Map
	coverReadFailed   sync.Map
	// readAudioForCover 供测试模拟读音频失败/恢复；生产环境就是 media.ReadAudio。
	readAudioForCover = media.ReadAudio
)

// ClearScanCaches 清空扫描/视图阶段使用的全部内存封面状态（不含目录查找缓存）。
func ClearScanCaches() {
	coverNoEmbedded.Range(func(k, _ interface{}) bool {
		coverNoEmbedded.Delete(k)
		return true
	})
	coverReadFailed.Range(func(k, _ interface{}) bool {
		coverReadFailed.Delete(k)
		return true
	})
	ClearExistsCache()
}

// PickEmbeddedCover 算出内嵌封面的落地路径，并返回真正需要落盘的字节。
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
	p := EmbeddedCoverPathIn(filepath.Dir(audioPath), data)
	if HasCachedCover(p) {
		// 缓存命中后仍二次确认文件确实存在：进程内曾发生过 GC，
		// coverExists 还留着但物理文件已经被删；直接返回会让曲库指向 404。
		if st, err := os.Stat(p); err == nil && st.Size() > 0 {
			return p, nil
		}
		ForgetCachedCover(p)
	}
	if st, err := os.Stat(p); err == nil && st.Size() > 0 {
		RememberCachedCover(p)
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

// ensureEmbeddedCoverFromAudio 在曲库里没有内嵌封面路径时，直接从音频文件读一次。
// 老版本扫描遇到大封面会丢掉 cover_embedded_path，修好代码后不必全库重扫也能显示。
// 只有「读音频成功且确实没有封面」才写负缓存：临时权限/IO 错误如果也被记成
// 「没有封面」，权限恢复后只要 mtime 没变就永远不会重试，封面一直不出现。
func ensureEmbeddedCoverFromAudio(t model.Track) string {
	audioPath := t.Path
	if audioPath == "" {
		return ""
	}
	statKey := embeddedCoverKey(audioPath)
	if memo := embeddedCoverHit(statKey); memo != "" {
		return memo
	}
	// 已知没有内嵌封面，或最近一次读取失败还在 TTL 内：直接返回，不再读音频。
	if coverKnownMissing(statKey) {
		return ""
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
	if !saveEmbeddedCoverRef(t.ID, statKey, coverPath) {
		return ""
	}
	// memo 只能在曲库引用提交成功后发布，否则并发请求会拿到 GC 看不见
	// 引用的路径，文件被回收后形成 404。
	embeddedCoverMemo.Store(statKey, coverPath)
	return coverPath
}

// embeddedCoverKey 用 path + mtime 做缓存键；stat 失败时退回不依赖 mtime 的稳定键，
// 父目录权限/ACL 导致 stat 失败时仍要能记「读音频失败」的 60 秒 TTL。
func embeddedCoverKey(audioPath string) string {
	if st, err := os.Stat(audioPath); err == nil {
		return audioPath + "\x00" + strconv.FormatInt(st.ModTime().UnixNano(), 10)
	}
	return audioPath + "\x00stat"
}

// embeddedCoverHit 查已落盘的封面路径；memo 只证明上次落盘成功，GC 可能已删掉，
// 命中后仍确认一次，不存在就丢弃 memo 让调用方重新读音频。
func embeddedCoverHit(statKey string) string {
	v, ok := embeddedCoverMemo.Load(statKey)
	if !ok {
		return ""
	}
	memoPath := v.(string)
	if memoPath == "" {
		return ""
	}
	if st, err := os.Stat(memoPath); err == nil && st.Size() > 0 {
		return memoPath
	}
	embeddedCoverMemo.Delete(statKey)
	return ""
}

// coverKnownMissing 判断是否已确认没有内嵌封面（永久负缓存），或读取失败还在
// 60 秒 TTL 内。TTL 到期后清掉标记，让这次重新读一遍。
func coverKnownMissing(statKey string) bool {
	if _, done := coverNoEmbedded.Load(statKey); done {
		return true
	}
	v, ok := coverReadFailed.Load(statKey)
	if !ok {
		return false
	}
	if time.Since(time.Unix(0, v.(int64))) < coverReadFailedTTL {
		return true
	}
	coverReadFailed.Delete(statKey)
	return false
}

// saveEmbeddedCoverRef 回写曲库里的 cover_embedded_path/cover_hash，返回 false
// 表示路径不能交出去（无 id、记录不存在、用户正在换封面、写库失败）。
func saveEmbeddedCoverRef(id string, statKey, coverPath string) bool {
	dropMemo := func() bool {
		if statKey != "" {
			embeddedCoverMemo.Delete(statKey)
		}
		return false
	}
	if id == "" {
		// 没有 id 无法把路径写进曲库，返回它会被 GC 当成无引用缓存删掉。
		return dropMemo()
	}
	// 回写路径与内容哈希，后续请求/重建曲库不再重复读音频，GC 也能据此保留引用。
	// 回写完成前钉住文件：写库是异步的，force GC 可能在这个窗口把旧缓存删掉。
	unpin := media.PinCoverPath(coverPath)
	if unpin == nil {
		// 文件在写缓存与回写之间被删掉了（例如并发 GC）：本次不要返回失效路径。
		return dropMemo()
	}
	found := false
	err := store.DbChange(func(lib *model.Library, ch *store.Change) {
		tr, ok := lib.Tracks[id]
		if !ok {
			return
		}
		// 用户可能正在 /api/cover 换封面：当前引用与本次缓存路径不同就放弃
		// 回写，否则会把刚选的封面覆盖回旧内嵌图（和批量回写同一道防线）。
		if !RefWritable(tr, coverPath) {
			return
		}
		found = true
		tr.SetCoverRef(coverPath, CoverHashOfPath(coverPath))
		ch.SetTrack(id, tr)
	})
	unpin()
	if err != nil || !found {
		// 曲库里找不到这条记录时不能把路径交出去：GC 看不到引用会删掉它。
		return dropMemo()
	}
	return true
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
	firsts := map[string]model.Track{}
	firstKeys := map[string]string{}
	coverIndexDBRead(func(lib *model.Library) {
		for key, tr := range lib.Tracks {
			aid := tr.AlbumID
			if aid == "" {
				continue
			}
			counts[aid]++
			if prev, has := firstKeys[aid]; has && prev < key {
				continue
			}
			firstKeys[aid] = key
			firsts[aid] = tr
		}
	})
	for aid, first := range firsts {
		idx[aid] = albumLoc{
			dir:    first.AlbumDir,
			single: albumview.IsSingleAlbum(first, counts[aid]),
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
	var full []model.Track
	store.DbRead(func(lib *model.Library) {
		for _, key := range lib.TrackKeys() {
			tr := lib.Tracks[key]
			if tr.AlbumID != albumID {
				continue
			}
			full = append(full, tr)
		}
	})
	return coverEmbeddedForTracks(full)
}

// coverEmbeddedForTracks 先查库里的 cover_embedded_path，缺失时按需读音频；
// 回写由 ensureEmbeddedCoverFromAudio 自己完成（带 pin），这里不再重复写库。
func coverEmbeddedForTracks(fullTracks []model.Track) string {
	if len(fullTracks) == 0 {
		return ""
	}
	if cover := CoverFromEmbeddedTracks(fullTracks, nil); cover != "" {
		return cover
	}
	for _, t := range fullTracks {
		if cover := ensureEmbeddedCoverFromAudio(t); cover != "" {
			return cover
		}
	}
	return ""
}

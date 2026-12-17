package scan

// 专辑封面定位：从音频内嵌图与单曲专辑判断封面归属。
import (
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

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
func ensureEmbeddedCoverFromAudio(t Obj) string {
	audioPath := core.Str(t["path"])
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
	if !saveEmbeddedCoverRef(t, statKey, coverPath) {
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
func saveEmbeddedCoverRef(t Obj, statKey, coverPath string) bool {
	dropMemo := func() bool {
		if statKey != "" {
			embeddedCoverMemo.Delete(statKey)
		}
		return false
	}
	id := core.Str(t["id"])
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
	err := store.UpdateTracks(func(tracks Obj) {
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
		return dropMemo()
	}
	return true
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

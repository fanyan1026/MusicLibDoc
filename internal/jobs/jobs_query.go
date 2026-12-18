package jobs

import (
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"sync"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/match"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

type TrackSaveEntry struct {
	Rec  core.Obj
	Base core.Obj
}

// SaveTrackBatch 是带读取基线的批量落盘。任务在读取曲目后可能运行很久，期间
// 用户可能手工标记 perfect/非双语、改专辑名或完成联网核对；如果末尾直接用
// 任务开始时的整条记录覆盖，就会把这些新修改静默抹掉。这里按顶层字段做
// 三方合并：任务没改的字段保留当前库里的值，任务改过的字段才采用新值。
func SaveTrackBatch(recs []core.Obj, bases []core.Obj) error {
	if len(recs) == 0 {
		return nil
	}
	entries := make([]TrackSaveEntry, 0, len(recs))
	for i, rec := range recs {
		var base core.Obj
		if i < len(bases) {
			base = bases[i]
		}
		entries = append(entries, TrackSaveEntry{Rec: rec, Base: base})
	}
	return saveTrackEntries(entries)
}

// MergeTrackSave 做顶层三方合并。base 是任务读取时看到的记录，next 是任务处理后
// 准备写入的记录，cur 是当前曲库里最新的记录。任务没有改变某字段时保留 cur；
// 任务改变了某字段时采用 next。嵌套值（manual/issues 等）由调用方整体替换，
// 因此用 DeepEqual 判断是否发生变化即可。
func MergeTrackSave(base, next, cur core.Obj) core.Obj {
	if base == nil || cur == nil {
		return next
	}
	if reflect.DeepEqual(base, cur) {
		return next
	}
	out := CopyObj(next)
	for k, cv := range cur {
		bv, inBase := base[k]
		nv, inNext := next[k]
		if inBase && inNext && reflect.DeepEqual(bv, nv) {
			// 任务没有动这个字段，保留任务运行期间新写入的值。
			out[k] = cv
			continue
		}
		if inBase && !inNext {
			// 任务删除了字段；删除是任务语义，保留删除。
			delete(out, k)
			continue
		}
		if !inBase && !inNext {
			// 当前库新增的字段，任务不知道，保留。
			out[k] = cv
			continue
		}
		// else: 任务修改/新增了字段，采用 next。
	}
	// 当前库删除了某字段，而任务没有改它：删除必须保留。
	for k, bv := range base {
		if _, hasCur := cur[k]; hasCur {
			continue
		}
		if nv, hasNext := next[k]; hasNext && reflect.DeepEqual(bv, nv) {
			delete(out, k)
		}
	}
	return out
}

func saveTrackEntries(entries []TrackSaveEntry) error {
	if len(entries) == 0 {
		return nil
	}
	// 先把本次要写入的封面路径钉住，写库成功后再释放：RecheckTrack 之类会在
	// 返回前把封面落盘，但真正写库要等调用方 SaveTrackBatch。中间这段时间
	// 文件还没被曲库引用，force GC 若恰好跑起来会把它当无引用缓存删掉，随后
	// 曲库就指向一个不存在的文件（页面 404）。pin 失败（文件不在）不阻塞写库，
	// 与之前的行为一致。
	var unpins []func()
	defer func() {
		for _, unpin := range unpins {
			unpin()
		}
	}()
	for _, e := range entries {
		if p := core.Str(e.Rec["cover_embedded_path"]); p != "" {
			if unpin := media.PinCoverPath(p); unpin != nil {
				unpins = append(unpins, unpin)
			}
		}
	}
	err := store.UpdateTracksChange(func(tracks core.Obj, ch *store.Change) {
		applyTrackEntriesChange(tracks, entries, ch)
	})
	if err == nil {
		// 只有磁盘上的新记录已经落盘，才允许调用方丢掉 prev_id；否则重试
		// 时无法再按 prev_id 清理旧路径，会留下旧记录 + 新记录两份。
		for _, e := range entries {
			delete(e.Rec, "prev_id")
		}
	}
	scan.LibraryCache.Reset()
	return err
}

func ApplyTrackEntries(tracks core.Obj, entries []TrackSaveEntry) {
	sets, dels := planTrackEntries(tracks, entries)
	for id := range dels {
		delete(tracks, id)
	}
	for id, rec := range sets {
		tracks[id] = rec
	}
}

// planTrackEntries 先为每条记录算出合并结果与删除集合。所有 prev_id 必须等
// 全部结果算完后再删除，否则“A 的新 id 恰好等于 B 的旧 id”的改名链会误删
// 刚写入的新记录；最终集合里仍存在的 id 优先于删除（与旧实现“先删后写”一致）。
func planTrackEntries(tracks core.Obj, entries []TrackSaveEntry) (map[string]core.Obj, map[string]bool) {
	merged := make([]core.Obj, len(entries))
	drop := make([]bool, len(entries))
	for i, e := range entries {
		merged[i], drop[i] = mergeOneTrack(tracks, e.Rec, e.Base)
	}
	dels := map[string]bool{}
	for _, e := range entries {
		if prev := core.Str(e.Rec["prev_id"]); prev != "" {
			dels[prev] = true
		}
	}
	sets := make(map[string]core.Obj, len(entries))
	for i, e := range entries {
		// drop：有读取基线、但当前记录已不存在（任务期间被改名/删除/重排）。
		// 继续写回会用旧 id 复活一条幽灵记录，与新 id 并存。保留删除、跳过保存。
		if drop[i] {
			continue
		}
		entry := CopyObj(merged[i])
		delete(entry, "prev_id")
		sets[core.Str(e.Rec["id"])] = entry
	}
	for id := range sets {
		delete(dels, id)
	}
	return sets, dels
}

// applyTrackEntriesChange 只把本次批量保存涉及的行登记到显式变更集，
// 不改写整张 tracks，也不触发 SQLite 全库差异比较。
func applyTrackEntriesChange(tracks core.Obj, entries []TrackSaveEntry, ch *store.Change) {
	sets, dels := planTrackEntries(tracks, entries)
	for id := range dels {
		ch.DelTrack(id)
	}
	for id, rec := range sets {
		ch.SetTrack(id, rec)
	}
}

// mergeOneTrack 返回合并结果，以及是否应当跳过保存（第二个返回值为 true）。
func mergeOneTrack(tracks core.Obj, rec, base core.Obj) (core.Obj, bool) {
	id := core.Str(rec["id"])
	prev := core.Str(rec["prev_id"])
	var cur core.Obj
	// 改名链中目标 id 可能仍是另一首曲目的旧记录，必须优先从自身旧记录合并。
	if prev != "" {
		if v, ok := tracks[prev].(core.Obj); ok {
			cur = CopyObj(v)
		}
	}
	if cur == nil {
		if v, ok := tracks[id].(core.Obj); ok {
			cur = CopyObj(v)
		}
	}
	if base == nil || cur == nil {
		return rec, base != nil
	}
	return MergeTrackSave(base, rec, cur), false
}

// copyObj 浅拷贝一条记录：读出去之后即使任务在改原记录，也不会撞 map 并发。
func CopyObj(src core.Obj) core.Obj { return core.CopyObj(src) }

func TrackByID(id string) core.Obj {
	var rec core.Obj
	store.DbRead(func(db core.Obj) {
		tracks := store.DbTracks(db)
		if t, ok := tracks[id].(core.Obj); ok {
			rec = CopyObj(t)
			return
		}
		// 兼容旧库里键与记录 id 不一致的脏数据：保持与 TrackList 相同的顺序，
		// 返回排序后第一条匹配记录。正常数据直接命中上一行，不会走到这里。
		for _, key := range sortedTrackKeys(store.DataVersion(), tracks) {
			if t, ok := tracks[key].(core.Obj); ok && core.Str(t["id"]) == id {
				rec = CopyObj(t)
				return
			}
		}
	})
	return rec
}

// TrackLrcPathOK 校验曲目的音频与歌词都落在配置的音乐目录内，
// 防止曲目记录被写坏后读写库外的任意文件。库内软链专辑按逻辑路径兜底放行，
// 与试听/标签入口口径一致。
func TrackLrcPathOK(rec core.Obj) bool {
	dirs := parseStringList(store.LoadConfig()["music_dirs"])
	if !store.SafeInsideLoose(core.Str(rec["path"]), dirs) {
		return false
	}
	if lp := core.Str(rec["lrc_path"]); lp != "" && !store.SafeInsideLoose(lp, dirs) {
		return false
	}
	return true
}

// keepOldCoverOnFlushFailure 处理「复检封面读取/落盘失败」。不能简单删掉字段：
// MergeTrackSave 会把「base 有、next 没有」当成任务主动删除，连曲库里原本有效的
// 封面一起抹掉。旧封面仍在磁盘上时把字段还原成旧值，合并会保留曲库当前封面，
// 用户看到的是一张可能不够新的图，而不是 404。
// 旧路径不存在（记录本来就指向失效文件）时清空，别把 404 继续留在曲库。
func keepOldCoverOnFlushFailure(fresh, rec core.Obj) {
	old := core.Str(rec["cover_embedded_path"])
	if old != "" {
		if st, err := os.Stat(old); err == nil && st.Size() > 0 && st.Mode().IsRegular() {
			fresh["cover_embedded_path"] = old
			if oh, ok := rec["cover_hash"]; ok {
				fresh["cover_hash"] = oh
			} else {
				delete(fresh, "cover_hash")
			}
			return
		}
	}
	delete(fresh, "cover_embedded_path")
	delete(fresh, "cover_hash")
}

// RecheckTrack 等价 Python jobs._recheck：单曲复检后保留扫描阶段才有的
// 专辑/歌手归并、纯音乐标记、人工标记与联网核对结论，别被 inspect 的临时值覆盖。
func RecheckTrack(rec core.Obj, lrcPath string, cfg core.Obj) core.Obj {
	path := core.Str(rec["path"])
	hint := core.Obj{}
	if v, ok := rec["lrc_trans"].(bool); ok {
		// 来源标记要带进复检：复检只重算文件状态，不重新拉歌词，丢了它
		// 「平台明确没有译文」的降级判断就失效了。
		hint["lrc_trans"] = v
	}
	fresh := scan.InspectTrackWithHint(path, lrcPath, cfg, hint)
	audioReadFailed := scan.AudioReadFailed(fresh)
	scan.ClearAudioReadError(fresh)
	if audioReadFailed {
		// 读音频失败时 InspectTrack 只能退回文件名/目录名和空标签。这份兜底结果
		// 一旦交给 MergeTrackSave，title/artist/album/tag_*/duration 都会被覆盖成
		// 假值。整条记录按旧值原样返回，只刷新 sig（文件确实可能被移动过），
		// 让上层保存成为 no-op；等文件恢复可读后再由下一次复检更新元数据。
		out := core.Obj{}
		for k, v := range rec {
			out[k] = v
		}
		// 元数据沿旧值，但旧封面字段仍要过一遍有效文件检查：封面可能已被 GC
		// 删除或原本就是目录，不能把一条失效路径继续留在曲库。
		keepOldCoverOnFlushFailure(out, rec)
		out["sig"] = scan.TrackSig(path, scan.LrcSigArr(lrcPath), cfg)
		fix.ApplyVerdict(out, scan.RulesVer)
		return out
	}
	// 读音频成功但不是每条都带封面：此时才允许用旧封面兜底落盘失败。
	if cp := core.Str(fresh["cover_embedded_path"]); cp != "" && !scan.FlushEmbeddedCoverPath(cp) {
		// InspectTrack 的单曲路径只把新内嵌封面放进全局暂存，真正落盘要显式 flush；
		// 生产上只有扫描任务会调用 ScanResult.FlushEmbeddedCovers，单曲复检这条路
		// 不 flush 就会把「还没写出来的缓存路径」交给 SaveTrackBatch，接口随后 404。
		// 只落盘这一条记录的封面：整表 flush 会把并发请求的暂存一起消耗掉。
		keepOldCoverOnFlushFailure(fresh, rec)
	}
	for _, k := range []string{"album_id", "artist_id", "album_artist", "album_artist_kind",
		"album_artist_share", "artist_main", "artist_raw", "artist_feat", "artist_kind",
		"instrumental", "instrumental_by", "manual", "perfect", "verify", "rules",
		"fixed_actions", "prev_id", "lyric_review", "lyric_review_code", "lyric_review_params", "edited_at",
		"auto_sig", "auto_at", "auto_try", "auto_try_sig", "lrc_trans"} {
		if v, ok := rec[k]; ok {
			fresh[k] = v
		}
	}
	// scan.InspectTrack 只负责读取文件状态，不生成扫描签名；复检后必须按当前文件
	// 重新计算 sig，否则歌词/标签写完后曲库仍留着旧签名，下一次增量扫描会
	// 误判为“文件没变”，合并时也会把旧签名带回去。
	fresh["sig"] = scan.TrackSig(core.Str(rec["path"]), scan.LrcSigArr(lrcPath), cfg)
	fix.ApplyVerdict(fresh, scan.RulesVer)
	return fresh
}

func ApplyLyricReview(rec core.Obj, pr *match.PickResult) {
	if pr != nil && pr.How == "direct_lowcov" {
		rec["lyric_review"] = fmt.Sprintf("平台槽位歌词覆盖 %.0f%%、末尾空白 %.0fs，建议试听确认",
			pr.Quality.Coverage*100, pr.Quality.TailGap)
		rec["lyric_review_code"] = "lyric_review_lowcov"
		rec["lyric_review_params"] = core.Obj{
			"coverage": fmt.Sprintf("%.0f", pr.Quality.Coverage*100),
			"tail_gap": fmt.Sprintf("%.0f", pr.Quality.TailGap),
		}
		return
	}
	delete(rec, "lyric_review")
	delete(rec, "lyric_review_code")
	delete(rec, "lyric_review_params")
}

// TrackEach 在库读锁内按顺序遍历去重后的曲目记录，回调只读、不能改写记录，
// 也不能在回调里调用会写库/再取读锁的接口。仅做过滤统计时用它避免 TrackList
// 为每条记录复制一份顶层 map。
func TrackEach(fn func(core.Obj)) {
	if fn == nil {
		return
	}
	walkTracks(fn)
}

func walkTracks(fn func(core.Obj)) {
	store.DbRead(func(db core.Obj) {
		tracks := store.DbTracks(db)
		// 键集合只在增删曲目时变，排序结果按曲库版本号复用，省掉每次调用的
		// O(n log n) 排序与一次切片分配；长度校验兜住「某条写路径漏 bump 版本」。
		keys := sortedTrackKeys(store.DataVersion(), tracks)
		seen := map[string]bool{}
		for _, key := range keys {
			t, ok := tracks[key].(core.Obj)
			if !ok {
				continue
			}
			id := core.Str(t["id"])
			if id != "" {
				if seen[id] {
					continue
				}
				seen[id] = true
			}
			fn(t)
		}
	})
}

func TrackList() []core.Obj {
	var out []core.Obj
	walkTracks(func(t core.Obj) {
		out = append(out, CopyObj(t))
	})
	return out
}

// sortedTrackKeys 复用上一次的排序结果。返回的切片是共享只读的，
// 调用方只能遍历，不能原地修改（TrackList 内部使用）。
var trackKeysCache struct {
	mu   sync.Mutex
	ver  uint64
	n    int
	keys []string
}

func sortedTrackKeys(ver uint64, tracks core.Obj) []string {
	trackKeysCache.mu.Lock()
	if trackKeysCache.keys != nil && trackKeysCache.ver == ver && trackKeysCache.n == len(tracks) {
		k := trackKeysCache.keys
		trackKeysCache.mu.Unlock()
		return k
	}
	trackKeysCache.mu.Unlock()

	keys := sortedKeys(tracks)

	trackKeysCache.mu.Lock()
	trackKeysCache.ver, trackKeysCache.n, trackKeysCache.keys = ver, len(tracks), keys
	trackKeysCache.mu.Unlock()
	return keys
}

// dbSnapshot 读取一份可安全遍历的曲库快照（扫描任务在 goroutine 里跑，不能直接读活 map）。
func dbSnapshot() core.Obj {
	out := core.Obj{"tracks": core.Obj{}, "albums": core.Obj{}}
	store.DbRead(func(db core.Obj) {
		tracks := core.Obj{}
		for k, v := range store.DbTracks(db) {
			if t, ok := v.(core.Obj); ok {
				tracks[k] = CopyObj(t)
			}
		}
		albums := core.Obj{}
		if m, ok := db["albums"].(core.Obj); ok {
			for k, v := range m {
				if a, ok := v.(core.Obj); ok {
					albums[k] = CopyObj(a)
				} else {
					albums[k] = v
				}
			}
		}
		out["tracks"] = tracks
		out["albums"] = albums
		// Go 早期版本把专辑元数据写在 album_meta 键下，扫描快照必须带上，
		// 否则一次扫描就会把旧库的专辑规范名 / 平台匹配结果写成空 map。
		if v, ok := db["album_meta"]; ok {
			out["album_meta"] = v
		}
		if v, ok := db["orphans"]; ok {
			out["orphans"] = v
		}
	})
	return out
}

func sortedKeys(m core.Obj) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// ---------------- 修复任务 ----------------

func parseStringList(v interface{}) []string { return core.ParseStringList(v) }

func idsInAlbums(albumIDs []string) []string {
	var out []string
	for _, t := range TrackList() {
		if contains(albumIDs, core.Str(t["album_id"])) {
			out = append(out, core.Str(t["id"]))
		}
	}
	return out
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// ForgetTrackByPath 直接从曲库索引里删掉指向该路径的记录。撤销入库后库里的
// 文件已经搬回待整理目录，若等下一次扫描，曲目会以"文件不存在"的幽灵形态
// 继续留在列表里：最近入库仍显示已入库、点播放 404。只删 tracks，专辑/歌手
// 骨架留给下一次扫描重算（留着空壳比留着幽灵曲目安全）。
func ForgetTrackByPath(path string) bool {
	p := strings.TrimSpace(path)
	if p == "" {
		return false
	}
	removed := false
	err := store.DbChange(func(db core.Obj, ch *store.Change) {
		for id, v := range store.DbTracks(db) {
			rec, ok := v.(core.Obj)
			if !ok {
				continue
			}
			if core.AbsEqual(core.Str(rec["path"]), p) {
				ch.DelTrack(id)
				removed = true
			}
		}
	})
	if err != nil {
		store.Logf("WARN", "Failed to drop the track index after revert: "+err.Error())
		return false
	}
	return removed
}

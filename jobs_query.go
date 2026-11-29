package main

import (
	"fmt"
	"reflect"
	"sort"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// applyTrackSave 把一条曲目记录合并进 tracks 副本：先按 prev_id 删除改名前的
// 旧记录，写入的副本不再带 prev_id。调用方记录本身只在整次写盘成功后才清理
// prev_id，避免写盘失败后重试时找不到旧记录。
func applyTrackSave(tracks Obj, rec Obj) {
	id := str(rec["id"])
	if prev := str(rec["prev_id"]); prev != "" {
		delete(tracks, prev)
	}
	entry := copyObj(rec)
	delete(entry, "prev_id")
	tracks[id] = entry
}

type trackSaveEntry struct {
	rec  Obj
	base Obj
}

// saveTrackBatch 是带读取基线的批量落盘。任务在读取曲目后可能运行很久，期间
// 用户可能手工标记 perfect/非双语、改专辑名或完成联网核对；如果末尾直接用
// 任务开始时的整条记录覆盖，就会把这些新修改静默抹掉。这里按顶层字段做
// 三方合并：任务没改的字段保留当前库里的值，任务改过的字段才采用新值。
func saveTrackBatch(recs []Obj, bases []Obj) error {
	if len(recs) == 0 {
		return nil
	}
	entries := make([]trackSaveEntry, 0, len(recs))
	for i, rec := range recs {
		var base Obj
		if i < len(bases) {
			base = bases[i]
		}
		entries = append(entries, trackSaveEntry{rec: rec, base: base})
	}
	return saveTrackEntries(entries)
}

// mergeTrackSave 做顶层三方合并。base 是任务读取时看到的记录，next 是任务处理后
// 准备写入的记录，cur 是当前曲库里最新的记录。任务没有改变某字段时保留 cur；
// 任务改变了某字段时采用 next。嵌套值（manual/issues 等）由调用方整体替换，
// 因此用 DeepEqual 判断是否发生变化即可。
func mergeTrackSave(base, next, cur Obj) Obj {
	if base == nil || cur == nil {
		return next
	}
	if reflect.DeepEqual(base, cur) {
		return next
	}
	out := copyObj(next)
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

func saveTrackEntries(entries []trackSaveEntry) error {
	if len(entries) == 0 {
		return nil
	}
	err := updateTracks(func(tracks Obj) {
		// 先为每条记录算出合并结果。所有 prev_id 必须等全部结果算完后再删，
		// 否则“A 的新 id 恰好等于 B 的旧 id”的改名链会误删刚写入的新记录。
		merged := make([]Obj, len(entries))
		for i, e := range entries {
			merged[i] = mergeOneTrack(tracks, e.rec, e.base)
		}
		for _, e := range entries {
			if prev := str(e.rec["prev_id"]); prev != "" {
				delete(tracks, prev)
			}
		}
		for i, e := range entries {
			entry := copyObj(merged[i])
			delete(entry, "prev_id")
			tracks[str(e.rec["id"])] = entry
		}
	})
	if err == nil {
		// 只有磁盘上的新记录已经落盘，才允许调用方丢掉 prev_id；否则重试
		// 时无法再按 prev_id 清理旧路径，会留下旧记录 + 新记录两份。
		for _, e := range entries {
			delete(e.rec, "prev_id")
		}
	}
	libraryCache.Reset()
	return err
}

func mergeOneTrack(tracks Obj, rec, base Obj) Obj {
	id := str(rec["id"])
	prev := str(rec["prev_id"])
	var cur Obj
	if v, ok := tracks[id].(Obj); ok {
		cur = copyObj(v)
	} else if prev != "" {
		if v, ok := tracks[prev].(Obj); ok {
			cur = copyObj(v)
		}
	}
	if base == nil || cur == nil {
		return rec
	}
	return mergeTrackSave(base, rec, cur)
}

// copyObj 浅拷贝一条记录：读出去之后即使任务在改原记录，也不会撞 map 并发。
func copyObj(src Obj) Obj {
	if src == nil {
		return nil
	}
	out := make(Obj, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func trackByID(id string) Obj {
	var rec Obj
	dbRead(func(db Obj) {
		if t, ok := dbTracks(db)[id].(Obj); ok {
			rec = copyObj(t)
		}
	})
	return rec
}

// saveTracks 在同一个写事务里合并多条曲目，只序列化、原子重写一次 tracks.json。
// 批量任务逐首调用 saveTrack 时，每次都会序列化整个曲库；改成循环收集后在末尾
// 调用本函数，可把 O(N²) 的写盘量降为一次 O(N)。写盘失败时整批都不提交，调用方
// 必须把这一批曲目统一计入保存失败，不能把已经改好的文件当成已落库。
// 不带读取基线的调用只用于单首 HTTP 保存；后台批量任务应使用 saveTrackBatch。
func saveTracks(recs []Obj) error {
	entries := make([]trackSaveEntry, 0, len(recs))
	for _, rec := range recs {
		entries = append(entries, trackSaveEntry{rec: rec})
	}
	return saveTrackEntries(entries)
}

// saveTrack 返回写盘错误；后台任务应优先用 saveTracks 批量提交，单首 HTTP 操作才逐条调用。
func saveTrack(rec Obj) error {
	return saveTracks([]Obj{rec})
}

// recheckTrack 等价 Python jobs._recheck：单曲复检后保留扫描阶段才有的
// 专辑/歌手归并、纯音乐标记、人工标记与联网核对结论，别被 inspect 的临时值覆盖。
func recheckTrack(rec Obj, lrcPath string, cfg Obj) Obj {
	fresh := inspectTrack(str(rec["path"]), lrcPath, cfg)
	for _, k := range []string{"album_id", "artist_id", "album_artist", "album_artist_kind",
		"album_artist_share", "artist_main", "artist_raw", "artist_feat", "artist_kind",
		"instrumental", "instrumental_by", "manual", "perfect", "verify", "rules",
		"fixed_actions", "prev_id", "lyric_review", "edited_at"} {
		if v, ok := rec[k]; ok {
			fresh[k] = v
		}
	}
	// inspectTrack 只负责读取文件状态，不生成扫描签名；复检后必须按当前文件
	// 重新计算 sig，否则歌词/标签写完后曲库仍留着旧签名，下一次增量扫描会
	// 误判为“文件没变”，合并时也会把旧签名带回去。
	fresh["sig"] = []interface{}{audioSig(str(rec["path"])), lrcSigArr(lrcPath), rulesVer}
	applyVerdict(fresh, rulesVer)
	return fresh
}

func applyLyricReview(rec Obj, pr *PickResult) {
	if pr != nil && pr.How == "direct_lowcov" {
		rec["lyric_review"] = fmt.Sprintf("平台槽位歌词覆盖 %.0f%%、末尾空白 %.0fs，建议试听确认",
			pr.Quality.Coverage*100, pr.Quality.TailGap)
		return
	}
	delete(rec, "lyric_review")
}

func trackList() []Obj {
	var out []Obj
	dbRead(func(db Obj) {
		seen := map[string]bool{}
		for _, key := range sortedKeys(dbTracks(db)) {
			t, ok := dbTracks(db)[key].(Obj)
			if !ok {
				continue
			}
			id := str(t["id"])
			if id != "" {
				if seen[id] {
					continue
				}
				seen[id] = true
			}
			out = append(out, copyObj(t))
		}
	})
	return out
}

// dbSnapshot 读取一份可安全遍历的曲库快照（扫描任务在 goroutine 里跑，不能直接读活 map）。
func dbSnapshot() Obj {
	out := Obj{"tracks": Obj{}, "albums": Obj{}}
	dbRead(func(db Obj) {
		tracks := Obj{}
		for k, v := range dbTracks(db) {
			if t, ok := v.(Obj); ok {
				tracks[k] = copyObj(t)
			}
		}
		albums := Obj{}
		if m, ok := db["albums"].(Obj); ok {
			for k, v := range m {
				if a, ok := v.(Obj); ok {
					albums[k] = copyObj(a)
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

func sortedKeys(m Obj) []string {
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
	db := loadDBShared()
	var out []string
	for _, t := range trackList() {
		if contains(albumIDs, str(t["album_id"])) {
			out = append(out, str(t["id"]))
		}
	}
	_ = db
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

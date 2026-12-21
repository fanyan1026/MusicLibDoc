// Package library 是曲库的领域读取与落盘边界。
//
// 任务层（jobs）、应用层（app）和 HTTP 层都通过这里的仓储读取/保存曲目，
// 不再各自直接操作 store 里的 tracks 表。这样“一条曲目怎么读、怎么写、
// 怎么写不会覆盖并发修改”只有一份实现，后续换存储或加分页也不必改调用方。
package library

import (
	"reflect"
	"sort"
	"sync"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// TrackRepository 是曲目仓储的只读/批量写接口。实现必须保证：
//   - Get/List 返回副本，调用方修改不会污染曲库；
//   - Each 在库读锁内遍历，回调只读且不能再次取读锁；
//   - SaveBatch 带读取基线做三方合并，不覆盖任务运行期间的用户修改。
type TrackRepository interface {
	List() []core.Obj
	Get(id string) core.Obj
	Each(fn func(core.Obj))
	SaveBatch(recs []core.Obj, bases []core.Obj) error
	LrcPathOK(rec core.Obj) bool
	CurrentLrcPaths(extra *model.Library) map[string]string
}

type trackRepo struct{}

// Tracks 是默认仓储。当前曲库只有一份进程内数据，因此不需要构造多个实例；
// 测试仍可通过接口替换实现。
var Tracks TrackRepository = trackRepo{}

// saveEntry 是一条待保存记录及其读取基线。批量落盘时逐条合并，避免任务用
// 开始时的旧记录覆盖用户后来改的字段。
type saveEntry struct {
	Rec  core.Obj
	Base core.Obj
}

// SaveBatch 是带读取基线的批量落盘。任务在读取曲目后可能运行很久，期间
// 用户可能手工标记 perfect/非双语、改专辑名或完成联网核对；如果末尾直接用
// 任务开始时的整条记录覆盖，就会把这些新修改静默抹掉。这里按顶层字段做
// 三方合并：任务没改的字段保留当前库里的值，任务改过的字段才采用新值。
func (trackRepo) SaveBatch(recs []core.Obj, bases []core.Obj) error {
	if len(recs) == 0 {
		return nil
	}
	entries := make([]saveEntry, 0, len(recs))
	for i, rec := range recs {
		var base core.Obj
		if i < len(bases) {
			base = bases[i]
		}
		entries = append(entries, saveEntry{Rec: rec, Base: base})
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
	out := core.CopyObj(next)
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

func saveTrackEntries(entries []saveEntry) error {
	if len(entries) == 0 {
		return nil
	}
	// 先把本次要写入的封面路径钉住，写库成功后再释放：复检之类的流程会在
	// 返回前把封面落盘，但真正写库要等调用方 SaveBatch。中间这段时间文件还
	// 没被曲库引用，force GC 若恰好跑起来会把它当无引用缓存删掉，随后曲库就
	// 指向一个不存在的文件（页面 404）。pin 失败（文件不在）不阻塞写库。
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
	err := store.UpdateTracksChange(func(tracks map[string]model.Track, ch *store.Change) {
		applyTrackEntriesChange(tracks, entries, ch)
	})
	if err == nil {
		// 只有磁盘上的新记录已经落盘，才允许调用方丢掉 prev_id；否则重试
		// 时无法再按 prev_id 清理旧路径，会留下旧记录 + 新记录两份。
		for _, e := range entries {
			delete(e.Rec, "prev_id")
		}
	}
	store.LibraryCache().Reset()
	return err
}

// planTrackEntries 先为每条记录算出合并结果与删除集合。所有 prev_id 必须等
// 全部结果算完后再删除，否则“A 的新 id 恰好等于 B 的旧 id”的改名链会误删
// 刚写入的新记录；最终集合里仍存在的 id 优先于删除（与旧实现“先删后写”一致）。
func planTrackEntries(tracks map[string]model.Track, entries []saveEntry) (map[string]core.Obj, map[string]bool) {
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
		entry := core.CopyObj(merged[i])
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
func applyTrackEntriesChange(tracks map[string]model.Track, entries []saveEntry, ch *store.Change) {
	sets, dels := planTrackEntries(tracks, entries)
	for id := range dels {
		ch.DelTrack(id)
	}
	for id, rec := range sets {
		ch.SetTrack(id, rec)
	}
}

// mergeOneTrack 返回合并结果，以及是否应当跳过保存（第二个返回值为 true）。
func mergeOneTrack(tracks map[string]model.Track, rec, base core.Obj) (core.Obj, bool) {
	id := core.Str(rec["id"])
	prev := core.Str(rec["prev_id"])
	var cur core.Obj
	// 改名链中目标 id 可能仍是另一首曲目的旧记录，必须优先从自身旧记录合并。
	if prev != "" {
		if v, ok := tracks[prev]; ok {
			cur = v.Obj()
		}
	}
	if cur == nil {
		if v, ok := tracks[id]; ok {
			cur = v.Obj()
		}
	}
	if base == nil || cur == nil {
		return rec, base != nil
	}
	return MergeTrackSave(base, rec, cur), false
}

// Get 返回单首曲目的副本；不存在时返回 nil。
func (trackRepo) Get(id string) core.Obj {
	var rec core.Obj
	store.DbRead(func(lib *model.Library) {
		if t, ok := lib.Tracks[id]; ok {
			rec = t.Obj()
			return
		}
		// 兼容旧库里键与记录 id 不一致的脏数据：保持与 List 相同的顺序，
		// 返回排序后第一条匹配记录。正常数据直接命中上一行，不会走到这里。
		for _, key := range sortedTrackKeys(store.DataVersion(), lib.Tracks) {
			if t, ok := lib.Tracks[key]; ok && t.ID == id {
				rec = t.Obj()
				return
			}
		}
	})
	return rec
}

// LrcPathOK 校验曲目的音频与歌词都落在配置的音乐目录内，
// 防止曲目记录被写坏后读写库外的任意文件。库内软链专辑按逻辑路径兜底放行，
// 与试听/标签入口口径一致。
func (trackRepo) LrcPathOK(rec core.Obj) bool {
	dirs := core.ParseStringList(store.LoadConfig()["music_dirs"])
	if !store.SafeInsideLoose(core.Str(rec["path"]), dirs) {
		return false
	}
	if lp := core.Str(rec["lrc_path"]); lp != "" && !store.SafeInsideLoose(lp, dirs) {
		return false
	}
	return true
}

// Each 在库读锁内按顺序遍历去重后的曲目记录，回调只读、不能改写记录，
// 也不能在回调里调用会写库/再取读锁的接口。仅做过滤统计时用它避免 List
// 为每条记录复制一份顶层 map。
func (r trackRepo) Each(fn func(core.Obj)) {
	if fn == nil {
		return
	}
	r.walk(fn)
}

func (r trackRepo) walk(fn func(core.Obj)) {
	r.walkTracks(func(t model.Track) { fn(t.Obj()) })
}

// walkTracks 与 walk 使用同一份排序/去重口径，但直接在 typed 快照上遍历，
// 避免调用方只需要 model.Track 时仍逐条转回 map。
func (r trackRepo) walkTracks(fn func(model.Track)) {
	store.DbRead(func(lib *model.Library) {
		// 键集合只在增删曲目时变，排序结果按曲库版本号复用，省掉每次调用的
		// O(n log n) 排序与一次切片分配；长度校验兜住「某条写路径漏 bump 版本」。
		keys := sortedTrackKeys(store.DataVersion(), lib.Tracks)
		seen := map[string]bool{}
		for _, key := range keys {
			t, ok := lib.Tracks[key]
			if !ok {
				continue
			}
			id := t.ID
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

// List 返回全部曲目的副本，顺序与 Each 一致。
func (r trackRepo) List() []core.Obj {
	var out []core.Obj
	r.walk(func(t core.Obj) {
		out = append(out, core.CopyObj(t))
	})
	return out
}

// CurrentLrcPaths 在短读锁内只提取 extra 中涉及的当前曲目歌词路径，
// 替代扫描提交前 dbSnapshot() 的整库深拷贝；锁外再做文件存在性检查。
func (trackRepo) CurrentLrcPaths(extra *model.Library) map[string]string {
	if extra == nil {
		return map[string]string{}
	}
	out := make(map[string]string, len(extra.Tracks))
	store.DbRead(func(lib *model.Library) {
		for id := range extra.Tracks {
			if ct, ok := lib.Tracks[id]; ok {
				out[id] = ct.LrcPath
			}
		}
	})
	return out
}

// sortedTrackKeys 复用上一次的排序结果。返回的切片是共享只读的，
// 调用方只能遍历，不能原地修改。
var trackKeysCache struct {
	mu   sync.Mutex
	ver  uint64
	n    int
	keys []string
}

func sortedTrackKeys(ver uint64, tracks map[string]model.Track) []string {
	trackKeysCache.mu.Lock()
	if trackKeysCache.keys != nil && trackKeysCache.ver == ver && trackKeysCache.n == len(tracks) {
		k := trackKeysCache.keys
		trackKeysCache.mu.Unlock()
		return k
	}
	trackKeysCache.mu.Unlock()

	keys := make([]string, 0, len(tracks))
	for k := range tracks {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	trackKeysCache.mu.Lock()
	trackKeysCache.ver, trackKeysCache.n, trackKeysCache.keys = ver, len(tracks), keys
	trackKeysCache.mu.Unlock()
	return keys
}

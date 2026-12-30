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

	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// TrackRepository 是曲目仓储的只读/批量写接口。实现必须保证：
//   - ListTracks 返回副本，调用方修改不会污染曲库；
//   - Each 在库读锁内遍历，回调只读且不能再次取读锁；
//   - SaveTracks 带读取基线做三方合并，不覆盖任务运行期间的用户修改。
type TrackRepository interface {
	ListTracks() []model.Track
	GetTrack(id string) (model.Track, bool)
	Each(fn func(model.Track))
	SaveTracks(recs, bases []model.Track) error
	LrcPathOK(rec model.Track) bool
	CurrentLrcPaths(extra *model.Library) map[string]string
}

type trackRepo struct{}

// Tracks 是默认仓储。当前曲库只有一份进程内数据，因此不需要构造多个实例；
// 测试仍可通过接口替换实现。
var Tracks TrackRepository = trackRepo{}

// saveEntry 是一条待保存记录及其读取基线。批量落盘时逐条合并，避免任务用
// 开始时的旧记录覆盖用户后来改的字段。
type saveEntry struct {
	Rec  model.Track
	Base *model.Track
}

// MergeTrackSave 对外提供类型化的顶层三方合并：base 是任务读取时看到的记录，
// next 是任务处理后准备写入的记录，cur 是当前曲库里最新的记录；base 或 cur 为
// nil 表示没有读取基线/库中已不存在。任务没有改变某字段时保留 cur，任务改变了
// 某字段时采用 next。已知字段与 Extra 扩展字段都按结构体/键逐项比较，不再把整条
// 曲目转成 map 再转回来。
func MergeTrackSave(base *model.Track, next model.Track, cur *model.Track) model.Track {
	if base == nil || cur == nil {
		return next.Clone()
	}
	return mergeTrackTyped(*base, next, *cur)
}

// mergeTrackTyped 对 model.Track 的每个已知字段做三方合并，Extra 里的未知/扩展字段
// 按顶层键做同样的合并；嵌套值整体替换，语义与旧 map 合并保持一致。
func mergeTrackTyped(base, next, cur model.Track) model.Track {
	curCopy := cur.Clone()
	nextCopy := next.Clone()
	out := curCopy
	vb := reflect.ValueOf(base)
	vn := reflect.ValueOf(nextCopy)
	vo := reflect.ValueOf(&out).Elem()
	typ := vb.Type()
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		if f.Name == "Extra" {
			continue
		}
		if !f.IsExported() {
			continue
		}
		if !reflect.DeepEqual(vb.Field(i).Interface(), vn.Field(i).Interface()) {
			vo.Field(i).Set(vn.Field(i))
		}
	}
	if base.PresenceBits() != nextCopy.PresenceBits() {
		out.SetPresenceBits(nextCopy.PresenceBits())
	}
	out.Extra = mergeTrackExtra(base.Extra, nextCopy.Extra, curCopy.Extra, next.Extra == nil)
	return out
}

func mergeTrackExtra(base, next, cur map[string]any, nextNil bool) map[string]any {
	if base == nil && next == nil && cur == nil {
		return nil
	}
	out := make(map[string]any, len(next)+len(cur))
	for k, v := range next {
		out[k] = v
	}
	for k, cv := range cur {
		bv, inBase := base[k]
		nv, inNext := next[k]
		if inBase && inNext && reflect.DeepEqual(bv, nv) {
			out[k] = cv
			continue
		}
		if inBase && !inNext {
			delete(out, k)
			continue
		}
		if !inBase && !inNext {
			out[k] = cv
			continue
		}
	}
	for k, bv := range base {
		if _, hasCur := cur[k]; hasCur {
			continue
		}
		if nv, hasNext := next[k]; hasNext && reflect.DeepEqual(bv, nv) {
			delete(out, k)
		}
	}
	if len(out) == 0 && nextNil {
		return nil
	}
	return out
}

func saveTrackEntries(entries []saveEntry) error {
	if len(entries) == 0 {
		return nil
	}
	// 先把本次要写入的封面路径钉住，写库成功后再释放：复检之类的流程会在
	// 返回前把封面落盘，但真正写库要等调用方 SaveTracks。中间这段时间文件还
	// 没被曲库引用，force GC 若恰好跑起来会把它当无引用缓存删掉，随后曲库就
	// 指向一个不存在的文件（页面 404）。pin 失败（文件不在）不阻塞写库。
	var unpins []func()
	defer func() {
		for _, unpin := range unpins {
			unpin()
		}
	}()
	for _, e := range entries {
		if p := e.Rec.CoverEmbeddedPath; p != "" {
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
		for i := range entries {
			entries[i].Rec.ClearPrevID()
		}
	}
	return err
}

// planTrackEntries 先为每条记录算出合并结果与删除集合。所有 prev_id 必须等
// 全部结果算完后再删除，否则“A 的新 id 恰好等于 B 的旧 id”的改名链会误删
// 刚写入的新记录；最终集合里仍存在的 id 优先于删除（与旧实现“先删后写”一致）。
func planTrackEntries(tracks map[string]model.Track, entries []saveEntry) (map[string]model.Track, map[string]bool) {
	merged := make([]model.Track, len(entries))
	drop := make([]bool, len(entries))
	for i, e := range entries {
		merged[i], drop[i] = mergeOneTrack(tracks, e.Rec, e.Base)
	}
	dels := map[string]bool{}
	for _, e := range entries {
		if prev := e.Rec.PrevID; prev != "" {
			dels[prev] = true
		}
	}
	sets := make(map[string]model.Track, len(entries))
	for i, e := range entries {
		// drop：有读取基线、但当前记录已不存在（任务期间被改名/删除/重排）。
		// 继续写回会用旧 id 复活一条幽灵记录，与新 id 并存。保留删除、跳过保存。
		if drop[i] {
			continue
		}
		entry := merged[i].Clone()
		entry.ClearPrevID()
		sets[e.Rec.ID] = entry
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
func mergeOneTrack(tracks map[string]model.Track, rec model.Track, base *model.Track) (model.Track, bool) {
	id := rec.ID
	prev := rec.PrevID
	var cur *model.Track
	// 改名链中目标 id 可能仍是另一首曲目的旧记录，必须优先从自身旧记录合并。
	if prev != "" {
		if v, ok := tracks[prev]; ok {
			c := v
			cur = &c
		}
	}
	if cur == nil {
		if v, ok := tracks[id]; ok {
			c := v
			cur = &c
		}
	}
	if base == nil || cur == nil {
		return rec.Clone(), base != nil
	}
	return MergeTrackSave(base, rec, cur), false
}

// LrcPathOK 校验曲目的音频与歌词都落在配置的音乐目录内，
// 防止曲目记录被写坏后读写库外的任意文件。库内软链专辑按逻辑路径兜底放行，
// 与试听/标签入口口径一致。
func (trackRepo) LrcPathOK(rec model.Track) bool {
	policy := store.LoadRootPolicy()
	if !policy.CheckLoose(rec.Path).Allow {
		return false
	}
	if rec.LrcPath != "" && !policy.CheckLoose(rec.LrcPath).Allow {
		return false
	}
	return true
}

// Each 在库读锁内按顺序遍历去重后的曲目记录，回调只读、不能改写记录，
// 也不能在回调里调用会写库/再取读锁的接口。仅做过滤统计时用它避免 List
// 为每条记录复制一份顶层 map。
func (r trackRepo) Each(fn func(model.Track)) {
	if fn == nil {
		return
	}
	r.walkTracks(fn)
}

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

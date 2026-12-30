package library

import (
	"reflect"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 仓储类型化读取/落盘实现。TrackRepository 已统一为 model.Track 边界，
// 具体的三批方法保持在同一处，便于和旧 map 兼容逻辑区分。

func (trackRepo) ListTracks() []model.Track {
	out := make([]model.Track, 0)
	trackRepo{}.walkTracks(func(t model.Track) {
		out = append(out, t.Clone())
	})
	return out
}

func (trackRepo) GetTrack(id string) (model.Track, bool) {
	var rec model.Track
	found := false
	store.DbRead(func(lib *model.Library) {
		if t, ok := lib.Tracks[id]; ok {
			rec, found = t.Clone(), true
			return
		}
		// 与 Get 保持一致：旧库键与记录 id 不一致时按排序后的第一条匹配返回。
		for _, key := range sortedTrackKeys(store.DataVersion(), lib.Tracks) {
			if t, ok := lib.Tracks[key]; ok && t.ID == id {
				rec, found = t.Clone(), true
				return
			}
		}
	})
	return rec, found
}

// SaveTracks 是带读取基线的批量落盘。任务在读取曲目后可能运行很久，期间
// 用户可能手工标记 perfect/非双语、改专辑名或完成联网核对；如果末尾直接用
// 任务开始时的整条记录覆盖，就会把这些新修改静默抹掉。这里按顶层字段做
// 三方合并：任务没改的字段保留当前库里的值，任务改过的字段才采用新值。
func (trackRepo) SaveTracks(recs, bases []model.Track) error {
	if len(recs) == 0 {
		return nil
	}
	entries := make([]saveEntry, 0, len(recs))
	for i, rec := range recs {
		var base *model.Track
		if i < len(bases) && !trackBaseEmpty(bases[i]) {
			b := bases[i].Clone()
			base = &b
		}
		entries = append(entries, saveEntry{Rec: rec.Clone(), Base: base})
	}
	return saveTrackEntries(entries)
}

// trackBaseEmpty 与旧实现按 Obj() 判空等价：空字段、空 Extra 且没有显式空 Issue 列表
// 的零值记录视为没有读取基线。
func trackBaseEmpty(t model.Track) bool {
	if t.Issues != nil || len(t.Extra) > 0 {
		return false
	}
	t.Extra = nil
	t.Issues = nil
	return reflect.ValueOf(t).IsZero()
}

package jobs

// 真假无损检测的专辑层一致性线索：同专辑多首判定有损时，给 ok 曲目加一条线索。
// 写库失败时不虚报 hinted，并把失败状态交给任务层决定是否 done。

import (
	"fmt"
	"sort"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/lossless"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

type albumHintBatch struct {
	j             *Job
	pending       []core.Obj
	base          []core.Obj
	hinted        int
	unsavedHinted int
	failed        bool
}

func (b *albumHintBatch) add(rec, base core.Obj) {
	b.pending = append(b.pending, rec)
	b.base = append(b.base, base)
	b.unsavedHinted++
	if len(b.pending) >= losslessSaveEvery {
		b.flush()
	}
}

func (b *albumHintBatch) flush() bool {
	if len(b.pending) == 0 {
		return true
	}
	if err := library.Tracks.SaveBatch(b.pending, b.base); err != nil {
		b.j.LogC("warn", "写库失败："+err.Error(), "lossless_save_failed")
		b.failed = true
		return false
	}
	b.hinted += b.unsavedHinted
	b.unsavedHinted = 0
	b.pending = b.pending[:0]
	b.base = b.base[:0]
	return true
}

// applyAlbumConsistency 给「同专辑里已有确定有损/升频曲目」的专辑打一条线索。
// 返回持久化成功的首数，以及是否存在最终未落盘的线索。
func applyAlbumConsistency(j *Job) (int, bool) {
	db := dbSnapshot()
	tracks := store.DbTracks(db)
	ids := make([]string, 0, len(tracks))
	for id := range tracks {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	albums, levels := albumLosslessStats(tracks, ids)
	b := &albumHintBatch{j: j, pending: make([]core.Obj, 0, losslessSaveEvery),
		base: make([]core.Obj, 0, losslessSaveEvery)}
	for _, id := range ids {
		if j.Cancelled() {
			break
		}
		rec := albumsHintCandidate(tracks, albums, levels, id)
		if rec == nil {
			continue
		}
		rec2 := core.CopyObj(rec)
		v2 := core.CopyObj(rec["lossless"].(core.Obj))
		v2["reasons"] = append(reasonsOf(v2["reasons"]), lossless.ReasonAlbumMixedSource)
		rec2["lossless"] = v2
		b.add(rec2, rec)
	}
	b.flush()
	if b.failed && len(b.pending) > 0 {
		j.LogC("warn", "专辑一致性线索未能全部保存", "lossless_save_failed")
		return b.hinted, true
	}
	if b.hinted > 0 {
		j.LogP("info", fmt.Sprintf("专辑一致性：%d 首判 ok 的曲目，所在专辑有确定有损曲目（已加线索）",
			b.hinted), "lossless_album_mixed", core.Obj{"hinted": b.hinted})
	}
	return b.hinted, false
}

func albumsHintCandidate(tracks map[string]any, albums map[string]*albumStat,
	levels map[string]string, id string) core.Obj {
	rec, _ := tracks[id].(core.Obj)
	if rec == nil || levels[id] != lossless.LevelOK {
		return nil
	}
	s := albums[core.Str(rec["album_id"])]
	if s == nil || s.analyzed < 4 || s.bad < 2 || s.bad*3 < s.analyzed {
		return nil
	}
	v, ok := rec["lossless"].(core.Obj)
	if !ok || hasReason(v["reasons"], lossless.ReasonAlbumMixedSource) {
		return nil
	}
	return rec
}

// albumStat 是单张专辑的已分析首数与确定坏样本首数。
type albumStat struct{ analyzed, bad int }

// albumLosslessStats 扫一遍曲库，汇总每张专辑的判定分布，并记下每首的等级。
func albumLosslessStats(tracks map[string]any, ids []string) (map[string]*albumStat, map[string]string) {
	albums := map[string]*albumStat{}
	levels := map[string]string{}
	for _, id := range ids {
		rec, _ := tracks[id].(core.Obj)
		if rec == nil {
			continue
		}
		lv := losslessLevel(rec)
		if lv == "" {
			continue
		}
		aid := core.Str(rec["album_id"])
		if aid == "" {
			continue
		}
		levels[id] = lv
		s := albums[aid]
		if s == nil {
			s = &albumStat{}
			albums[aid] = s
		}
		s.analyzed++
		if lv == lossless.LevelFake || lv == lossless.LevelUpsampled {
			s.bad++
		}
	}
	return albums, levels
}

// losslessLevel 取曲目记录里的判定等级，没有结论时返回空串。
func losslessLevel(rec core.Obj) string {
	if v, ok := rec["lossless"].(core.Obj); ok {
		return core.Str(v["level"])
	}
	return ""
}

// reasonsOf 把库里的 reasons（[]interface{}）转成 []string，供追加与判断用。
func reasonsOf(raw interface{}) []string {
	out := make([]string, 0, 8)
	switch v := raw.(type) {
	case []interface{}:
		for _, x := range v {
			if s := core.Str(x); s != "" {
				out = append(out, s)
			}
		}
	case []string:
		out = append(out, v...)
	}
	return out
}

// hasReason 判断原因列表里是否已含某个码（重复打标会让记录越写越脏）。
func hasReason(raw interface{}, code string) bool {
	for _, r := range reasonsOf(raw) {
		if r == code {
			return true
		}
	}
	return false
}

package jobs

// 真假无损检测的专辑层一致性线索：同专辑多首判定有损时，给 ok 曲目加一条线索。
// 写库失败时不虚报 hinted，并把失败状态交给任务层决定是否 done。

import (
	"fmt"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/lossless"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

type albumHintBatch struct {
	j             *Job
	pending       []model.Track
	base          []model.Track
	hinted        int
	unsavedHinted int
	failed        bool
}

func (b *albumHintBatch) add(rec, base model.Track) {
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
	if !b.j.scanSlotLeaseValid() {
		return false
	}
	if err := saveTracks(b.j.tracks(), b.pending, b.base); err != nil {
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
// scope 非空时只给这些专辑里的曲目加线索；返回持久化成功的首数，以及是否存在最终未落盘的线索。
func applyAlbumConsistency(j *Job, scope map[string]bool) (int, bool) {
	lib := dbSnapshot()
	tracks := lib.TrackList()
	albums, levels := albumLosslessStats(tracks)
	b := &albumHintBatch{j: j, pending: make([]model.Track, 0, losslessSaveEvery),
		base: make([]model.Track, 0, losslessSaveEvery)}
	for _, t := range tracks {
		if j.stopRequested() {
			break
		}
		if scope != nil && !scope[t.AlbumID] {
			continue
		}
		info, ok := albumsHintCandidate(t, albums, levels[t.ID])
		if !ok {
			continue
		}
		base := t.Clone()
		info.Reasons = append(info.Reasons, lossless.ReasonAlbumMixedSource)
		next := t.Clone()
		next.SetExtra("lossless", info.toObj())
		b.add(next, base)
	}
	b.flush()
	if b.failed && len(b.pending) > 0 {
		j.LogC("warn", "专辑一致性线索未能全部保存", "lossless_save_failed")
		return b.hinted, true
	}
	if b.hinted > 0 {
		j.LogP("info", fmt.Sprintf("专辑一致性：%d 首判 ok 的曲目，所在专辑有确定有损曲目（已加线索）",
			b.hinted), "lossless_album_mixed", model.NoteParams{"hinted": b.hinted})
	}
	return b.hinted, false
}

func albumsHintCandidate(t model.Track, albums map[string]*albumStat,
	level string) (losslessInfo, bool) {
	info, ok := losslessInfoFromObj(t.Extra["lossless"])
	if !ok || level != lossless.LevelOK {
		return losslessInfo{}, false
	}
	s := albums[t.AlbumID]
	if s == nil || s.analyzed < 4 || s.bad < 2 || s.bad*3 < s.analyzed {
		return losslessInfo{}, false
	}
	if info.hasReason(lossless.ReasonAlbumMixedSource) {
		return losslessInfo{}, false
	}
	return info, true
}

// albumStat 是单张专辑的已分析首数与确定坏样本首数。
type albumStat struct{ analyzed, bad int }

// albumLosslessStats 扫一遍曲库，汇总每张专辑的判定分布，并记下每首的等级。
func albumLosslessStats(tracks []model.Track) (map[string]*albumStat, map[string]string) {
	albums := map[string]*albumStat{}
	levels := map[string]string{}
	for _, t := range tracks {
		info, ok := losslessInfoFromObj(t.Extra["lossless"])
		if !ok || info.Level == "" || t.AlbumID == "" {
			continue
		}
		levels[t.ID] = info.Level
		s := albums[t.AlbumID]
		if s == nil {
			s = &albumStat{}
			albums[t.AlbumID] = s
		}
		s.analyzed++
		if info.Level == lossless.LevelFake || info.Level == lossless.LevelUpsampled {
			s.bad++
		}
	}
	return albums, levels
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

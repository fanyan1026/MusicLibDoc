package jobs

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// 本文件只给测试用：把 map 形式的曲目夹具转成 typed 列表交给生产合并实现，
// 再把结果写回 map 形式，便于断言。生产路径已全部走 []model.Track。

func tracksFromObjIndex(tracks core.Obj) []model.Track {
	out := make([]model.Track, 0, len(tracks))
	for id, raw := range tracks {
		rec, ok := raw.(core.Obj)
		if !ok {
			continue
		}
		tr := model.TrackFromObj(rec)
		if tr.ID == "" {
			tr.ID = id
		}
		out = append(out, tr)
	}
	return out
}

func tracksFromObjList(objs []core.Obj) []model.Track {
	return model.TracksFromObj(objs)
}

func objIndexFromTracks(tracks []model.Track) core.Obj {
	out := make(core.Obj, len(tracks))
	for _, t := range tracks {
		out[t.ID] = t.Obj()
	}
	return out
}

// mergeScanForTest 调生产 typed 合并实现，并把结果写回 next["tracks"]。
func mergeScanForTest(cur, next core.Obj, startedAt int64, fileExists map[string]bool, dirty map[string]bool) {
	curTracks, _ := cur["tracks"].(core.Obj)
	nextTracks, _ := next["tracks"].(core.Obj)
	merged := mergeScanWithCurrentFiles(
		tracksFromObjIndex(curTracks),
		tracksFromObjIndex(nextTracks),
		startedAt, fileExists, dirty)
	next["tracks"] = objIndexFromTracks(merged)
}

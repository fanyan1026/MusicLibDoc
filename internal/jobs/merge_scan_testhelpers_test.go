package jobs

import (
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

// 本文件只给测试用：把 map 形式的曲目夹具转成 typed 列表交给生产合并实现，
// 再把结果写回 map 形式，便于断言。生产路径已全部走 []model.Track。

func tracksFromObjIndex(tracks map[string]any) []model.Track {
	out := make([]model.Track, 0, len(tracks))
	for id, raw := range tracks {
		rec, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		tr := codec.TrackFromObj(rec)
		if tr.ID == "" {
			tr.ID = id
		}
		out = append(out, tr)
	}
	return out
}

func tracksFromObjList(objs []map[string]any) []model.Track {
	return codec.TracksFromObj(objs)
}

func objIndexFromTracks(tracks []model.Track) map[string]any {
	out := make(map[string]any, len(tracks))
	for _, t := range tracks {
		out[t.ID] = codec.Obj(t)
	}
	return out
}

// mergeScanForTest 调生产 typed 合并实现，并把结果写回 next["tracks"]。
func mergeScanForTest(cur, next map[string]any, startedAt int64, fileExists map[string]bool, dirty map[string]bool) {
	curTracks, _ := cur["tracks"].(map[string]any)
	nextTracks, _ := next["tracks"].(map[string]any)
	merged := mergeScanWithCurrentFiles(
		tracksFromObjIndex(curTracks),
		tracksFromObjIndex(nextTracks),
		startedAt, fileExists, dirty)
	next["tracks"] = objIndexFromTracks(merged)
}

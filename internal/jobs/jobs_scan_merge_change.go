package jobs

// 扫描提交的显式变更集版本：合并逻辑与 MergeScanWithCurrentFiles 完全一致，
// 但不做 diffDB / cloneDB，只把实际变化的曲目、专辑与顶层字段登记到 ch。

import (
	"reflect"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func isScanTableKey(k string) bool {
	return k == "tracks" || k == "albums" || k == "album_meta"
}

// MergeScanWithCurrentFilesChange 执行扫描合并并生成显式变更集。
// changedIDs 来自扫描收尾阶段（未复用曲目 + 收尾时被改动的复用曲目）。
func MergeScanWithCurrentFilesChange(cur, next core.Obj, startedAt int64, fileExists map[string]bool,
	changedIDs map[string]bool, ch *store.Change) {
	dirty := make(map[string]bool, len(changedIDs))
	if changedIDs == nil {
		// 兜底：没有收尾阶段提供的变更集合时，以曲目的 reused 标记判断。
		for id, v := range store.DbTracks(next) {
			t, ok := v.(core.Obj)
			if !ok {
				continue
			}
			if b, _ := t["reused"].(bool); !b {
				dirty[id] = true
			}
		}
	} else {
		for id, v := range changedIDs {
			if v {
				dirty[id] = true
			}
		}
	}
	mergeScanWithCurrentFiles(cur, next, startedAt, fileExists, dirty)
	changeScanTracks(cur, next, dirty, ch)
	changeScanAlbums(cur, next, ch)
	changeScanMeta(cur, next, ch)
}

func changeScanTracks(cur, next core.Obj, dirty map[string]bool, ch *store.Change) {
	curTracks := store.DbTracks(cur)
	nextTracks := store.DbTracks(next)
	for id, v := range nextTracks {
		rec, ok := v.(core.Obj)
		if !ok {
			continue
		}
		_, existed := curTracks[id]
		if !existed || dirty[id] {
			ch.SetTrack(id, withoutScanMark(rec))
		}
	}
	for id := range curTracks {
		if _, still := nextTracks[id]; !still {
			ch.DelTrack(id)
		}
	}
}

// withoutScanMark 去掉只服务于本次扫描判定的内部字段，避免它们被写进曲库：
// reused 是「签名未变、直接复用旧记录」的标记，落库后既无意义又会让每次
// 扫描结果多带一个布尔值。
func withoutScanMark(rec core.Obj) core.Obj {
	if _, has := rec["reused"]; !has {
		return rec
	}
	c := core.CopyObj(rec)
	delete(c, "reused")
	return c
}

func albumMap(db core.Obj, key string) core.Obj {
	m, _ := db[key].(core.Obj)
	return m
}

func changeScanAlbums(cur, next core.Obj, ch *store.Change) {
	curAlbums := albumMap(cur, "albums")
	nextAlbums := albumMap(next, "albums")
	for id, v := range nextAlbums {
		rec, ok := v.(core.Obj)
		if !ok {
			continue
		}
		old, existed := curAlbums[id]
		if !existed || !reflect.DeepEqual(old, rec) {
			ch.SetAlbum(id, rec)
		}
	}
	for id := range curAlbums {
		if _, still := nextAlbums[id]; !still {
			ch.DelAlbum(id)
		}
	}
	// 新库只保留 albums 表：旧库若还留着 album_meta，整表清掉（合并阶段已把
	// 其中的旧专辑元数据搬进 albums）。
	if _, hasLegacy := cur["album_meta"]; hasLegacy {
		ch.DropTable("album_meta")
	}
}

func changeScanMeta(cur, next core.Obj, ch *store.Change) {
	for k, v := range next {
		if isScanTableKey(k) || k == "rev" || k == "updated" {
			continue
		}
		if old, ok := cur[k]; !ok || !reflect.DeepEqual(old, v) {
			ch.SetMeta(k, v)
		}
	}
	for k := range cur {
		if isScanTableKey(k) || k == "rev" || k == "updated" {
			continue
		}
		if _, keep := next[k]; !keep {
			ch.DelMeta(k)
		}
	}
}

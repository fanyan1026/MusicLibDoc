package jobs

// 扫描结果合并与显式变更集登记：合并全程基于 []model.Track，不做 diffDB / cloneDB，
// 只把实际变化的曲目、专辑与顶层字段登记到 ch。

import (
	"path/filepath"
	"reflect"
	"sort"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func isScanTableKey(k string) bool {
	return k == "tracks" || k == "albums" || k == "album_meta"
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

func trackIndex(tracks []model.Track) map[string]model.Track {
	out := make(map[string]model.Track, len(tracks))
	for _, t := range tracks {
		out[t.ID] = t
	}
	return out
}

func sortedTrackList(byID map[string]model.Track) []model.Track {
	out := make([]model.Track, 0, len(byID))
	for _, t := range byID {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// mergeScanWithCurrentFiles 把扫描结果合并到当前曲库曲目上：扫描期间人工/后台
// 补充的字段、歌词路径与整份保留判定都以当前记录为准，并清掉扫描结果里夹带的
// base64 封面。dirty 非空时记录需要写回 SQLite 的曲目 ID。
func mergeScanWithCurrentFiles(cur, next []model.Track, startedAt int64, fileExists map[string]bool, dirty map[string]bool) []model.Track {
	curBy := trackIndex(cur)
	nextBy := trackIndex(next)
	stripEmbeddedCovers(nextBy, dirty)
	mergeTrackState(curBy, nextBy, startedAt, fileExists, dirty)
	carryRenamedTracks(curBy, nextBy, startedAt, fileExists)
	stripEmbeddedCovers(nextBy, dirty)
	dropMissingNewTracks(curBy, nextBy, fileExists)
	return sortedTrackList(nextBy)
}

func stripEmbeddedCovers(tracks map[string]model.Track, dirty map[string]bool) {
	for id, t := range tracks {
		o := t.Obj()
		if _, has := o["cover_embedded"]; !has {
			continue
		}
		delete(o, "cover_embedded")
		tracks[id] = model.TrackFromObj(o)
		markScanDirty(dirty, id)
	}
}

func mergeTrackState(cur, next map[string]model.Track, startedAt int64, fileExists map[string]bool, dirty map[string]bool) {
	for id, n := range next {
		c, ok := cur[id]
		if !ok {
			continue
		}
		no, co := n.Obj(), c.Obj()
		if copyFields(co, no, []string{
			"manual", "perfect", "instrumental", "instrumental_by", "flags_at",
			"notbilingual", "verify", "compare", "lyric_review", "fixed_actions",
			"auto_sig", "auto_at", "auto_try", "auto_try_sig", "edited_at", "prev_id",
		}) {
			markScanDirty(dirty, id)
		}
		if carryLrcPath(co, no, startedAt, fileExists) {
			markScanDirty(dirty, id)
		}
		if trackTouchedSince(co, startedAt) {
			if copyFields(co, no, []string{"status", "issue_count", "issues"}) {
				markScanDirty(dirty, id)
			}
		}
		if trackKeepsWhole(co, no, startedAt, fileExists) {
			next[id] = c
			delete(dirty, id)
			continue
		}
		next[id] = model.TrackFromObj(no)
	}
}

func carryRenamedTracks(cur, next map[string]model.Track, startedAt int64, fileExists map[string]bool) {
	missingNew := scanHasMissingNew(next, cur, fileExists)
	for id, c := range cur {
		co := c.Obj()
		if !trackTouchedSince(co, startedAt) {
			continue
		}
		if _, exists := next[id]; exists {
			continue
		}
		if p := core.Str(co["path"]); p != "" && core.Str(co["prev_id"]) == "" {
			ex, checked := knownFilePresent(p, fileExists)
			if !checked {
				ex = regularFileExists(p)
			}
			if !ex && !missingNew {
				continue
			}
		}
		next[id] = c
	}
}

func scanHasMissingNew(next, cur map[string]model.Track, fileExists map[string]bool) bool {
	for id, n := range next {
		if _, exists := cur[id]; exists {
			continue
		}
		ex, checked := knownFilePresent(n.Path, fileExists)
		if checked && !ex {
			return true
		}
	}
	return false
}

func dropMissingNewTracks(cur, next map[string]model.Track, fileExists map[string]bool) {
	for id, n := range next {
		if _, exists := cur[id]; exists {
			continue
		}
		if ex, checked := knownFilePresent(n.Path, fileExists); checked && !ex {
			delete(next, id)
		}
	}
}

// preserveSkippedRecords 保留跳过目录/空根下的旧记录，返回新列表与保留数。
func preserveSkippedRecords(prev, next []model.Track, skipped []string) ([]model.Track, int) {
	have := trackIndex(next)
	kept := 0
	for _, c := range prev {
		id := c.ID
		if _, ok := have[id]; ok {
			continue
		}
		co := c.Obj()
		if !underSkippedPath(core.Str(co["path"]), skipped) {
			continue
		}
		next = append(next, c)
		have[id] = c
		kept++
	}
	return next, kept
}

// carryAutoBaseline 把上一次的自动刮削基线搬到 typed 记录上。
func carryAutoBaseline(next, prev []model.Track) []model.Track {
	prevBy := trackIndex(prev)
	for i := range next {
		old, ok := prevBy[next[i].ID]
		if !ok {
			continue
		}
		oo := old.Obj()
		no := next[i].Obj()
		for _, k := range []string{"auto_sig", "auto_at", "auto_try", "auto_try_sig"} {
			if v, ok := oo[k]; ok {
				no[k] = v
			}
		}
		next[i] = model.TrackFromObj(no)
	}
	return next
}

// suspiciousEmptyRoots 是别名感知的可疑空根判定：「上次有曲目、本次却是 0 首」
// 的根必须被点名保留，避免存储池掉线被当成用户删除了全部文件。旧库可能把同一
// 真实目录记在软链路径下，统计上次曲目时要展开别名；本次扫描结果按规范主根统计。
func suspiciousEmptyRoots(cfg core.Obj, roots []string, prev, scanned []model.Track, badRoots []string) []string {
	candidates := watchRemovalRoots(roots, badRoots)
	if len(candidates) == 0 || len(prev) == 0 {
		return nil
	}
	previous := make(map[string]int, len(candidates))
	current := make(map[string]int, len(candidates))
	prevRoots := make(map[string][]string, len(candidates))
	for _, root := range candidates {
		prevRoots[root] = scan.AliasRoots(cfg, []string{root})
	}
	for _, t := range prev {
		path := t.Path
		for _, root := range candidates {
			for _, pr := range prevRoots[root] {
				if underSkippedPath(path, []string{pr}) {
					previous[root]++
					break
				}
			}
		}
	}
	for _, t := range scanned {
		path := t.Path
		for _, root := range candidates {
			if underSkippedPath(path, []string{root}) {
				current[root]++
			}
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, root := range candidates {
		key := filepath.Clean(root)
		if !seen[key] && previous[root] > 0 && current[root] == 0 {
			out = append(out, root)
			seen[key] = true
		}
	}
	return out
}

// carryAutoStateTracks 搬自动刮削基线与无损结论；issues 是扫描重建的，
// 判成有损的条目要按留存结论补回去。
func carryAutoStateTracks(next, prev []model.Track) []model.Track {
	prevBy := trackIndex(prev)
	for i := range next {
		old, ok := prevBy[next[i].ID]
		if !ok {
			continue
		}
		no, oo := next[i].Obj(), old.Obj()
		for _, k := range []string{"auto_sig", "auto_at", "auto_try", "auto_try_sig"} {
			if v, ok := oo[k]; ok {
				no[k] = v
			}
		}
		if v, ok := oo["lossless"].(core.Obj); ok {
			no["lossless"] = v
			if core.Str(v["level"]) == "fake" {
				scan.AddIssue(no, "fake_lossless", "major", losslessIssueDetail(v), "", core.Obj{"cutoff_hz": v["cutoff_hz"]})
			}
		}
		next[i] = model.TrackFromObj(no)
	}
	return next
}

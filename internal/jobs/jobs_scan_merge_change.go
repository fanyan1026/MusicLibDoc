package jobs

// 扫描结果合并与显式变更集登记：合并全程基于 []model.Track，不做 diffDB / cloneDB，
// 只把实际变化的曲目、专辑与顶层字段登记到 ch。

import (
	"path/filepath"
	"reflect"
	"sort"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"github.com/fanyan1026/MusicLibDoc/internal/trackissue"
)

// withoutScanMark 去掉只服务于本次扫描判定的内部字段，避免它们被写进曲库：
// reused 是「签名未变、直接复用旧记录」的标记，落库后既无意义又会让每次
// 扫描结果多带一个布尔值。
func withoutScanMark(rec model.Track) model.Track {
	if !rec.HasReused() {
		return rec
	}
	c := rec.Clone()
	c.ClearReused()
	return c
}

// changeScanAlbums 只负责把旧库 album_meta 中尚未迁移到 albums 的条目补进新表。
// 扫描结果里的 Albums 只是启动时的只读快照；专辑匹配、标签编辑等接口会在扫描期间
// 通过实时写库修改 albums。若在提交时拿快照覆盖或按快照删键，就会冲掉并发手工修改、
// 复原已取消匹配的条目，或删掉扫描期间新写入的专辑元数据。
func changeScanAlbums(cur, _ *model.Library, ch *store.Change) {
	if cur == nil || ch == nil || len(cur.AlbumMeta) == 0 {
		return
	}
	for id, rec := range cur.AlbumMeta {
		if _, exists := cur.Albums[id]; exists {
			continue // 新表已有记录，保留较新的那份，不用旧表覆盖
		}
		ch.SetAlbum(id, rec)
	}
	// 旧版把专辑元数据放在 album_meta 键下；迁入 albums 后清掉旧表，避免双写/回读旧值。
	ch.DropTable("album_meta")
}

// scanLibMeta 汇总整库的顶层非表字段（stats / orphans / 未知键）。
// updated / rev 由写库路径统一覆盖，不参与比较。
func scanLibMeta(lib *model.Library) map[string]interface{} {
	out := map[string]interface{}{}
	if lib == nil {
		return out
	}
	for k, v := range lib.Extra {
		out[k] = v
	}
	if lib.Stats != nil {
		out["stats"] = lib.Stats
	}
	if lib.Orphans != nil {
		out["orphans"] = lib.Orphans
	}
	return out
}

func changeScanMeta(cur, next *model.Library, ch *store.Change) {
	curMeta := scanLibMeta(cur)
	nextMeta := scanLibMeta(next)
	for k, v := range nextMeta {
		if old, ok := curMeta[k]; !ok || !reflect.DeepEqual(old, v) {
			ch.SetMeta(k, v)
		}
	}
	for k := range curMeta {
		if _, keep := nextMeta[k]; !keep {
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
		if !t.HasCoverEmbedded() {
			continue
		}
		c := t.Clone()
		c.ClearCoverEmbedded()
		tracks[id] = c
		markScanDirty(dirty, id)
	}
}

func mergeTrackState(cur, next map[string]model.Track, startedAt int64, fileExists map[string]bool, dirty map[string]bool) {
	for id, n := range next {
		c, ok := cur[id]
		if !ok {
			continue
		}
		if copyTrackStateFields(&c, &n, []string{
			"lyric_review", "fixed_actions", "flags_at",
			"auto_sig", "auto_at", "auto_try", "auto_try_sig", "edited_at", "prev_id",
		}) {
			markScanDirty(dirty, id)
		}
		// 当前库里的旧基线可能是秒级/旧文本格式；扫描拿到的新签名已经升级时
		// 在这里同步改写，避免 mergeTrackState 把迁移结果又覆盖回旧文本。
		if migrateAutoBaselines(&n, c.Sig, n.Sig) {
			markScanDirty(dirty, id)
		}
		// 歌词变更后扫描已按正文指纹删除失效的 manual/perfect/notbilingual 等状态；
		// 只有扫描结果没有做失效判定、或扫描期间确实被用户/后台改过的记录，才允许把
		// 当前状态覆盖回去，否则旧标记会把扫描的失效判定重新复活成
		// perfect=true 但仍有 issues 的矛盾状态。flags_at 作为时间戳始终复制，
		// 失效路径也不能丢，否则后续 trackTouchedSince 会误判人工改动。
		if (!scanInvalidatedState(n, c) || trackTouchedSince(c, startedAt)) && copyTrackStateFields(&c, &n, []string{
			"manual", "perfect", "instrumental", "instrumental_by",
			"notbilingual", "verify", "compare",
		}) {
			markScanDirty(dirty, id)
		}
		if carryLrcPath(c, &n, startedAt, fileExists) {
			markScanDirty(dirty, id)
		}
		if trackTouchedSince(c, startedAt) {
			if copyTrackStateFields(&c, &n, []string{"status", "issue_count", "issues"}) {
				markScanDirty(dirty, id)
			}
		}
		if trackKeepsWhole(c, n, startedAt, fileExists) {
			kept := c.Clone()
			if migrateAutoBaselines(&kept, c.Sig, c.Sig) {
				next[id] = kept
				markScanDirty(dirty, id)
				continue
			}
			next[id] = c
			delete(dirty, id)
			continue
		}
		next[id] = n
	}
}

// copyTrackStateFields 按白名单把类型化曲目字段从 src 覆盖到 dst；
// src 没有的字段从 dst 删除，返回是否发生实际修改。语义与旧 copyFields 对齐。
func copyTrackStateFields(src, dst *model.Track, keys []string) bool {
	changed := false
	for _, k := range keys {
		switch k {
		case "manual":
			changed = copyManualState(src, dst) || changed
		case "perfect":
			if dst.Perfect != src.Perfect {
				dst.Perfect = src.Perfect
				changed = true
			}
		case "instrumental":
			if dst.Instrumental != src.Instrumental {
				dst.Instrumental = src.Instrumental
				changed = true
			}
		case "verify":
			if !verifyStateEqual(dst.Verify, src.Verify) {
				dst.SetVerify(cloneTrackVerify(src.Verify))
				changed = true
			}
		case "status":
			if dst.Status != src.Status {
				dst.Status = src.Status
				changed = true
			}
		case "issue_count":
			if dst.IssueCount != src.IssueCount {
				dst.IssueCount = src.IssueCount
				changed = true
			}
		case "issues":
			if !reflect.DeepEqual(dst.Issues, src.Issues) {
				dst.Issues = cloneTrackIssues(src.Issues)
				changed = true
			}
		case "instrumental_by":
			if dst.InstrumentalBy != src.InstrumentalBy {
				dst.InstrumentalBy = src.InstrumentalBy
				changed = true
			}
		case "notbilingual":
			if dst.NotBilingual != src.NotBilingual {
				dst.NotBilingual = src.NotBilingual
				changed = true
			}
		case "compare":
			if !reflect.DeepEqual(dst.Compare, src.Compare) {
				dst.SetCompare(src.Compare.Clone())
				changed = true
			}
		case "lyric_review":
			changed = dst.CopyLyricReviewFrom(*src) || changed
		case "fixed_actions":
			changed = copyFixedActions(src, dst) || changed
		case "flags_at":
			changed = copyInt64Field(&dst.FlagsAt, dst.HasFlagsAt, &src.FlagsAt, src.HasFlagsAt, dst.SetFlagsAt, dst.ClearFlagsAt, src.FlagsAt) || changed
		case "edited_at":
			changed = copyInt64Field(&dst.EditedAt, dst.HasEditedAt, &src.EditedAt, src.HasEditedAt, dst.SetEditedAt, dst.ClearEditedAt, src.EditedAt) || changed
		case "auto_at":
			changed = copyInt64Field(&dst.AutoAt, dst.HasAutoAt, &src.AutoAt, src.HasAutoAt, dst.SetAutoAt, dst.ClearAutoAt, src.AutoAt) || changed
		case "auto_sig":
			changed = copyStringField(dst.AutoSig, dst.HasAutoSig, src.AutoSig, src.HasAutoSig, dst.SetAutoSig, dst.ClearAutoSig, src.AutoSig) || changed
		case "auto_try":
			changed = copyIntField(&dst.AutoTry, dst.HasAutoTry, &src.AutoTry, src.HasAutoTry, dst.SetAutoTry, dst.ClearAutoTry, src.AutoTry) || changed
		case "auto_try_sig":
			changed = copyStringField(dst.AutoTrySig, dst.HasAutoTrySig, src.AutoTrySig, src.HasAutoTrySig, dst.SetAutoTrySig, dst.ClearAutoTrySig, src.AutoTrySig) || changed
		case "prev_id":
			changed = copyStringField(dst.PrevID, dst.HasPrevID, src.PrevID, src.HasPrevID, dst.SetPrevID, dst.ClearPrevID, src.PrevID) || changed
		default:
			changed = false
		}
	}
	return changed
}

func copyStringField(dstVal string, dstHas func() bool, srcVal string, srcHas func() bool,
	set func(string), clear func(), next string) bool {
	if !srcHas() {
		if dstHas() {
			clear()
			return true
		}
		return false
	}
	if dstHas() && dstVal == next {
		return false
	}
	set(next)
	return true
}

func copyInt64Field(dstVal *int64, dstHas func() bool, srcVal *int64, srcHas func() bool,
	set func(int64), clear func(), next int64) bool {
	if !srcHas() {
		if dstHas() {
			clear()
			return true
		}
		return false
	}
	if dstHas() && *dstVal == next {
		return false
	}
	set(next)
	return true
}

func copyIntField(dstVal *int, dstHas func() bool, srcVal *int, srcHas func() bool,
	set func(int), clear func(), next int) bool {
	if !srcHas() {
		if dstHas() {
			clear()
			return true
		}
		return false
	}
	if dstHas() && *dstVal == next {
		return false
	}
	set(next)
	return true
}

func copyFixedActions(src, dst *model.Track) bool {
	if !src.HasFixedActions() {
		if dst.HasFixedActions() {
			dst.ClearFixedActions()
			return true
		}
		return false
	}
	if dst.HasFixedActions() && reflect.DeepEqual(dst.FixedActions, src.FixedActions) {
		return false
	}
	if src.FixedActions == nil {
		dst.SetFixedActions(nil)
	} else {
		dst.SetFixedActions(model.CloneValue(src.FixedActions).([]any))
	}
	return true
}

func copyManualState(src, dst *model.Track) bool {
	if src.ManualState != nil {
		changed := !reflect.DeepEqual(dst.ManualState, src.ManualState) || dst.Manual != src.Manual
		dst.ManualState = src.ManualState.Clone()
		dst.Manual = src.Manual
		return changed
	}
	if src.Manual {
		changed := dst.ManualState != nil || !dst.Manual
		dst.ManualState = nil
		dst.Manual = true
		return changed
	}
	changed := dst.ManualState != nil || dst.Manual
	dst.ManualState = nil
	dst.Manual = false
	return changed
}

func verifyStateEqual(a, b *model.TrackVerify) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return reflect.DeepEqual(*a, *b)
}

func cloneTrackVerify(v *model.TrackVerify) *model.TrackVerify {
	if v == nil {
		return nil
	}
	return v.Clone()
}

func cloneTrackIssues(in []model.Issue) []model.Issue {
	if in == nil {
		return nil
	}
	out := make([]model.Issue, len(in))
	for i, is := range in {
		out[i] = is.Clone()
	}
	return out
}

func manualFlagInMap(rec model.Track, key string) bool {
	return rec.ManualState != nil && rec.ManualState.Flag(key)
}

// scanInvalidatedState 判断扫描结果是否按歌词指纹清掉了人工标记：
// 只有当前确实为有效标记、扫描结果却不再有效时才认定失效；说明字段是失效时
// 写的提示，不能单独作为依据（重新标记后可能残留旧说明，不能误判失效）。
func scanInvalidatedState(nt, ct model.Track) bool {
	if (ct.Perfect || manualFlagInMap(ct, "perfect")) && !nt.Perfect {
		return true
	}
	if (ct.NotBilingual || manualFlagInMap(ct, "notbilingual")) &&
		!nt.NotBilingual {
		return true
	}
	return false
}

func carryRenamedTracks(cur, next map[string]model.Track, startedAt int64, fileExists map[string]bool) {
	missingNew := scanHasMissingNew(next, cur, fileExists)
	for id, c := range cur {
		if !trackTouchedSince(c, startedAt) {
			continue
		}
		if _, exists := next[id]; exists {
			continue
		}
		if p := c.Path; p != "" && c.PrevID == "" {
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
		if !underSkippedPath(c.Path, skipped) {
			continue
		}
		next = append(next, c)
		have[id] = c
		kept++
	}
	return next, kept
}

// carryAutoStateTracks 搬自动刮削基线与无损结论；issues 是扫描重建的，
// 判成有损的条目要按留存结论补回去。aliasCarried 是「新 ID → 旧别名 ID」，
// 别名迁移后新记录按旧 ID 找回留存状态，避免无损结论在路径迁移时丢失。
// dirty 记录本函数实际改动的曲目，保证补回的 issues/status 能落库；人工
// perfect 标记仍在时必须压住 fake_lossless，不能在这里绕过 ApplyManual。
func carryAutoStateTracks(next, prev []model.Track, aliasCarried map[string]string, dirty map[string]bool) []model.Track {
	prevBy := trackIndex(prev)
	for i := range next {
		id := next[i].ID
		old, ok := prevBy[id]
		if !ok && len(aliasCarried) > 0 {
			if oldID := aliasCarried[id]; oldID != "" {
				old, ok = prevBy[oldID]
			}
		}
		if !ok {
			continue
		}
		n := next[i]
		changed := false
		if old.HasAutoSig() && (!n.HasAutoSig() || n.AutoSig != old.AutoSig) {
			n.SetAutoSig(old.AutoSig)
			changed = true
		}
		if old.HasAutoAt() && (!n.HasAutoAt() || n.AutoAt != old.AutoAt) {
			n.SetAutoAt(old.AutoAt)
			changed = true
		}
		if old.HasAutoTry() && (!n.HasAutoTry() || n.AutoTry != old.AutoTry) {
			n.SetAutoTry(old.AutoTry)
			changed = true
		}
		if old.HasAutoTrySig() && (!n.HasAutoTrySig() || n.AutoTrySig != old.AutoTrySig) {
			n.SetAutoTrySig(old.AutoTrySig)
			changed = true
		}
		// 旧秒级签名/旧文本基线迁移到新签名的规范键；只在签名等价时改写，
		// 文件真的变了仍保留旧基线，让变更后的曲目正常进入自动刮削。
		if migrateAutoBaselines(&n, old.Sig, n.Sig) {
			changed = true
		}
		if info := old.Lossless; info != nil {
			carried := info.Clone()
			if !reflect.DeepEqual(n.Lossless, carried) {
				n.SetLossless(carried)
				changed = true
			}
			if carried.Level == "fake" {
				if n.Perfect {
					if trackHasIssueCode(n, "fake_lossless") {
						trackissue.Drop(&n, "fake_lossless")
						changed = true
					}
				} else if !trackHasIssueCodeDetail(n, "fake_lossless", carried.IssueDetail()) {
					trackissue.Add(&n, "fake_lossless", "major", carried.IssueDetail(), "", model.NoteParams{"cutoff_hz": carried.CutoffHz})
					changed = true
				}
			}
		}
		if !changed {
			continue
		}
		trackissue.RecomputeStatus(&n)
		next[i] = n
		if dirty != nil {
			dirty[next[i].ID] = true
		}
	}
	return next
}

func trackHasIssueCode(rec model.Track, code string) bool {
	for _, it := range trackissue.List(rec) {
		if it.Code == code {
			return true
		}
	}
	return false
}

func trackHasIssueCodeDetail(rec model.Track, code, detail string) bool {
	for _, it := range trackissue.List(rec) {
		if it.Code == code && it.Detail == detail {
			return true
		}
	}
	return false
}

// recomputeScanStats 用最终曲目列表回写扫描统计中受保留旧记录/回填结论影响的
// 派生计数；audio/lrc/reused/checked/skipped/cover_failed/full/removed 等扫描
// 过程计数保持原义，由扫描层与 buildDB 维护。
func recomputeScanStats(stats map[string]any, tracks []model.Track) {
	if stats == nil {
		return
	}
	paired, missing, bad, warn, instrumental := 0, 0, 0, 0, 0
	for _, t := range tracks {
		if t.LrcPath != "" {
			paired++
		} else if !t.Instrumental {
			missing++
		}
		switch t.Status {
		case "bad":
			bad++
		case "warn":
			warn++
		}
		if t.Instrumental {
			instrumental++
		}
	}
	stats["paired"] = paired
	stats["missing"] = missing
	stats["bad"] = bad
	stats["warn"] = warn
	stats["instrumental"] = instrumental
}

// suspiciousEmptyRoots 是别名感知的可疑空根判定：「上次有曲目、本次却是 0 首」
// 的根必须被点名保留，避免存储池掉线被当成用户删除了全部文件。旧库可能把同一
// 真实目录记在软链路径下，统计上次曲目时要展开别名；本次扫描结果按规范主根统计。
func suspiciousEmptyRoots(cfg scan.Config, roots []string, prev, scanned []model.Track, badRoots []string) []string {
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

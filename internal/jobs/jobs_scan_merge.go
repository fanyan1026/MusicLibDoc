package jobs

// 扫描结果合并：空扫描保护、可疑空根判定、跳过目录保留与逐首合并。
import (
	"os"
	"path/filepath"
	"reflect"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// EmptyScanBlocked 判断本次扫描是否该被「空扫描保护」拦下：一首都没扫到、
// 但原曲库非空，通常意味着挂载空 / 排除规则过严 / 存储池内容未同步，
// 此时绝不能用空结果替换整库，否则曲目、人工标记与歌词关联全部丢失。
func EmptyScanBlocked(found, previous int) bool {
	return found == 0 && previous > 0
}

// SuspiciousEmptyRootsWithAliases 是 SuspiciousEmptyRoots 的别名感知版本：
// 旧库可能把同一真实目录记在软链路径下，判断「上次有曲目、本次为空」时必须
// 同时统计这些别名；本次扫描结果仍按规范主根统计，避免别名导致永远非空。
func SuspiciousEmptyRootsWithAliases(cfg core.Obj, roots []string, prevTracks core.Obj, scanned []core.Obj, badRoots []string) []string {
	candidates := WatchRemovalRoots(roots, badRoots)
	if len(candidates) == 0 || len(prevTracks) == 0 {
		return nil
	}
	previous := make(map[string]int, len(candidates))
	current := make(map[string]int, len(candidates))
	prevRoots := make(map[string][]string, len(candidates))
	for _, root := range candidates {
		prevRoots[root] = scan.AliasRoots(cfg, []string{root})
	}
	for _, tv := range prevTracks {
		t, _ := tv.(core.Obj)
		if t == nil {
			continue
		}
		path := core.Str(t["path"])
		for _, root := range candidates {
			for _, pr := range prevRoots[root] {
				if UnderSkippedPath(path, []string{pr}) {
					previous[root]++
					break
				}
			}
		}
	}
	for _, t := range scanned {
		path := core.Str(t["path"])
		for _, root := range candidates {
			if UnderSkippedPath(path, []string{root}) {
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

// CanonicalTopRoots 把配置根整理成空根保护使用的候选路径：普通嵌套子根
// 保留自己的路径，便于发现「某个子根变空」；软链别名映射到主根，避免拿
// 别名路径和本次扫描结果比较时永远判空。
func CanonicalTopRoots(cfg core.Obj, roots []string) []string {
	out := make([]string, 0, len(roots))
	seen := map[string]bool{}
	add := func(p string) {
		clean := filepath.Clean(p)
		if clean == "" || seen[clean] {
			return
		}
		seen[clean] = true
		out = append(out, clean)
	}
	for _, root := range roots {
		candidate := filepath.Clean(root)
		canonical := scan.CanonicalRoots(cfg, []string{root})
		if len(canonical) == 1 && !UnderSkippedPath(candidate, canonical) {
			candidate = canonical[0]
		}
		add(candidate)
	}
	return out
}

// PreserveSkippedRecords 把先前记录中「路径落在本次跳过目录下、且新扫描结果
// 里没有」的曲目复制回 tmap，返回保留条数。跳过的目录读不了不代表文件没了。
func PreserveSkippedRecords(prev, tmap map[string]interface{}, skipped []string) int {
	kept := 0
	for id, tv := range prev {
		if _, ok := tmap[id]; ok {
			continue
		}
		ct, _ := tv.(core.Obj)
		if ct == nil || !UnderSkippedPath(core.Str(ct["path"]), skipped) {
			continue
		}
		tmap[id] = core.CopyObj(ct)
		kept++
	}
	return kept
}

func UnderSkippedPath(path string, skipped []string) bool {
	return scan.UnderSkipped(path, skipped)
}

// mergeScanWithCurrentFiles 是合并的实现；dirty 非空时记录需要写回 SQLite 的
// 曲目 ID（由显式变更集路径传入）。
func mergeScanWithCurrentFiles(cur, next core.Obj, startedAt int64, fileExists map[string]bool, dirty map[string]bool) {
	curTracks := store.DbTracks(cur)
	nextTracks := store.DbTracks(next)
	// 旧库 cover_embedded 存 base64 膨胀 JSON；合并结果里一律不带（封面数据已在
	// scan.FlushEmbeddedCovers 落地文件，track 只保留 cover_embedded_path），避免
	// Marshal 峰值内存爆高（已知用户 8GB+）。
	//
	// 只清理 next：cur 是「当前库」的活对象，也是差集计算的旧值，一个字节都不能
	// 改。以前连 cur 一起清，等于把 prev 也改成「没有 cover_embedded」，diffDB 就
	// 认为该行没变化，SQLite 里的旧封面字段永远清不掉；写盘失败时内存也已经被
	// 提前改过，违反「失败不改内存」。
	stripEmbeddedCovers(nextTracks, dirty)
	mergeTrackState(curTracks, nextTracks, startedAt, fileExists, dirty)
	carryRenamedTracks(curTracks, nextTracks, startedAt, fileExists)
	// 合并过程中会把当前记录整份复制进来（改名/扫描后改写/keepWhole），
	// 这些副本同样可能带回 cover_embedded，收尾时统一清掉。
	stripEmbeddedCovers(nextTracks, dirty)
	dropMissingNewTracks(curTracks, nextTracks, fileExists)
	mergeAlbumMeta(cur, next)
}

func markScanDirty(dirty map[string]bool, id string) {
	if dirty != nil && id != "" {
		dirty[id] = true
	}
}

// stripEmbeddedCovers 原地去掉 tracks 里的 base64 封面字段（写时复制，不改原对象）。
// 注意：绝不能对 cur 调用，理由见调用点注释。
func stripEmbeddedCovers(tracks map[string]interface{}, dirty map[string]bool) {
	for id, v := range tracks {
		o, ok := v.(core.Obj)
		if !ok {
			continue
		}
		if _, has := o["cover_embedded"]; has {
			c := core.CopyObj(o)
			delete(c, "cover_embedded")
			tracks[id] = c
			markScanDirty(dirty, id)
		}
	}
}

// mergeTrackState 逐首把「扫描期间人工/后台补充的状态」从当前记录搬到扫描结果。
func mergeTrackState(curTracks, nextTracks map[string]interface{}, startedAt int64, fileExists map[string]bool, dirty map[string]bool) {
	for id, nv := range nextTracks {
		nt, ok := nv.(core.Obj)
		if !ok {
			continue
		}
		ct, ok := curTracks[id].(core.Obj)
		if !ok {
			continue
		}
		// 这些字段代表人工/后台对曲目状态的补充，扫描不应覆盖。
		if copyFields(ct, nt, []string{
			"manual", "perfect", "instrumental", "instrumental_by", "flags_at",
			"notbilingual", "verify", "compare", "lyric_review", "fixed_actions",
			"auto_sig", "auto_at", "auto_try", "auto_try_sig", "edited_at", "prev_id",
		}) {
			markScanDirty(dirty, id)
		}
		if carryLrcPath(ct, nt, startedAt, fileExists) {
			markScanDirty(dirty, id)
		}
		// 用户在扫描开始后做过标记/核对，当前状态比扫描快照新，连同问题列表一起保留。
		if trackTouchedSince(ct, startedAt) {
			if copyFields(ct, nt, []string{"status", "issue_count", "issues"}) {
				markScanDirty(dirty, id)
			}
		}
		// 文件在扫描开始后被当前任务改写并复检时，当前记录的标签、封面、
		// 签名和歌词状态整体比旧扫描结果新，不能只保留少数字段。
		if trackKeepsWhole(ct, nt, startedAt, fileExists) {
			nextTracks[id] = core.CopyObj(ct)
			if dirty != nil {
				delete(dirty, id)
			}
		}
	}
}

// copyFields 按白名单把 src 的字段覆盖到 dst；src 没有的字段要从 dst 删掉，
// 否则扫描结果里的旧值会留在记录上。返回是否发生了实际修改。
func copyFields(src, dst core.Obj, keys []string) bool {
	changed := false
	for _, k := range keys {
		sv, exists := src[k]
		dv, had := dst[k]
		if exists {
			if !had || !reflect.DeepEqual(sv, dv) {
				changed = true
			}
			dst[k] = sv
			continue
		}
		if had {
			delete(dst, k)
			changed = true
		}
	}
	return changed
}

// carryLrcPath 决定歌词路径取当前记录还是扫描结果，返回是否修改了 dst。
// 扫描期间新写入的 .lrc 不能因为扫描枚举发生在它创建之前就被判成缺失。
// 但扫描也可能发现了当前记录还没登记的歌词文件，所以谁优先要看当前记录
// 是否在扫描开始后真的被歌词写入动作更新过：更新过则当前路径优先，
// 否则让扫描结果里的现存路径优先，最后才回退到当前路径。
func carryLrcPath(ct, nt core.Obj, startedAt int64, fileExists map[string]bool) bool {
	lp := core.Str(ct["lrc_path"])
	np := core.Str(nt["lrc_path"])
	if lp == "" || lp == np {
		return false
	}
	// fileExists 由扫描任务在写锁外预查；nil 时保留旧行为（直接 stat），
	// 仅用于测试。预查表里没有的当前路径，只有扫描开始后被编辑过才认为
	// 存在：这类路径是快照之后新写入的，不能再回锁内补 stat。
	curExists, checked := knownFilePresent(lp, fileExists)
	if !checked {
		curExists = int64(core.NumOr(ct["edited_at"], 0)) >= startedAt
	}
	keepCurrent := curExists && int64(core.NumOr(ct["edited_at"], 0)) >= startedAt
	if !keepCurrent {
		if np != "" {
			if ex, ok := knownFilePresent(np, fileExists); ok && !ex && curExists {
				keepCurrent = true
			}
		} else if curExists {
			keepCurrent = true
		}
	}
	if keepCurrent {
		if core.Str(nt["lrc_path"]) == lp && core.Str(nt["lrc_name"]) == core.LrcNameOf(lp) {
			return false
		}
		nt["lrc_path"] = lp
		nt["lrc_name"] = core.LrcNameOf(lp)
		return true
	}
	return false
}

// trackKeepsWhole 判断当前记录是否整份覆盖扫描结果：文件在扫描开始后被
// 当前任务改写（edited_at 达标），且它的歌词路径没有变成「预查为不存在」。
func trackKeepsWhole(ct, nt core.Obj, startedAt int64, fileExists map[string]bool) bool {
	if int64(core.NumOr(ct["edited_at"], 0)) < startedAt {
		return false
	}
	lp, np := core.Str(ct["lrc_path"]), core.Str(nt["lrc_path"])
	if lp == "" || lp == np {
		return true
	}
	ex, checked := knownFilePresent(lp, fileExists)
	return !checked || ex
}

// knownFilePresent 查预查表：第二个返回值为 false 表示这条路径没被预取
// （调用方按自己的语义兜底）。fileExists 为 nil 时直接 stat，仅测试用。
func knownFilePresent(p string, fileExists map[string]bool) (bool, bool) {
	if fileExists == nil {
		return regularFileExists(p), true
	}
	v, ok := fileExists[p]
	return v, ok
}

// carryRenamedTracks 处理扫描期间改名：新 ID 不在扫描结果里，必须保留；
// 旧路径已不存在时删除对应旧 ID，避免同一次改名变成两份曲目。
//
// 但「任务碰过 + 文件不存在」也可能是扫描期间被别的任务删掉的幽灵。
// 判据是「扫描结果里是否有一条即将因路径不存在被删掉的同名新记录」：
// 改名必然一进一出；纯粹消失的旧记录没有配对者，不该补录。
func carryRenamedTracks(curTracks, nextTracks map[string]interface{}, startedAt int64, fileExists map[string]bool) {
	missingNew := scanHasMissingNew(nextTracks, curTracks, fileExists)
	for id, cv := range curTracks {
		ct, ok := cv.(core.Obj)
		if !ok || !trackTouchedSince(ct, startedAt) {
			continue
		}
		if _, exists := nextTracks[id]; exists {
			continue
		}
		// 任务碰过的记录不一定是「改名后的新记录」：也可能是扫描期间被
		// 改写、但文件已被别的进程删掉的幽灵。文件不在了就不补录，
		// 免得它留到下次扫描、把 removed 统计压成 0。
		// 带 prev_id 的才是改名产生的新记录，路径一定有对应文件；
		// 其余没有 prev_id 的必须确认文件真的在，才补录。
		if p := core.Str(ct["path"]); p != "" && core.Str(ct["prev_id"]) == "" {
			ex, checked := knownFilePresent(p, fileExists)
			if !checked {
				ex = regularFileExists(p)
			}
			if !ex && !missingNew {
				continue
			}
		}
		nextTracks[id] = core.CopyObj(ct)
	}
}

// scanHasMissingNew 扫描结果里是否已有「不在当前库、且文件不存在」的记录。
func scanHasMissingNew(nextTracks, curTracks map[string]interface{}, fileExists map[string]bool) bool {
	for id, nv := range nextTracks {
		if _, exists := curTracks[id]; exists {
			continue
		}
		nt, ok := nv.(core.Obj)
		if !ok {
			continue
		}
		ex, checked := knownFilePresent(core.Str(nt["path"]), fileExists)
		if checked && !ex {
			return true
		}
	}
	return false
}

// dropMissingNewTracks 删掉扫描新发现、但文件已经不在的曲目（避免幽灵入库）。
func dropMissingNewTracks(curTracks, nextTracks map[string]interface{}, fileExists map[string]bool) {
	for id, nv := range nextTracks {
		if _, exists := curTracks[id]; exists {
			continue
		}
		nt, ok := nv.(core.Obj)
		if !ok {
			continue
		}
		// 预查表里没有的路径按「存在」处理：这里删记录是破坏性的，
		// 宁可少删也不能把没查过的路径当缺失。
		if ex, checked := knownFilePresent(core.Str(nt["path"]), fileExists); checked && !ex {
			delete(nextTracks, id)
		}
	}
}

// mergeAlbumMeta 专辑元数据按键合并：扫描快照里的老值不能被写回，当前库里的
// 手工匹配优先。
func mergeAlbumMeta(cur, next core.Obj) {
	curAlbums, _ := cur["albums"].(core.Obj)
	if len(curAlbums) == 0 {
		if legacy, ok := cur["album_meta"].(core.Obj); ok && len(legacy) > 0 {
			curAlbums = legacy
		}
	}
	nextAlbums, _ := next["albums"].(core.Obj)
	if nextAlbums == nil {
		nextAlbums = core.Obj{}
	}
	for k, v := range curAlbums {
		nextAlbums[k] = v
	}
	next["albums"] = nextAlbums
}

func trackTouchedSince(rec core.Obj, since int64) bool {
	if since <= 0 {
		return false
	}
	if int64(core.NumOr(rec["flags_at"], 0)) >= since || int64(core.NumOr(rec["edited_at"], 0)) >= since {
		return true
	}
	for _, k := range []string{"verify", "compare"} {
		if v, ok := rec[k].(core.Obj); ok && int64(core.NumOr(v["at"], 0)) >= since {
			return true
		}
	}
	return false
}

func regularFileExists(path string) bool {
	if path == "" {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

// CurrentLrcPaths 在短读锁内只提取 extra 中涉及的当前曲目歌词路径，
// 替代扫描提交前 dbSnapshot() 的整库深拷贝；锁外再做文件存在性检查。
func CurrentLrcPaths(extra core.Obj) map[string]string {
	nextTracks := store.DbTracks(extra)
	out := make(map[string]string, len(nextTracks))
	store.DbRead(func(db core.Obj) {
		curTracks := store.DbTracks(db)
		for id := range nextTracks {
			if ct, ok := curTracks[id].(core.Obj); ok {
				out[id] = core.Str(ct["lrc_path"])
			}
		}
	})
	return out
}

func lrcPathExistsFromPaths(curLrc map[string]string, extra core.Obj, cancelled func() bool) (map[string]bool, bool) {
	out := map[string]bool{}
	if extra == nil {
		return out, true
	}
	nextTracks := store.DbTracks(extra)
	check := func(p string) bool {
		if p == "" {
			return true
		}
		if cancelled != nil && cancelled() {
			return false
		}
		if _, seen := out[p]; !seen {
			out[p] = regularFileExists(p)
		}
		return true
	}
	for id, nv := range nextTracks {
		nt, ok := nv.(core.Obj)
		if !ok {
			continue
		}
		lp, existed := curLrc[id]
		if !existed {
			// 当前库已没有旧 ID，可能是扫描期间改名或文件被删除；
			// 预查旧音频路径供合并阶段区分，避免旧记录复活。
			if !check(core.Str(nt["path"])) {
				return nil, false
			}
			continue
		}
		np := core.Str(nt["lrc_path"])
		if lp == "" || lp == np {
			continue
		}
		if !check(lp) {
			return nil, false
		}
		if !check(np) {
			return nil, false
		}
	}
	return out, true
}

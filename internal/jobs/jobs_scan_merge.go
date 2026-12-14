package jobs

// 扫描结果合并：空扫描保护、可疑空根判定、跳过目录保留与逐首合并。
import (
	"os"
	"path/filepath"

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

// SuspiciousEmptyRoots 找出「上次有曲目、本次却一首都没有」的音乐根。
// NAS 存储池掉线时挂载点可能仍是可读的空目录，不会进入 BadRoots；这种根下
// 的旧记录必须保留，不能当成用户已经删除全部文件。普通子目录不在此列，
// 由调用方只传本次完整覆盖的顶层音乐根，避免局部增量扫描误判整根为空。
func SuspiciousEmptyRoots(roots []string, prevTracks core.Obj, scanned []core.Obj, badRoots []string) []string {
	candidates := WatchRemovalRoots(roots, badRoots)
	if len(candidates) == 0 || len(prevTracks) == 0 {
		return nil
	}
	previous := make(map[string]int, len(candidates))
	current := make(map[string]int, len(candidates))
	for _, tv := range prevTracks {
		t, _ := tv.(core.Obj)
		if t == nil {
			continue
		}
		path := core.Str(t["path"])
		for _, root := range candidates {
			if UnderSkippedPath(path, []string{root}) {
				previous[root]++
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

// MergeScanWithCurrent 在扫描结果落盘前，把扫描期间用户通过 HTTP 做的手工
// 修改合并进新曲库。扫描本身耗时，如果直接整库替换，这段时间内保存的专辑
// 匹配、人工标记、核对结论会被扫描开始时的旧快照覆盖。
//
// 这个版本保留给测试和没有预取文件状态的调用方：路径判断会直接 stat。
// 生产扫描走 MergeScanWithCurrentFiles，文件存在性在写锁外预取。
func MergeScanWithCurrent(cur, next core.Obj, startedAt int64) {
	MergeScanWithCurrentFiles(cur, next, startedAt, nil)
}

// MergeScanWithCurrentFiles 与上一版本相同，但 current 侧歌词路径是否存在由
// precomputed 提供。ReplaceDBWithMerge 在写锁内调用本函数，NAS 上逐首 stat
// 会卡住 /api/status 和列表读取，所以生产扫描必须在拿锁前把路径状态查好。
func MergeScanWithCurrentFiles(cur, next core.Obj, startedAt int64, fileExists map[string]bool) {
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
	for id, v := range nextTracks {
		if o, ok := v.(core.Obj); ok {
			if _, has := o["cover_embedded"]; has {
				c := core.CopyObj(o)
				delete(c, "cover_embedded")
				nextTracks[id] = c
			}
		}
	}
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
		for _, k := range []string{
			"manual", "perfect", "instrumental", "instrumental_by", "flags_at",
			"notbilingual", "verify", "compare", "lyric_review", "fixed_actions",
			"auto_sig", "auto_at", "auto_try", "auto_try_sig", "edited_at", "prev_id",
		} {
			if v, exists := ct[k]; exists {
				nt[k] = v
			} else {
				delete(nt, k)
			}
		}
		// 扫描期间新写入的 .lrc 不能因为扫描枚举发生在它创建之前就被判成缺失。
		// 但扫描也可能发现了当前记录还没登记的歌词文件，所以谁优先要看当前记录
		// 是否在扫描开始后真的被歌词写入动作更新过：更新过则当前路径优先，
		// 否则让扫描结果里的现存路径优先，最后才回退到当前路径。
		lp := core.Str(ct["lrc_path"])
		np := core.Str(nt["lrc_path"])
		if lp != "" && lp != np {
			// fileExists 由扫描任务在写锁外预查；nil 时保留旧行为（直接 stat），
			// 仅用于测试。预查表里没有的当前路径，只有扫描开始后被编辑过才认为
			// 存在：这类路径是快照之后新写入的，不能再回锁内补 stat。
			curExists := false
			if fileExists != nil {
				if v, ok := fileExists[lp]; ok {
					curExists = v
				} else {
					curExists = int64(core.NumOr(ct["edited_at"], 0)) >= startedAt
				}
			} else {
				curExists = regularFileExists(lp)
			}
			keepCurrent := curExists && int64(core.NumOr(ct["edited_at"], 0)) >= startedAt
			if !keepCurrent {
				if np != "" {
					nextExists := true
					if fileExists != nil {
						if v, ok := fileExists[np]; ok {
							nextExists = v
						}
					} else {
						nextExists = regularFileExists(np)
					}
					if !nextExists && curExists {
						keepCurrent = true
					}
				} else if curExists {
					keepCurrent = true
				}
			}
			if keepCurrent {
				nt["lrc_path"] = lp
				nt["lrc_name"] = core.LrcNameOf(lp)
			}
		}
		// 用户在扫描开始后做过标记/核对，当前状态比扫描快照新，连同问题列表一起保留。
		if trackTouchedSince(ct, startedAt) {
			for _, k := range []string{"status", "issue_count", "issues"} {
				if v, exists := ct[k]; exists {
					nt[k] = v
				} else {
					delete(nt, k)
				}
			}
		}
		// 文件在扫描开始后被当前任务改写并复检时，当前记录的标签、封面、
		// 签名和歌词状态整体比旧扫描结果新，不能只保留少数字段。
		if int64(core.NumOr(ct["edited_at"], 0)) >= startedAt {
			keepWhole := true
			if lp, np := core.Str(ct["lrc_path"]), core.Str(nt["lrc_path"]); lp != "" && lp != np {
				if fileExists != nil {
					if exists, checked := fileExists[lp]; checked && !exists {
						keepWhole = false
					}
				} else if !regularFileExists(lp) {
					keepWhole = false
				}
			}
			if keepWhole {
				nextTracks[id] = CopyObj(ct)
			}
		}
	}
	// 扫描期间改名后的新 ID 不在扫描结果里，必须保留当前新记录；旧路径
	// 已不存在时删除对应旧 ID，避免同一次改名变成两份曲目。
	//
	// 但「任务碰过 + 文件不存在」也可能是扫描期间被别的任务删掉的幽灵。
	// 判据是「扫描结果里是否有一条即将因路径不存在被删掉的同名新记录」：
	// 改名必然一进一出；纯粹消失的旧记录没有配对者，不该补录。
	missingNew := false
	for id, nv := range nextTracks {
		if _, exists := curTracks[id]; exists {
			continue
		}
		nt, ok := nv.(core.Obj)
		if !ok {
			continue
		}
		p := core.Str(nt["path"])
		exists := true
		if fileExists != nil {
			if v, checked := fileExists[p]; checked {
				exists = v
			}
		} else {
			exists = regularFileExists(p)
		}
		if !exists {
			missingNew = true
			break
		}
	}
	for id, cv := range curTracks {
		ct, ok := cv.(core.Obj)
		if !ok || !trackTouchedSince(ct, startedAt) {
			continue
		}
		if _, exists := nextTracks[id]; !exists {
			// 任务碰过的记录不一定是「改名后的新记录」：也可能是扫描期间被
			// 改写、但文件已被别的进程删掉的幽灵。文件不在了就不补录，
			// 免得它留到下次扫描、把 removed 统计压成 0。
			// 带 prev_id 的才是改名产生的新记录，路径一定有对应文件；
			// 其余没有 prev_id 的必须确认文件真的在，才补录。
			if p := core.Str(ct["path"]); p != "" && core.Str(ct["prev_id"]) == "" {
				ok := false
				if fileExists != nil {
					if v, checked := fileExists[p]; checked {
						ok = v
					} else {
						ok = regularFileExists(p)
					}
				} else {
					ok = regularFileExists(p)
				}
				if !ok && !missingNew {
					continue
				}
			}
			nextTracks[id] = CopyObj(ct)
		}
	}
	// 合并过程中会把当前记录整份复制进来（改名/扫描后改写/keepWhole），
	// 这些副本同样可能带回 cover_embedded，收尾时统一清掉。
	for id, v := range nextTracks {
		if o, ok := v.(core.Obj); ok {
			if _, has := o["cover_embedded"]; has {
				c := core.CopyObj(o)
				delete(c, "cover_embedded")
				nextTracks[id] = c
			}
		}
	}
	for id, nv := range nextTracks {
		if _, exists := curTracks[id]; exists {
			continue
		}
		nt, ok := nv.(core.Obj)
		if !ok {
			continue
		}
		path := core.Str(nt["path"])
		exists := true
		if fileExists != nil {
			if v, checked := fileExists[path]; checked {
				exists = v
			}
		} else {
			exists = regularFileExists(path)
		}
		if !exists {
			delete(nextTracks, id)
		}
	}
	// 专辑元数据按键合并：扫描快照里的老值不能被写回，当前库里的手工匹配优先。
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

// LrcPathExists 在写锁外为“路径发生变化”的曲目预查歌词文件是否存在。
// ReplaceDBWithMerge 的合并回调持写锁运行，不能在回调里逐首 stat NAS 路径。
//
// 只查 lp != np 的曲目：路径没变时合并逻辑根本不会读取预查表，全量 stat
// 会让增量扫描凭空多出约 2N 次 NAS I/O。cancelled 在每个路径检查前调用，
// 用户取消后不再继续把几千次 stat 跑完。
func LrcPathExists(snap core.Obj, extra core.Obj, cancelled func() bool) (map[string]bool, bool) {
	out := map[string]bool{}
	if extra == nil {
		return out, true
	}
	curTracks := store.DbTracks(snap)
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
		ct, ok := curTracks[id].(core.Obj)
		if !ok {
			// 当前库已没有旧 ID，可能是扫描期间改名或文件被删除；
			// 预查旧音频路径供合并阶段区分，避免旧记录复活。
			if !check(core.Str(nt["path"])) {
				return nil, false
			}
			continue
		}
		lp := core.Str(ct["lrc_path"])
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

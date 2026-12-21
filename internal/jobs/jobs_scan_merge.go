package jobs

// 扫描结果合并的公共辅助：空扫描保护、根路径归一、跳过目录判断与逐首字段合并。
// 合并主流程在 jobs_scan_merge_change.go（基于 []model.Track）。
import (
	"os"
	"path/filepath"
	"reflect"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// emptyScanBlocked 判断本次扫描是否该被「空扫描保护」拦下：一首都没扫到、
// 但原曲库非空，通常意味着挂载空 / 排除规则过严 / 存储池内容未同步，
// 此时绝不能用空结果替换整库，否则曲目、人工标记与歌词关联全部丢失。
func emptyScanBlocked(found, previous int) bool {
	return found == 0 && previous > 0
}

// canonicalTopRoots 把配置根整理成空根保护使用的候选路径：普通嵌套子根
// 保留自己的路径，便于发现「某个子根变空」；软链别名映射到主根，避免拿
// 别名路径和本次扫描结果比较时永远判空。
func canonicalTopRoots(cfg core.Obj, roots []string) []string {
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
		if len(canonical) == 1 && !underSkippedPath(candidate, canonical) {
			candidate = canonical[0]
		}
		add(candidate)
	}
	return out
}

func underSkippedPath(path string, skipped []string) bool {
	return scan.UnderSkipped(path, skipped)
}

func markScanDirty(dirty map[string]bool, id string) {
	if dirty != nil && id != "" {
		dirty[id] = true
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

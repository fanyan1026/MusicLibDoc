package scan

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

var WalkFiles = filepath.Walk

// skippedDir 记录遍历中因权限等原因读不了、被跳过的子目录/文件。
// 单个子目录不可访问不应拖垮整个音乐根目录：直接跳过并把路径和原因写进
// 日志，让用户能自己看到是哪几个目录需要修权限。
type skippedDir struct {
	path string
	err  string
}

func iterFiles(root string, skipHidden bool, excludes map[string]bool, stop func() bool) ([]string, []skippedDir, error) {
	var out []string
	var skipped []skippedDir
	rootClean := filepath.Clean(root)
	err := WalkFiles(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			// 根目录本身读不了：交回上层记入 BadRoots（保护不丢）。
			if filepath.Clean(p) == rootClean {
				return err
			}
			// 子目录/文件读不了：记下并跳过，不让一个坏目录拖垮整棵树。
			skipped = append(skipped, skippedDir{path: p, err: err.Error()})
			if info != nil && info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if stop != nil && stop() {
			return filepath.SkipAll
		}
		name := info.Name()
		if info.IsDir() {
			if filepath.Clean(p) == rootClean {
				return nil
			}
			// 隐藏目录无条件跳过：.acltest / .git / 系统临时目录这类不该进曲库，
			// 也不该因为读不了就把整棵扫描判失败（skip_hidden 只管隐藏文件）。
			if strings.HasPrefix(name, ".") || excludes[name] {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") {
			// 写入事务的留底文件（.名字.mltx-xxxx）在进程崩溃时会残留；隐藏文件
			// 不参与扫描，随手清掉超过 1 小时的，避免长期占空间，也避开正在写的。
			// 只清 txwrite 的精确留底名 .原名.mltx-<12 位十六进制>；
			// 以前用 strings.Contains(name, ".mltx-")，连 .mltx-notes 这种
			// 名字里只是恰好含该片段的隐藏文件也会被删。
			if store.IsTxStageName(name) && time.Since(info.ModTime()) > time.Hour {
				_ = os.Remove(p)
			}
			if skipHidden {
				return nil
			}
		}
		out = append(out, p)
		return nil
	})
	return out, skipped, err
}

// UnderSkipped 判断路径是否落在本次扫描跳过的目录里。
// 跳过的目录下「没扫到」不等于「已删除」，合并曲库时必须保留旧记录。
func UnderSkipped(path string, skipped []string) bool {
	if path == "" || len(skipped) == 0 {
		return false
	}
	p := strings.ToLower(filepath.Clean(path))
	for _, s := range skipped {
		if s == "" {
			continue
		}
		d := strings.ToLower(filepath.Clean(s))
		if p == d || strings.HasPrefix(p, d+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}

// legacyTrack 是旧库里按软链别名路径保存的一条记录。
type legacyTrack struct {
	rec Obj
	id  string
}

// legacyAliasTracks 找出旧库里按软链别名路径记录、主路径下还没有自己记录的曲目，
// 按主路径的曲目 ID 建索引。曲目 ID 由路径生成，同一个文件换了逻辑路径就是新 ID；
// 不做这层映射，旧记录上的人工标记、核对结论会随别名记录一起被删掉。
//
// 只认「配置里的软链别名 + 相同相对子路径」：别名在扫描时解析到同一个真实目录，
// 映射前后的路径指向同一个文件，所以不需要再逐首比对文件。
func legacyAliasTracks(cfg Obj, roots []string, prevTracks map[string]interface{}) map[string]legacyTrack {
	var out map[string]legacyTrack
	for _, root := range roots {
		for _, alias := range sameFileAliases(cfg, root) {
			for key, tv := range prevTracks {
				t, ok := tv.(Obj)
				if !ok || t == nil {
					continue
				}
				p := filepath.Clean(core.Str(t["path"]))
				if !pathContains(alias, p) {
					continue
				}
				rel, err := filepath.Rel(alias, p)
				if err != nil {
					continue
				}
				id := TrackID(filepath.Join(root, rel))
				// 主路径已经有自己的记录时不迁移：两条记录并存说明主路径记录
				// 才是当前有效的那条，别名记录按重复数据处理。
				if _, has := prevTracks[id]; has {
					continue
				}
				if out == nil {
					out = map[string]legacyTrack{}
				}
				if _, dup := out[id]; dup {
					continue
				}
				out[id] = legacyTrack{rec: t, id: key}
			}
		}
	}
	return out
}

// aliasStateKeys 是随曲目保存、不依赖路径的状态：人工标记、核对结论、
// 自动刮削基线。与 jobs 里扫描合并时保留的字段保持同一范围（不含 prev_id，
// 它是改名流程专用的字段）。
var aliasStateKeys = []string{
	"manual", "perfect", "instrumental", "instrumental_by", "flags_at",
	"notbilingual", "verify", "compare", "lyric_review", "fixed_actions",
	"auto_sig", "auto_at", "auto_try", "auto_try_sig", "edited_at",
}

// inheritAliasState 把别名旧记录上的状态补到新记录里；新记录已经有的不覆盖。
func inheritAliasState(rec, legacy Obj) {
	for _, k := range aliasStateKeys {
		if _, has := rec[k]; has {
			continue
		}
		if v, ok := legacy[k]; ok {
			rec[k] = v
		}
	}
}

// remapPaths 把真实目录下的路径换回配置里的逻辑根前缀。
func remapPaths(paths []string, realRoot, logicalRoot string) []string {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		rel, err := filepath.Rel(realRoot, p)
		if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
			out = append(out, p)
			continue
		}
		out = append(out, filepath.Join(logicalRoot, rel))
	}
	return out
}

func remapSkipped(list []skippedDir, realRoot, logicalRoot string) []skippedDir {
	if len(list) == 0 {
		return list
	}
	out := make([]skippedDir, 0, len(list))
	for _, sk := range list {
		rel, err := filepath.Rel(realRoot, sk.path)
		if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
			out = append(out, sk)
			continue
		}
		sk.path = filepath.Join(logicalRoot, rel)
		out = append(out, sk)
	}
	return out
}

func AudioSig(path string) []interface{} {
	if st, err := os.Stat(path); err == nil {
		return []interface{}{st.Size(), st.ModTime().Unix()}
	}
	return []interface{}{0, 0}
}

// dropInvalidCoverRef 清掉已经失效的旧封面引用。
// 全库扫描读音频失败会沿用旧记录，但旧记录里的 cover_embedded_path 可能已经
// 被用户删掉或变成目录；继续保留会让 /api/cover 永久 404，而不是回退到内嵌封面。
func dropInvalidCoverRef(rec Obj) {
	path := core.Str(rec["cover_embedded_path"])
	if path != "" {
		if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() && st.Size() > 0 {
			return
		}
	}
	delete(rec, "cover_embedded_path")
	delete(rec, "cover_hash")
}

func LrcSigArr(path string) []interface{} {
	if path == "" {
		return []interface{}{0, 0, ""}
	}
	raw, err := os.ReadFile(path) // #nosec G304 -- path 是已授权音乐根目录下的歌词文件，扫描阶段只读
	if err != nil {
		return []interface{}{0, 0, ""}
	}
	// ReadFile 与 Stat 之间文件可能已被删除/改名，此时 st 会是 nil，
	// 直接 st.ModTime() 会 panic。mtime 用 0 兜底即可，内容 md5 仍有效。
	mt := int64(0)
	if st, e := os.Stat(path); e == nil && st != nil {
		mt = st.ModTime().Unix()
	}
	return []interface{}{len(raw), mt, core.Md5Hex(raw)}
}

// LrcSigArrCached 在歌词路径、大小和 mtime 都未变时复用旧 MD5，避免增量扫描读取全部歌词。
func LrcSigArrCached(path string, old Obj) []interface{} {
	if path == "" || old == nil || core.Str(old["lrc_path"]) != path {
		return LrcSigArr(path)
	}
	st, err := os.Stat(path)
	if err != nil {
		return LrcSigArr(path)
	}
	sig, _ := old["sig"].([]interface{})
	if len(sig) < 2 {
		return LrcSigArr(path)
	}
	previous, _ := sig[1].([]interface{})
	if len(previous) < 3 || core.Str(previous[2]) == "" {
		return LrcSigArr(path)
	}
	mtime := int64(core.NumOr(previous[1], 0))
	if v, ok := previous[1].(int64); ok {
		mtime = v
	}
	if int64(core.NumOr(previous[0], -1)) == st.Size() && mtime == st.ModTime().Unix() {
		return append([]interface{}{}, previous...)
	}
	return LrcSigArr(path)
}

func SameSig(a, b interface{}) bool {
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return string(ja) == string(jb)
}

// TrackSig 是曲目签名的唯一构造入口。扫描阶段和单曲复检必须用同一套元素，
// 否则 SameSig 因元素个数不同永远返回 false：复检过的曲目下次扫描会失去
// reused 快路径，auto_try_sig 也会被误判为文件已变更而重置重试次数。
func TrackSig(path string, lrcSig []interface{}, cfg Obj) []interface{} {
	return []interface{}{AudioSig(path), lrcSig, RulesVer, core.NormalizeBiMode(core.Str(cfg["bi"]))}
}

type ScanResult struct {
	Tracks  []Obj
	Orphans []string
	Stats   Obj
	// BadRoots 记录本次不可访问的音乐根目录。只要有任一目录不可用，
	// 扫描结果就是「残缺」的，调用方绝不能用它整库替换，否则挂载点/存储池
	// 临时离线时会把对应曲目从曲库里删掉。
	BadRoots []string
	// Stopped 表示扫描被取消（shouldStop 触发）而提前结束，结果是半份数据。
	Stopped bool
	// SkippedDirs 是遍历中因权限/IO 读不了而被跳过的子目录（或文件）。
	// 这些路径下的旧记录在本次结果里「恰好不存在」，调用方绝不能据此删记录。
	SkippedDirs []string
	// AliasCarried 记录本次从旧别名路径迁移过来的曲目：键是主路径的新曲目 ID，
	// 值是旧库里软链别名路径下的旧 ID。它们不是新入库的文件，入库账本等
	// 「按新增统计」的逻辑要排除这些 ID。
	AliasCarried map[string]string
	// coverSession 只在延迟提交模式随结果交给调用方；曲库写入结束后必须 Release。
	coverSession *embeddedCoverSession
}

// FlushEmbeddedCovers 在调用方确认要提交曲库后批量写封面，并清掉失败路径。
// 取消、坏根、空扫描或 dry-run 不调用本方法，直接 ReleaseEmbeddedCovers 即可。
func (r *ScanResult) FlushEmbeddedCovers() {
	if r.coverSession == nil {
		return
	}
	failed, failedPaths := flushEmbeddedCoverWork(&r.coverSession.work, r.coverSession.pin)
	if dropped := DropFailedEmbeddedCovers(r.Tracks, failedPaths); dropped > 0 {
		Logf("WARN", "Removed "+strconv.Itoa(dropped)+" tracks pointing to missing cover-cache entries")
	}
	if failed > 0 {
		Logf("WARN", "Total "+strconv.Itoa(failed)+" embedded covers failed to save; check write permission on data/covers/obj")
	}
	r.Stats["cover_failed"] = failed
}

// ReleaseEmbeddedCovers 释放本次扫描的全部 pin 与未提交暂存，重复调用安全。
func (r *ScanResult) ReleaseEmbeddedCovers() {
	if r.coverSession == nil {
		return
	}
	r.coverSession.release()
	r.coverSession = nil
}

// Progress 是一次扫描进度事件。Text 是中文兜底，Code/Params 给前端按
// @job/<code> 本地化：只有「固定句式 + 计数」这类进度带 Code，逐文件进度
// 只带文件名，交回去会让英文界面拼出半截中文句。
type Progress struct {
	Text   string
	Code   string
	Params Obj
}

// ProgressFunc 报告扫描进度；done/total 用于进度条，Progress 用于文案。
type ProgressFunc func(done, total int, p Progress)

// ScanLibrary 是全库入口，保持「返回前已 flush」的调用约定。
func ScanLibrary(cfg Obj, prev Obj, full bool, progress ProgressFunc, shouldStop func() bool) ScanResult {
	return scanLibraryIn(cfg, prev, full, store.MusicDirs(cfg), progress, shouldStop, false)
}

// ScanLibraryDeferred 供任务层使用：封面暂存与 pin 随结果返回，确认提交后再 flush。
func ScanLibraryDeferred(cfg Obj, prev Obj, full bool, progress ProgressFunc, shouldStop func() bool) ScanResult {
	return scanLibraryIn(cfg, prev, full, store.MusicDirs(cfg), progress, shouldStop, true)
}

// ScanLibraryIn 只遍历 roots 指定的目录，并在返回前按旧约定处理封面。
func ScanLibraryIn(cfg Obj, prev Obj, full bool, roots []string, progress ProgressFunc, shouldStop func() bool) ScanResult {
	return scanLibraryIn(cfg, prev, full, roots, progress, shouldStop, false)
}

// ScanLibraryInDeferred 是局部扫描的延迟封面提交版本。
func ScanLibraryInDeferred(cfg Obj, prev Obj, full bool, roots []string, progress ProgressFunc, shouldStop func() bool) ScanResult {
	return scanLibraryIn(cfg, prev, full, roots, progress, shouldStop, true)
}

func scanLibraryIn(cfg Obj, prev Obj, full bool, roots []string, progress ProgressFunc, shouldStop func() bool, deferCoverFlush bool) ScanResult {
	// 先把根统一到配置里的规范主根，并去掉嵌套/别名重复：
	// 全库扫描和 watch 增量都经过这里，TrackID 不能因调用方传的目录顺序而漂移。
	roots = CanonicalRoots(cfg, roots)
	skipHidden, _ := cfg["skip_hidden"].(bool)
	excludes := store.ExcludeDirs(cfg)
	var allAudio, allLrc []string
	var badRoots []string
	var allSkipped []skippedDir
	seenRealRoots := map[string]bool{}
	stopped := false
	for _, root := range roots {
		if shouldStop != nil && shouldStop() {
			stopped = true
			break
		}
		logicalRoot := filepath.Clean(root)
		if st, err := os.Stat(logicalRoot); err != nil || !st.IsDir() {
			Logf("WARN", "Directory does not exist; skipped: "+logicalRoot)
			badRoots = append(badRoots, root)
			continue
		}
		// 音乐根自己或它的父目录可能是软链（比如 /vol2/link/music，link 指向
		// 存储池里的真实目录）。os.Stat 会跟随软链所以预检通过，但 filepath.Walk
		// 用 Lstat，看到的是软链本身，整棵树都扫不到、旧记录反被当成已删除。
		// 遍历真实目录，再把路径前缀映射回规范逻辑根，保证 TrackID 与配置一致。
		walkRoot, err := store.ResolveWalkRoot(logicalRoot)
		if err != nil || walkRoot == "" {
			detail := "解析结果为空"
			if err != nil {
				detail = err.Error()
			}
			Logf("WARN", "Music root symlink cannot be resolved; skipping this result: "+logicalRoot+"："+detail)
			badRoots = append(badRoots, root)
			continue
		}
		canonicalRoot := filepath.Clean(walkRoot)
		if seenRealRoots[canonicalRoot] {
			// 同一真实目录经直接路径和软链别名配置两次时，不能按两个逻辑根
			// 分别生成记录：TrackID 按逻辑路径算，会变成两条不同 ID 的重复曲目。
			Logf("WARN", "Duplicate music root (same real directory); skipped: "+logicalRoot)
			continue
		}
		seenRealRoots[canonicalRoot] = true
		files, skipped, err := iterFiles(walkRoot, skipHidden, excludes, shouldStop)
		if walkRoot != logicalRoot {
			files = remapPaths(files, walkRoot, logicalRoot)
			skipped = remapSkipped(skipped, walkRoot, logicalRoot)
		}
		allSkipped = append(allSkipped, skipped...)
		if err != nil {
			Logf("WARN", "Directory walk failed; skipping this result: "+root+"："+err.Error())
			badRoots = append(badRoots, root)
			continue
		}
		for _, p := range files {
			ext := fileExt(p)
			if store.IsAudioExt(ext) {
				allAudio = append(allAudio, p)
			} else if ext == ".lrc" {
				allLrc = append(allLrc, p)
			}
		}
		if shouldStop != nil && shouldStop() {
			stopped = true
			break
		}
	}
	perDirLrc := map[string]map[string]string{}
	for _, p := range allLrc {
		d := filepath.Dir(p)
		if perDirLrc[d] == nil {
			perDirLrc[d] = map[string]string{}
		}
		perDirLrc[d][strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))] = p
	}
	// 目录内 lrc 按键排序后再匹配：同一目录有多份同 key 的 .lrc 时，
	// 遍历 map 的随机顺序会让两次扫描选中不同的文件，lrc_path 抖动还会
	// 触发重新检测。
	dirLrcKeys := map[string][]string{}
	for d, lm := range perDirLrc {
		keys := make([]string, 0, len(lm))
		for k := range lm {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		dirLrcKeys[d] = keys
	}
	pair := map[string]string{}
	usedLrc := map[string]bool{}
	audioByDir := map[string][]string{}
	for _, a := range allAudio {
		audioByDir[filepath.Dir(a)] = append(audioByDir[filepath.Dir(a)], a)
	}
	for _, a := range allAudio {
		stem := strings.TrimSuffix(filepath.Base(a), filepath.Ext(a))
		lm := perDirLrc[filepath.Dir(a)]
		if cand, ok := lm[stem]; ok && !usedLrc[cand] {
			pair[a] = cand
			usedLrc[cand] = true
			continue
		}
		clean := stripTrackPrefix(stem)
		for _, s := range dirLrcKeys[filepath.Dir(a)] {
			p := lm[s]
			if usedLrc[p] {
				continue
			}
			if core.NormKey(s) == core.NormKey(stem) || (clean != "" && core.NormKey(s) == core.NormKey(clean)) {
				pair[a] = p
				usedLrc[p] = true
				break
			}
		}
		if _, ok := pair[a]; ok {
			continue
		}
		base := core.NormKey(stripVersionSuffix(core.OrDefault(clean, stem)))
		for _, s := range dirLrcKeys[filepath.Dir(a)] {
			p := lm[s]
			if usedLrc[p] {
				continue
			}
			if base != "" && base == core.NormKey(stripVersionSuffix(s)) {
				pair[a] = p
				usedLrc[p] = true
				break
			}
		}
	}
	// 兜底：目录里只有一首歌、只剩一份没人认领的 lrc
	for _, a := range allAudio {
		if _, ok := pair[a]; ok {
			continue
		}
		d := filepath.Dir(a)
		if len(audioByDir[d]) != 1 {
			continue
		}
		var left []string
		for _, s := range dirLrcKeys[d] {
			if p := perDirLrc[d][s]; !usedLrc[p] {
				left = append(left, p)
			}
		}
		if len(left) == 1 {
			pair[a] = left[0]
			usedLrc[left[0]] = true
		}
	}
	total := len(allAudio)
	if progress != nil {
		progress(0, total, Progress{
			Text:   fmt.Sprintf("已发现 %d 个音频 / %d 个歌词", total, len(allLrc)),
			Code:   "scan_discovered",
			Params: Obj{"n": total, "lrc": len(allLrc)},
		})
	}
	prevTracks := store.DbTracks(prev)
	legacy := legacyAliasTracks(cfg, roots, prevTracks)
	covers := newEmbeddedCoverSession()

	// 子目录不可访问：直接跳过，逐条把路径和原因写进日志，让用户自己看到
	// 是哪几个目录需要修权限。不再因为个别目录读不了就拦住整个曲库更新。
	if len(allSkipped) > 0 {
		Logf("WARN", fmt.Sprintf("Scan skipped %d inaccessible subdirectories/files: ", len(allSkipped)))
		for _, sk := range allSkipped {
			Logf("WARN", "  inaccessible; skipped: "+sk.path+"："+sk.err)
		}
	}

	type job struct {
		idx       int
		path      string
		rec       Obj
		aliasFrom string
	}
	jobsCh := make(chan job, 4)
	// 复用本次扫描已经读进来的 cfg，别为拿 worker 数再整份读一次配置。
	workers := store.CfgInt(cfg, "scan_workers")
	if workers <= 0 {
		workers = 4
	}
	if workers > 8 {
		// 上限 8：机械盘阵列上再多只会增加随机寻道，不会更快。
		workers = 8
	}
	budget := newMemBudget(scanMemoryBudgetBytes)

	// 缓冲只为吸收 worker 抖动，不需要按曲目总数预分配：几千首的库
	// 直接开 total+1 的缓冲会白占一段常驻内存。
	results := make(chan job, workers*2)
	var wg sync.WaitGroup
	wg.Add(workers)
	processScanJob := func(j job) (rec Obj, aliasFrom string) {
		id := TrackID(j.path)
		old, _ := prevTracks[id].(Obj)
		if old == nil {
			// 旧库可能把同一个文件记在软链别名路径下。扫描统一到主路径后 ID 变了，
			// 必须把别名旧记录当作这首歌的旧记录，否则人工标记、核对结论会随
			// 别名记录一起被删掉。复用判定要求路径相同，所以这里不会被误复用。
			if lg, ok := legacy[id]; ok {
				old, aliasFrom = lg.rec, lg.id
			}
		}
		// 一个曲目坏掉不能带走整个扫描进程：InspectTrack 之后的
		// applyManual / 旧记录合并同样可能 panic，必须整段兜住。
		defer func() {
			if r := recover(); r != nil {
				Logf("ERROR", fmt.Sprintf("Check failed %s: %v", j.path, r))
				if old != nil {
					// 解析器 panic 不等于文件已删除：保留旧记录，只更新路径，
					// 避免全库扫描把一首畸形文件从曲库里静默抹掉。
					rec = core.CloneObj(old)
					rec["path"] = j.path
					if aliasFrom != "" {
						rec["id"] = id
					}
					dropInvalidCoverRef(rec)
					return
				}
				rec = nil
			}
		}()
		lp := pair[j.path]
		var lrcSig []interface{}
		if full {
			lrcSig = LrcSigArr(lp)
		} else {
			lrcSig = LrcSigArrCached(lp, old)
		}
		sig := TrackSig(j.path, lrcSig, cfg)
		if !full && old != nil && core.Str(old["path"]) == j.path && core.Str(old["rules"]) == RulesVer {
			if oldSig, ok := old["sig"]; ok && SameSig(oldSig, sig) {
				rec := core.CloneObj(old)
				rec["reused"] = true
				return rec, aliasFrom
			}
		}
		// 按文件大小申请全局内存预算：M4A / WAV / APE 仍可能整文件读入，
		// 仅靠 4 个 worker 挡不住大文件并发峰值。
		weight := budget.acquire(estimatedReadBytes(j.path))
		if weight == 0 {
			// 预算已关闭：扫描被取消了，排在后面的曲目不再读盘。
			return nil, ""
		}
		defer budget.release(weight)
		rec = inspectTrackWithCovers(j.path, lp, cfg, covers)
		if rec == nil {
			return nil, ""
		}
		if AudioReadFailed(rec) && old != nil {
			// 全库扫描遇到暂时读不了的文件时，inspect 只能给出文件名/目录名兜底值。
			// 有旧记录就沿用它，避免把有效标题/歌手/专辑/标签/时长/封面覆盖成假值；
			// 路径和签名仍用本次扫描结果，下一次能读时再正常更新。
			oldMtime := rec["mtime"]
			rec = core.CloneObj(old)
			rec["path"] = j.path
			if oldMtime != nil {
				rec["mtime"] = oldMtime
			}
			// 旧封面必须仍在磁盘上且是非空普通文件；否则清掉引用，
			// 让前端回退到重新探测/内嵌封面，而不是指向一个 404 路径。
			dropInvalidCoverRef(rec)
		}
		// 读音频失败标记只服务于本次扫描判断，不进扫描结果/曲库。
		ClearAudioReadError(rec)
		rec["sig"] = sig
		rec["rules"] = RulesVer
		rec["reused"] = false
		if old != nil {
			if ov, ok := old["verify"]; ok {
				rec["verify"] = ov
				ApplyVerdict(rec, RulesVer)
			}
			if oc, ok := old["compare"]; ok {
				rec["compare"] = oc
				ApplyCompare(rec, RulesVer)
			}
			if _, ok := old["edited_at"]; ok {
				rec["edited_at"] = old["edited_at"]
			}
			if ov, ok := old["lyric_review"]; ok {
				rec["lyric_review"] = ov
			}
		}
		ApplyManual(rec, ManualOf(old), ManualOf(rec))
		if aliasFrom != "" {
			// 记录必须改用主路径的 ID，否则写库时仍落在旧别名 ID 上，下次扫描
			// 找不到对应记录，人工字段还是会丢。上面按旧记录合并只覆盖了
			// 核对结论和 manual，其余随曲目保存的状态在这里补齐。
			rec["id"] = id
			inheritAliasState(rec, old)
		}
		return rec, aliasFrom
	}
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for j := range jobsCh {
				j.rec, j.aliasFrom = processScanJob(j)
				results <- j
			}
		}()
	}
	go func() {
		wg.Wait()
		close(results)
	}()
	go func() {
		stopped := false
		for i, a := range allAudio {
			if shouldStop != nil && shouldStop() {
				stopped = true
				break
			}
			jobsCh <- job{idx: i, path: a}
		}
		if stopped {
			// 取消后先关预算再关队列：正在等内存的 worker 会立刻返回 0 退出，
			// 否则它们要等手上那个几百 MB 的文件读完才能让出（进程看起来像没停）。
			budget.Close()
		}
		close(jobsCh)
	}()
	tracks := make([]Obj, 0, total)
	aliasCarried := map[string]string{}
	count := 0
	for j := range results {
		count++
		if j.rec != nil {
			tracks = append(tracks, j.rec)
			if j.aliasFrom != "" {
				aliasCarried[core.Str(j.rec["id"])] = j.aliasFrom
			}
		}
		if progress != nil {
			progress(count, total, Progress{Text: filepath.Base(j.path)})
		}
		if count >= total {
			break
		}
	}
	assignAlbumArtists(tracks)
	if shouldStop != nil && shouldStop() {
		stopped = true
	}
	// 扫描阶段只登记封面暂存与 pin。是否落盘由结果返回处的调用约定决定：
	// 普通调用在这里提交，任务层可推迟到确认真正要写曲库之后。
	// 清掉所有 track 里残留的 cover_embedded（旧版把 []byte 直接存进 tracks.json，
	// json roundtrip 后变 base64 string，膨胀 JSON 导致 Marshal 峰值内存 8GB+）。
	// 新版统一用 cover_embedded_path 存文件路径，封面数据落地 DataDir/covers/。
	for _, t := range tracks {
		delete(t, "cover_embedded")
	}
	// 离线判重
	for _, t := range tracks {
		var keep []Obj
		for _, i := range IssueList(t) {
			reason := ""
			if e, ok := i["extra"].(Obj); ok {
				reason = core.Str(e["reason"])
			}
			if core.Str(i["code"]) == "lrc_wrong" && reason == "duplicate" {
				continue
			}
			keep = append(keep, i)
		}
		SetIssues(t, keep)
	}
	byID := map[string]Obj{}
	for _, t := range tracks {
		byID[core.Str(t["id"])] = t
	}
	for _, hit := range DuplicateLyrics(tracks) {
		t := byID[hit.ID]
		if t == nil {
			continue
		}
		var names []string
		for i, n := range hit.Others {
			if i >= 3 {
				break
			}
			names = append(names, "「"+core.OrDefault(n, "未知")+"」")
		}
		AddIssue(t, "lrc_wrong", "medium",
			"与 "+strings.Join(names, "、")+" 共用同一份歌词正文，可能不是本曲的歌词",
			"replace_lyric", Obj{"reason": "duplicate"})
	}
	// 上面的离线判重（以及 assignAlbumArtists 等）是在 ApplyManual 之后才 AddIssue 的，
	// 会把人工标记（已处理/纯音乐/非双语）抑制掉的提示又加回来——表现就是标记还在、
	// 重新扫描后提示却复现。这里在写库前对每首带标记的曲目再统一压一次，幂等。
	for _, t := range tracks {
		ApplyManual(t, ManualOf(t), nil)
		RecomputeStatus(t)
	}
	var orphans []string
	for _, p := range allLrc {
		if !usedLrc[p] {
			orphans = append(orphans, p)
		}
	}
	paired, missing, bad, warn, reused, checked, instN := 0, 0, 0, 0, 0, 0, 0
	for _, t := range tracks {
		if core.Str(t["lrc_path"]) != "" {
			paired++
		}
		if core.Str(t["lrc_path"]) == "" {
			if b, _ := t["instrumental"].(bool); !b {
				missing++
			}
		}
		switch core.Str(t["status"]) {
		case "bad":
			bad++
		case "warn":
			warn++
		}
		if b, _ := t["reused"].(bool); b {
			reused++
		} else {
			checked++
		}
		if b, _ := t["instrumental"].(bool); b {
			instN++
		}
	}
	if shouldStop != nil && shouldStop() {
		stopped = true
	}
	var skippedPaths []string
	for _, sk := range allSkipped {
		skippedPaths = append(skippedPaths, sk.path)
	}
	res := ScanResult{Tracks: tracks, Orphans: orphans, BadRoots: badRoots, Stopped: stopped, SkippedDirs: skippedPaths, AliasCarried: aliasCarried, Stats: Obj{
		"audio": len(allAudio), "lrc": len(allLrc), "paired": paired, "missing": missing,
		"bad": bad, "warn": warn, "orphan_lrc": len(orphans), "reused": reused,
		"checked": checked, "instrumental": instN, "removed": 0, "full": full,
		"skipped": len(allSkipped), "cover_failed": 0,
	}, coverSession: covers}
	if stopped {
		res.ReleaseEmbeddedCovers()
		return res
	}
	if !deferCoverFlush {
		// 坏根结果不会被全量任务提交，也不应留下批量无引用封面。
		if len(badRoots) == 0 {
			res.FlushEmbeddedCovers()
		}
		res.ReleaseEmbeddedCovers()
	}
	return res
}

type DupHit struct {
	ID     string
	Others []string
}

func DuplicateLyrics(tracks []Obj) []DupHit {
	groups := map[string][]Obj{}
	for _, t := range tracks {
		if core.Str(t["lrc_path"]) == "" {
			continue
		}
		fp := core.Str(t["lrc_fp"])
		if fp == "" {
			// 老记录没有指纹（或指纹判定为空）：读一次并回写到记录上，
			// 随本次写库持久化，下次扫描不再读。
			raw, err := os.ReadFile(core.Str(t["lrc_path"]))
			if err != nil {
				continue
			}
			fp = lyricFingerprint(string(raw))
			if fp == "" {
				continue
			}
			t["lrc_fp"] = fp
		}
		groups[fp] = append(groups[fp], t)
	}
	var out []DupHit
	for _, items := range groups {
		if len(items) < 2 {
			continue
		}
		for _, t := range items {
			var others []string
			for _, x := range items {
				if core.Str(x["id"]) == core.Str(t["id"]) {
					continue
				}
				// 歌词正文相同不等于错配：同一首歌在精选集/原专辑各一份、或
				// 文件名格式不同（音轨号、歌手前缀、版本后缀、繁简体）都会命中
				// 同一份歌词。用宽松同曲判定把这些排除，只保留歌名实质不同的
				// 真错配（如「雨天」却用了「第一天」的歌词）。
				if sameSongForDup(t, x) {
					continue
				}
				others = append(others, core.Str(x["name"]))
			}
			if len(others) == 0 {
				continue
			}
			sort.Strings(others)
			out = append(out, DupHit{core.Str(t["id"]), others})
		}
	}
	return out
}

// sameSongForDup 判断两条共用歌词的曲目是否其实是同一首歌。
// 歌名（title）或文件名（name）任一维度宽松匹配即视为同曲：用 SameAudioName
// 剥掉音轨号、歌手前缀、括号内容、繁简体和标点，既消除「06. S.H.E - 绿洲」
// 与「6 - 绿洲」这类纯格式差异的误报，也兜住旧库里 title 被写坏成歌手名的情况。
func sameSongForDup(a, b Obj) bool {
	ta, tb := core.Str(a["title"]), core.Str(b["title"])
	if ta != "" && tb != "" && SameAudioName(ta, tb) {
		return true
	}
	na, nb := core.Str(a["name"]), core.Str(b["name"])
	return na != "" && nb != "" && SameAudioName(na, nb)
}

func lyricFingerprint(text string) string {
	p := core.ParseText(core.NormalizeText(text))
	if len(p.Entries) < 3 {
		return ""
	}
	var lines []string
	for _, e := range p.Entries {
		l := core.NormLine(e.Text)
		if l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) < 3 {
		return ""
	}
	return core.Md5Hex([]byte(strings.Join(lines, "\n")))
}

func songKey(title string) string {
	return core.NormKey(stripVersionSuffix(stripTrackPrefix(core.ToSimplified(title))))
}

package scan

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

var WalkFiles = filepath.Walk

func iterFiles(root string, skipHidden bool, excludes map[string]bool, stop func() bool) ([]string, error) {
	var out []string
	err := WalkFiles(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if stop != nil && stop() {
			return filepath.SkipAll
		}
		name := info.Name()
		if info.IsDir() {
			if p == root {
				return nil
			}
			if (skipHidden && strings.HasPrefix(name, ".")) || excludes[name] {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") {
			// 写入事务的留底文件（.名字.mltx-xxxx）在进程崩溃时会残留；隐藏文件
			// 不参与扫描，随手清掉超过 1 小时的，避免长期占空间，也避开正在写的。
			if strings.Contains(name, ".mltx-") && time.Since(info.ModTime()) > time.Hour {
				_ = os.Remove(p)
			}
			if skipHidden {
				return nil
			}
		}
		out = append(out, p)
		return nil
	})
	return out, err
}

func AudioSig(path string) []interface{} {
	if st, err := os.Stat(path); err == nil {
		return []interface{}{st.Size(), st.ModTime().Unix()}
	}
	return []interface{}{0, 0}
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
}

// ScanLibrary 是全库入口。ScanLibraryIn 支持只遍历指定根目录（文件变化监听
// 的增量扫描用），其余检测、配对、去重、统计逻辑两者完全共用。
func ScanLibrary(cfg Obj, prev Obj, full bool, progress func(int, int, string), shouldStop func() bool) ScanResult {
	return ScanLibraryIn(cfg, prev, full, store.MusicDirs(cfg), progress, shouldStop)
}

// ScanLibraryIn 与 ScanLibrary 相同，但只遍历 roots 指定的目录。roots 为空
// 时等价于全库（调用方负责保证不会误传）。localOnly 为 true 时，缺失的 root
// 记入 BadRoots 后仍返回（增量扫描不能因单个子目录消失就整库停摆）。
func ScanLibraryIn(cfg Obj, prev Obj, full bool, roots []string, progress func(int, int, string), shouldStop func() bool) ScanResult {
	skipHidden, _ := cfg["skip_hidden"].(bool)
	excludes := store.ExcludeDirs(cfg)
	var allAudio, allLrc []string
	var badRoots []string
	stopped := false
	for _, root := range roots {
		if shouldStop != nil && shouldStop() {
			stopped = true
			break
		}
		if st, err := os.Stat(root); err != nil || !st.IsDir() {
			Logf("WARN", "目录不存在，跳过："+root)
			badRoots = append(badRoots, root)
			continue
		}
		files, err := iterFiles(root, skipHidden, excludes, shouldStop)
		if err != nil {
			Logf("WARN", "目录遍历失败，跳过本次结果："+root+"："+err.Error())
			badRoots = append(badRoots, root)
			continue
		}
		for _, p := range files {
			ext := fileExt(p)
			if store.AudioExt[ext] {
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
		for s, p := range lm {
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
		for s, p := range lm {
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
		for _, p := range perDirLrc[d] {
			if !usedLrc[p] {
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
		progress(0, total, fmt.Sprintf("已发现 %d 个音频 / %d 个歌词", total, len(allLrc)))
	}
	prevTracks := store.DbTracks(prev)

	type job struct {
		idx  int
		path string
		rec  Obj
	}
	jobsCh := make(chan job, 4)
	workers := store.CfgInt(store.LoadConfig(), "scan_workers")
	if workers <= 0 {
		workers = 4
	}
	if workers > 8 {
		// 上限 8：机械盘阵列上再多只会增加随机寻道，不会更快。
		workers = 8
	}
	budget := newMemBudget(scanMemoryBudgetBytes)

	results := make(chan job, total+1)
	var wg sync.WaitGroup
	wg.Add(workers)
	processScanJob := func(j job) (rec Obj) {
		// 一个曲目坏掉不能带走整个扫描进程：InspectTrack 之后的
		// applyManual / 旧记录合并同样可能 panic，必须整段兜住。
		defer func() {
			if r := recover(); r != nil {
				Logf("ERROR", fmt.Sprintf("检测失败 %s: %v", j.path, r))
				rec = nil
			}
		}()
		lp := pair[j.path]
		old, _ := prevTracks[TrackID(j.path)].(Obj)
		var lrcSig []interface{}
		if full {
			lrcSig = LrcSigArr(lp)
		} else {
			lrcSig = LrcSigArrCached(lp, old)
		}
		sig := []interface{}{AudioSig(j.path), lrcSig, RulesVer, core.NormalizeBiMode(core.Str(cfg["bi"]))}
		if !full && old != nil && core.Str(old["path"]) == j.path && core.Str(old["rules"]) == RulesVer {
			if oldSig, ok := old["sig"]; ok && SameSig(oldSig, sig) {
				rec := core.CloneObj(old)
				rec["reused"] = true
				return rec
			}
		}
		// 按文件大小申请全局内存预算：M4A / WAV / APE 仍可能整文件读入，
		// 仅靠 4 个 worker 挡不住大文件并发峰值。
		weight := budget.acquire(estimatedReadBytes(j.path))
		if weight == 0 {
			// 预算已关闭：扫描被取消了，排在后面的曲目不再读盘。
			return nil
		}
		defer budget.release(weight)
		rec = InspectTrack(j.path, lp, cfg)
		if rec == nil {
			return nil
		}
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
		return rec
	}
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for j := range jobsCh {
				j.rec = processScanJob(j)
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
	count := 0
	for j := range results {
		count++
		if j.rec != nil {
			tracks = append(tracks, j.rec)
		}
		if progress != nil {
			progress(count, total, filepath.Base(j.path))
		}
		if count >= total {
			break
		}
	}
	assignAlbumArtists(tracks)
	// 扫描阶段 worker 只登记内嵌封面、不并发写盘。所有 worker 完成后
	// 这里单 goroutine 批量落盘，避免 4 并发打 NAS 文件系统。
	FlushEmbeddedCovers()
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
	return ScanResult{Tracks: tracks, Orphans: orphans, BadRoots: badRoots, Stopped: stopped, Stats: Obj{
		"audio": len(allAudio), "lrc": len(allLrc), "paired": paired, "missing": missing,
		"bad": bad, "warn": warn, "orphan_lrc": len(orphans), "reused": reused,
		"checked": checked, "instrumental": instN, "removed": 0, "full": full,
	}}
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
		raw, err := os.ReadFile(core.Str(t["lrc_path"]))
		if err != nil {
			continue
		}
		fp := lyricFingerprint(string(raw))
		if fp == "" {
			continue
		}
		groups[fp] = append(groups[fp], t)
	}
	var out []DupHit
	for _, items := range groups {
		if len(items) < 2 {
			continue
		}
		keys := map[string]string{}
		for _, t := range items {
			keys[core.Str(t["id"])] = songKey(core.Str(t["title"]))
		}
		for _, t := range items {
			var others []string
			for _, x := range items {
				if core.Str(x["id"]) != core.Str(t["id"]) && keys[core.Str(x["id"])] != keys[core.Str(t["id"])] {
					others = append(others, core.Str(x["name"]))
				}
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

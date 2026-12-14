package scan

// 扫描主循环：遍历目录、并发解析、增量对比与结果组装。
import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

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

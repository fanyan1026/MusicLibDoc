package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

func iterFiles(root string, skipHidden bool, excludes map[string]bool, stop func() bool) []string {
	var out []string
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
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
		if skipHidden && strings.HasPrefix(name, ".") {
			return nil
		}
		out = append(out, p)
		return nil
	})
	return out
}

func audioSig(path string) []interface{} {
	if st, err := os.Stat(path); err == nil {
		return []interface{}{st.Size(), st.ModTime().Unix()}
	}
	return []interface{}{0, 0}
}

func lrcSigArr(path string) []interface{} {
	if path == "" {
		return []interface{}{0, 0, ""}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return []interface{}{0, 0, ""}
	}
	// ReadFile 与 Stat 之间文件可能已被删除/改名，此时 st 会是 nil，
	// 直接 st.ModTime() 会 panic。mtime 用 0 兜底即可，内容 md5 仍有效。
	mt := int64(0)
	if st, e := os.Stat(path); e == nil && st != nil {
		mt = st.ModTime().Unix()
	}
	return []interface{}{len(raw), mt, md5Hex(raw)}
}

func sameSig(a, b interface{}) bool {
	ja, _ := jsonMarshal(a)
	jb, _ := jsonMarshal(b)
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

// scanLibrary 是全库入口。scanLibraryIn 支持只遍历指定根目录（文件变化监听
// 的增量扫描用），其余检测、配对、去重、统计逻辑两者完全共用。
func scanLibrary(cfg Obj, prev Obj, full bool, progress func(int, int, string), shouldStop func() bool) ScanResult {
	return scanLibraryIn(cfg, prev, full, musicDirs(cfg), progress, shouldStop)
}

// scanLibraryIn 与 scanLibrary 相同，但只遍历 roots 指定的目录。roots 为空
// 时等价于全库（调用方负责保证不会误传）。localOnly 为 true 时，缺失的 root
// 记入 BadRoots 后仍返回（增量扫描不能因单个子目录消失就整库停摆）。
func scanLibraryIn(cfg Obj, prev Obj, full bool, roots []string, progress func(int, int, string), shouldStop func() bool) ScanResult {
	skipHidden, _ := cfg["skip_hidden"].(bool)
	excludes := excludeDirs(cfg)
	var allAudio, allLrc []string
	var badRoots []string
	stopped := false
	for _, root := range roots {
		if shouldStop != nil && shouldStop() {
			stopped = true
			break
		}
		if st, err := os.Stat(root); err != nil || !st.IsDir() {
			logf("WARN", "目录不存在，跳过："+root)
			badRoots = append(badRoots, root)
			continue
		}
		for _, p := range iterFiles(root, skipHidden, excludes, shouldStop) {
			ext := fileExt(p)
			if audioExt[ext] {
				allAudio = append(allAudio, p)
			} else if ext == ".lrc" {
				allLrc = append(allLrc, p)
			}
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
			if normKey(s) == normKey(stem) || (clean != "" && normKey(s) == normKey(clean)) {
				pair[a] = p
				usedLrc[p] = true
				break
			}
		}
		if _, ok := pair[a]; ok {
			continue
		}
		base := normKey(stripVersionSuffix(orDefault(clean, stem)))
		for s, p := range lm {
			if usedLrc[p] {
				continue
			}
			if base != "" && base == normKey(stripVersionSuffix(s)) {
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
	prevTracks := dbTracks(prev)

	type job struct {
		idx  int
		path string
		rec  Obj
	}
	jobsCh := make(chan job, 4)
	var workers = 4

	results := make(chan job, total+1)
	var wg sync.WaitGroup
	wg.Add(workers)
	processScanJob := func(j job) (rec Obj) {
		// 一个曲目坏掉不能带走整个扫描进程：inspectTrack 之后的
		// applyManual / 旧记录合并同样可能 panic，必须整段兜住。
		defer func() {
			if r := recover(); r != nil {
				logf("ERROR", fmt.Sprintf("检测失败 %s: %v", j.path, r))
				rec = nil
			}
		}()
		lp := pair[j.path]
		sig := []interface{}{audioSig(j.path), lrcSigArr(lp), rulesVer}
		old, _ := prevTracks[trackID(j.path)].(Obj)
		if !full && old != nil && str(old["path"]) == j.path && str(old["rules"]) == rulesVer {
			if oldSig, ok := old["sig"]; ok && sameSig(oldSig, sig) {
				rec := cloneObj(old)
				rec["reused"] = true
				return rec
			}
		}
		rec = inspectTrack(j.path, lp, cfg)
		if rec == nil {
			return nil
		}
		rec["sig"] = sig
		rec["rules"] = rulesVer
		rec["reused"] = false
		if old != nil {
			if ov, ok := old["verify"]; ok {
				rec["verify"] = ov
				applyVerdict(rec, rulesVer)
			}
			if oc, ok := old["compare"]; ok {
				rec["compare"] = oc
				applyCompare(rec, rulesVer)
			}
			if _, ok := old["edited_at"]; ok {
				rec["edited_at"] = old["edited_at"]
			}
			if ov, ok := old["lyric_review"]; ok {
				rec["lyric_review"] = ov
			}
		}
		applyManual(rec, manualOf(old), manualOf(rec))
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
		for i, a := range allAudio {
			if shouldStop != nil && shouldStop() {
				break
			}
			jobsCh <- job{idx: i, path: a}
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
	flushEmbeddedCovers()
	// 清掉所有 track 里残留的 cover_embedded（旧版把 []byte 直接存进 tracks.json，
	// json roundtrip 后变 base64 string，膨胀 JSON 导致 Marshal 峰值内存 8GB+）。
	// 新版统一用 cover_embedded_path 存文件路径，封面数据落地 DataDir/covers/。
	for _, t := range tracks {
		delete(t, "cover_embedded")
	}
	// 离线判重
	for _, t := range tracks {
		var keep []Obj
		for _, i := range issueList(t) {
			reason := ""
			if e, ok := i["extra"].(Obj); ok {
				reason = str(e["reason"])
			}
			if str(i["code"]) == "lrc_wrong" && reason == "duplicate" {
				continue
			}
			keep = append(keep, i)
		}
		setIssues(t, keep)
	}
	byID := map[string]Obj{}
	for _, t := range tracks {
		byID[str(t["id"])] = t
	}
	for _, hit := range duplicateLyrics(tracks) {
		t := byID[hit.ID]
		if t == nil {
			continue
		}
		var names []string
		for i, n := range hit.Others {
			if i >= 3 {
				break
			}
			names = append(names, "「"+orDefault(n, "未知")+"」")
		}
		addIssue(t, "lrc_wrong", "medium",
			"与 "+strings.Join(names, "、")+" 共用同一份歌词正文，可能不是本曲的歌词",
			"replace_lyric", Obj{"reason": "duplicate"})
	}
	// 上面的离线判重（以及 assignAlbumArtists 等）是在 applyManual 之后才 addIssue 的，
	// 会把人工标记（已处理/纯音乐/非双语）抑制掉的提示又加回来——表现就是标记还在、
	// 重新扫描后提示却复现。这里在写库前对每首带标记的曲目再统一压一次，幂等。
	for _, t := range tracks {
		applyManual(t, manualOf(t), nil)
	}
	var orphans []string
	for _, p := range allLrc {
		if !usedLrc[p] {
			orphans = append(orphans, p)
		}
	}
	paired, missing, bad, warn, reused, checked, instN := 0, 0, 0, 0, 0, 0, 0
	for _, t := range tracks {
		if str(t["lrc_path"]) != "" {
			paired++
		}
		if str(t["lrc_path"]) == "" {
			if b, _ := t["instrumental"].(bool); !b {
				missing++
			}
		}
		switch str(t["status"]) {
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
	return ScanResult{Tracks: tracks, Orphans: orphans, BadRoots: badRoots, Stopped: stopped, Stats: Obj{
		"audio": len(allAudio), "lrc": len(allLrc), "paired": paired, "missing": missing,
		"bad": bad, "warn": warn, "orphan_lrc": len(orphans), "reused": reused,
		"checked": checked, "instrumental": instN, "removed": 0, "full": full,
	}}
}

type dupHit struct {
	ID     string
	Others []string
}

func duplicateLyrics(tracks []Obj) []dupHit {
	groups := map[string][]Obj{}
	for _, t := range tracks {
		if str(t["lrc_path"]) == "" {
			continue
		}
		raw, err := os.ReadFile(str(t["lrc_path"]))
		if err != nil {
			continue
		}
		fp := lyricFingerprint(string(raw))
		if fp == "" {
			continue
		}
		groups[fp] = append(groups[fp], t)
	}
	var out []dupHit
	for _, items := range groups {
		if len(items) < 2 {
			continue
		}
		keys := map[string]string{}
		for _, t := range items {
			keys[str(t["id"])] = songKey(str(t["title"]))
		}
		for _, t := range items {
			var others []string
			for _, x := range items {
				if str(x["id"]) != str(t["id"]) && keys[str(x["id"])] != keys[str(t["id"])] {
					others = append(others, str(x["name"]))
				}
			}
			if len(others) == 0 {
				continue
			}
			sort.Strings(others)
			out = append(out, dupHit{str(t["id"]), others})
		}
	}
	return out
}

func lyricFingerprint(text string) string {
	p := parseText(normalizeText(text))
	if len(p.Entries) < 3 {
		return ""
	}
	var lines []string
	for _, e := range p.Entries {
		l := normLine(e.Text)
		if l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) < 3 {
		return ""
	}
	return md5Hex([]byte(strings.Join(lines, "\n")))
}

func songKey(title string) string {
	return normKey(stripVersionSuffix(stripTrackPrefix(toSimplified(title))))
}

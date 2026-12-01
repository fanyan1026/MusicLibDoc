package main

import (
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func lrcNameOf(p string) string { return core.LrcNameOf(p) }

var (
	// coverOnce 确保封面缓存目录只创建一次
	coverOnce sync.Once
	// coverExists 内存缓存已落盘的封面 md5，避免每首都 os.Stat
	coverExists sync.Map // map[string]struct{}
)

// embeddedCoverPath 只算路径、不写盘。给扫描阶段用（快）。
func embeddedCoverPath(audioPath string) string {
	sum := md5.Sum([]byte(audioPath))
	fname := "embedded-" + hex.EncodeToString(sum[:]) + ".jpg"
	return filepath.Join(store.DataDir(), "covers", fname)
}

// pickEmbeddedCover 扫描阶段算出内嵌封面的落地路径，并返回真正需要落盘的字节。
// 真正写盘由 flushEmbeddedCovers 在扫描结束后统一做（单 goroutine 批量写入，
// 避免 4 worker 并发 os.MkdirAll / os.Stat / os.WriteFile 打 NAS）。
// 大于 200KB 的封面先缩成 240px 缩略图，避免整张原图常驻内存导致大库爆内存。
func pickEmbeddedCover(audioPath string, data []byte) (string, []byte) {
	if len(data) == 0 || len(data) > coverEmbedMax {
		return "", nil
	}
	p := embeddedCoverPath(audioPath)
	if _, done := coverExists.Load(p); done {
		return p, nil
	}
	if _, err := os.Stat(p); err == nil {
		coverExists.Store(p, struct{}{})
		return p, nil
	}
	store := data
	if len(data) > 200*1024 {
		thumb := thumbnailJPEG(data)
		if len(thumb) == 0 {
			return "", nil
		}
		store = thumb
	}
	return p, append([]byte(nil), store...)
}

// embeddedCoverWork 扫描阶段暂存的封面写入任务（路径 → bytes）。
// 扫描结束后 flushEmbeddedCovers 统一落盘。
var embeddedCoverWork sync.Map

// flushEmbeddedCovers 扫描结束后单 goroutine 批量落盘内嵌封面。
func flushEmbeddedCovers() {
	coverOnce.Do(func() { os.MkdirAll(filepath.Join(store.DataDir(), "covers"), 0o755) })
	embeddedCoverWork.Range(func(k, v interface{}) bool {
		// 落盘后立刻从暂存表移除。这张表只是扫描期的缓冲，留着会让所有内嵌封面
		// 字节在进程生命周期内常驻（上千张专辑上百 MB，扫描后内存不回落）。
		// sync.Map 允许在 Range 内 Delete。
		defer embeddedCoverWork.Delete(k)
		path := k.(string)
		data := v.([]byte)
		// 内存缓存命中就跳过（之前已写过）
		if _, done := coverExists.Load(path); done {
			return true
		}
		if _, err := os.Stat(path); err == nil {
			coverExists.Store(path, struct{}{})
			return true
		}
		if err := os.WriteFile(path, data, 0o644); err == nil {
			coverExists.Store(path, struct{}{})
		}
		return true
	})
}

func issueList(rec Obj) []Obj {
	if v, ok := rec["issues"].([]interface{}); ok {
		out := make([]Obj, 0, len(v))
		for _, x := range v {
			if m, ok := x.(Obj); ok {
				out = append(out, m)
			}
		}
		return out
	}
	if v, ok := rec["issues"].([]Obj); ok {
		return v
	}
	return []Obj{}
}

func setIssues(rec Obj, issues []Obj) {
	// nil slice 序列化成 JSON null，前端直接 t.issues.length 会崩。
	// 统一在这里归一成空数组，所有调用点都受益（含已标记/去重后清空的情况）。
	if issues == nil {
		issues = []Obj{}
	}
	rec["issues"] = issues
}

func getExtra(i Obj) Obj {
	if m, ok := i["extra"].(Obj); ok {
		return m
	}
	return Obj{}
}

func recomputeStatus(rec Obj) Obj {
	renameOn := renameAudioOn()
	vis := 0
	hasHigh := false
	for _, i := range issueList(rec) {
		code := str(i["code"])
		extra := getExtra(i)
		if b, _ := extra["hidden"].(bool); b {
			continue
		}
		if code == "instrumental" {
			continue
		}
		if str(i["level"]) == "info" {
			continue
		}
		if b, _ := extra["rename_only"].(bool); b && !renameOn {
			continue
		}
		vis++
		if str(i["level"]) == "high" {
			hasHigh = true
		}
	}
	rec["issue_count"] = vis
	switch {
	case hasHigh:
		rec["status"] = "bad"
	case vis > 0:
		rec["status"] = "warn"
	default:
		rec["status"] = "ok"
	}
	return rec
}

var renameAudioCache struct {
	mu  sync.Mutex
	at  time.Time
	val bool
}

func renameAudioOn() bool {
	renameAudioCache.mu.Lock()
	defer renameAudioCache.mu.Unlock()
	if time.Since(renameAudioCache.at) < 3*time.Second {
		return renameAudioCache.val
	}
	cfg := loadConfig()
	v, _ := cfg["rename_audio_with_lrc"].(bool)
	renameAudioCache.at = time.Now()
	renameAudioCache.val = v
	return v
}

// invalidateRenameAudioCache 在设置变更后同时清空时间与值，避免 3 秒窗口内读到旧值。
func invalidateRenameAudioCache() {
	renameAudioCache.mu.Lock()
	renameAudioCache.at = time.Time{}
	renameAudioCache.val = false
	renameAudioCache.mu.Unlock()
}

func dropIssue(rec Obj, code string) {
	// 同 dropLyricIssues：nil slice 会序列化成 null 让前端 t.issues.length 崩溃。
	keep := []Obj{}
	for _, i := range issueList(rec) {
		if str(i["code"]) != code {
			keep = append(keep, i)
		}
	}
	setIssues(rec, keep)
}

func addIssue(rec Obj, code, level, detail, fix string, extra Obj) {
	dropIssue(rec, code)
	if extra == nil {
		extra = Obj{}
	}
	label := issueLabels[code]
	if label == "" {
		label = code
	}
	setIssues(rec, append(issueList(rec), Obj{
		"code": code, "label": label, "level": level, "detail": detail, "fix": fix, "extra": extra,
	}))
	recomputeStatus(rec)
}

// ---------------- 逐曲检测 ----------------

func lyricSig(entries []Entry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, fmt.Sprintf("%.1f|%s", math.Round(e.Start*10)/10, normLine(e.Text)))
	}
	return out
}

func lyricDiff(entries []Entry, inlineText string) (int, int, int, bool) {
	other := parseText(normalizeText(inlineText))
	if len(other.Entries) == 0 {
		return 0, 0, 0, false
	}
	a := lyricSig(entries)
	b := lyricSig(other.Entries)
	sa, sb := map[string]bool{}, map[string]bool{}
	for _, x := range a {
		sa[x] = true
	}
	for _, x := range b {
		sb[x] = true
	}
	diff := 0
	for x := range sa {
		if !sb[x] {
			diff++
		}
	}
	for x := range sb {
		if !sa[x] {
			diff++
		}
	}
	limit := int(0.03 * float64(maxInt(len(a), len(b))))
	if limit < 1 {
		limit = 1
	}
	if diff <= limit {
		return len(b), len(a), diff, false
	}
	return len(b), len(a), diff, true
}

func inspectTrack(path, lrcPath string, cfg Obj) Obj {
	biMode := normalizeBiMode(str(cfg["bi"]))
	audio, err := readAudio(path)
	if err != nil {
		// 仍然生成记录，避免整个库里少一首
		audio = &AudioInfo{Path: path, Format: strings.TrimPrefix(fileExt(path), ".")}
	}
	title := strings.TrimSpace(audio.Title)
	artist := strings.TrimSpace(audio.Artist)
	album := strings.TrimSpace(audio.Album)
	dirArtist, dirAlbum, dirDisc, dirAlbumRaw, discDir := parseArtistDir(path)
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	stemClean := stripTrackPrefix(stem)
	albumTagBase, albumTagDisc := splitDisc(album)
	disc := dirDisc
	if disc == 0 {
		disc = albumTagDisc
	}
	trackNo := ""
	m := trackNoRe.FindString(stem)
	if m == "" {
		m = trackNoHeadRe.FindString(stem)
	}
	if m != "" {
		trackNo = normTrackNo(m)
	}
	if title == "" {
		last := stemClean
		if idx := strings.LastIndex(stemClean, " - "); idx >= 0 {
			last = stemClean[idx+3:]
		}
		title = strings.TrimSpace(last)
		if title == "" {
			title = stem
		}
	}
	if artist == "" {
		artist = dirArtist
	}
	if album == "" {
		album = dirAlbum
	}
	albumDisplay := cleanAlbumName(dirAlbum)
	if albumDisplay == "" {
		albumDisplay = cleanAlbumName(albumTagBase)
	}
	if albumDisplay == "" {
		albumDisplay = cleanAlbumName(album)
	}
	if albumDisplay == "" {
		albumDisplay = dirAlbum
		if albumDisplay == "" {
			albumDisplay = album
		}
		if albumDisplay == "" {
			albumDisplay = "未知专辑"
		}
	}
	albumRoot := filepath.Dir(path)
	if discDir != "" {
		albumRoot = filepath.Dir(filepath.Dir(path))
	}
	inlineKey, inlineText := "", ""
	for _, l := range audio.Lyrics {
		if inlineKey == "" {
			inlineKey = l.Key
			inlineText = l.Text
		}
	}
	tagSource := audio.Format
	// FLAC/MP3/M4A 系列均可写回标签与封面（M4A 写回见 m4a_write.go）。
	tagWritable := tagSource == "flac" || tagSource == "mp3" ||
		tagSource == "m4a" || tagSource == "m4b" || tagSource == "mp4"
	coverPath, coverBytes := pickEmbeddedCover(path, audio.Cover)
	if coverPath != "" && len(coverBytes) > 0 {
		// 扫描阶段只登记待写任务，真正写盘交给 flushEmbeddedCovers（单 goroutine）
		embeddedCoverWork.Store(coverPath, coverBytes)
	}
	rec := Obj{
		"id":                  trackID(path),
		"path":                path,
		"rel":                 path,
		"name":                filepath.Base(path),
		"title":               title,
		"artist":              artist,
		"album":               album,
		"album_display":       albumDisplay,
		"disc":                disc,
		"disc_dir":            discDir,
		"track_no":            trackNo,
		"duration":            math.Round(audio.Duration*100) / 100,
		"dir_artist":          dirArtist,
		"dir_album":           dirAlbum,
		"album_dir":           albumRoot,
		"disc_path":           filepath.Dir(path),
		"artist_id":           "",
		"album_id":            "",
		"tag_source":          tagSource,
		"tag_writable":        tagWritable,
		"cover_embedded_path": coverPath,
		"lrc_path":            lrcPath,
		"lrc_name":            lrcNameOf(lrcPath),
		"inline_key":          inlineKey,
		"lrc_encoding":        "",
		"lrc_lines":           0,
		"issues":              []interface{}{},
		"status":              "ok",
		"fixed_actions":       []interface{}{},
		"mtime":               audio.MTime,
	}
	if st, err := os.Stat(path); err == nil {
		rec["mtime"] = st.ModTime().Unix()
	}
	issues := []Obj{}
	push := func(code, level, detail, fix string, extra Obj) {
		label := issueLabels[code]
		if label == "" {
			label = code
		}
		issues = append(issues, Obj{"code": code, "label": label, "level": level,
			"detail": detail, "fix": fix, "extra": extra})
	}
	writeInst, _ := cfg["write_instrumental_lrc"].(bool)
	rawArtist := artist
	if rawArtist == "" {
		if dirArtist != "" && !looksLikeAlbumFolder(dirArtist) {
			rawArtist = dirArtist
		}
	}
	inst, instHit := isInstrumentalName(title, filepath.Base(path), rawArtist)
	rec["instrumental"] = inst
	by := ""
	if inst {
		by = "名目标注"
		if instHit != "" {
			by += "：" + instHit
		}
	}
	rec["instrumental_by"] = by
	if inst && lrcPath == "" && writeInst {
		// 占位歌词必须跟音频同名：用标签标题会撞到同目录里同名的其它 .lrc，
		// 甚至把“纯音乐”挂到别的曲目的歌词上。
		name := stem
		if name == "" {
			name = title
		}
		target := filepath.Join(filepath.Dir(path), safeFilename(name)+".lrc")
		if _, err := os.Stat(target); os.IsNotExist(err) {
			text := fmt.Sprintf(instrumentalLrc, name, artist, albumDisplay)
			if err := os.WriteFile(target, []byte(text), 0o644); err == nil {
				rec["lrc_path"] = target
				rec["lrc_name"] = lrcNameOf(target)
				lrcPath = target
				logf("INFO", "纯音乐写入占位歌词："+target)
			}
		}
	}
	if inst {
		push("instrumental", "low", fmt.Sprintf("纯音乐（%s），无需歌词", orDefault(by, "名目标注")), "", Obj{"instrumental": true})
	}
	if lrcPath == "" && !inst && inlineKey == "" {
		push("lyric_missing", "high", "未找到同名 .lrc 歌词文件", "download_lyric", nil)
	} else if lrcPath == "" && !inst && inlineKey != "" {
		push("inline_only", "info",
			fmt.Sprintf("音频内嵌有歌词（%s），但没有同名 .lrc（仅提醒，可导出一份 .lrc）", inlineKey),
			"export_inline_lyrics", Obj{"inline_key": inlineKey})
		issues[len(issues)-1]["manual"] = true
	}
	if lrcPath != "" {
		if raw, err := os.ReadFile(lrcPath); err == nil {
			info := detectEncoding(raw)
			text := info.Text
			rec["lrc_encoding"] = info.Encoding
			parsed := parseText(text)
			rec["lrc_lines"] = len(parsed.Entries)
			if inlineText != "" && len(parsed.Entries) > 0 {
				if a, b, diff, mismatch := lyricDiff(parsed.Entries, inlineText); mismatch {
					push("inline_mismatch", "info",
						fmt.Sprintf("内嵌歌词与外挂 .lrc 不一致（内嵌 %d 行 / 外挂 %d 行，差异约 %d 行，仅提醒）", a, b, diff),
						"write_inline_lyrics", Obj{"inline_key": inlineKey})
					issues[len(issues)-1]["manual"] = true
				}
			}
			if info.NeedsConvert {
				push("encoding_bad", "high", fmt.Sprintf("编码为 %s：%s", info.Encoding, info.Note),
					"convert_encoding", Obj{"encoding": info.Encoding})
			}
			if !parsed.HasTimeline {
				push("no_timeline", "high", "歌词没有时间轴，无法滚动同步", "download_lyric",
					Obj{"fallback_fix": "report"})
			} else {
				dur, _ := rec["duration"].(float64)
				level, problems := checkTimeline(parsed, dur)
				if len(problems) > 0 && level == "" {
					level = "low"
				}
				if len(problems) > 0 {
					push("timeline_invalid", level, strings.Join(problems, "；"), "repair_timeline",
						Obj{"hidden": true})
				}
			}
			if mp := metaMismatch(parsed, title, artist); len(mp) > 0 {
				push("tag_mismatch", "low", strings.Join(mp, "；"), "fix_lrc_meta", nil)
			}
			ti := strings.TrimSpace(parsed.Meta["ti"])
			kTitle := ""
			if title != "" {
				kTitle = normKey(title)
			}
			if kTitle != "" && !placeholderTiRe.MatchString(kTitle) {
				if ti == "" {
					push("lrc_no_title", "low", "歌词抬头没有歌名（[ti:] 缺失或为占位值）", "fix_lrc_meta",
						Obj{"target_title": title})
				} else {
					kTi := normKey(ti)
					if placeholderTiRe.MatchString(kTi) && kTi != kTitle {
						push("lrc_no_title", "low", fmt.Sprintf("歌词抬头是曲号占位「%s」，不是歌名", ti),
							"fix_lrc_meta", Obj{"target_title": title})
					}
				}
			}
			if len(parsed.Entries) > 0 {
				bp := bilingualProblems(parsed.Entries, bilingualGap)
				if biMode == "merge" {
					// 用户选择“合并”时，中英写在同一行就是目标形态，不再报未统一。
					var keep []pair
					for _, p := range bp {
						if p.Kind != "inline" {
							keep = append(keep, p)
						}
					}
					bp = keep
				}
				dups := duplicateLines(parsed.Entries, dupTsTol)
				if len(bp) > 0 {
					inlines, gaps, orders := 0, 0, 0
					for _, p := range bp {
						switch p.Kind {
						case "inline":
							inlines++
						case "gap":
							gaps++
						case "order":
							orders++
						}
					}
					var bits []string
					if inlines > 0 {
						bits = append(bits, fmt.Sprintf("%d 处中英写在同一行", inlines))
					}
					if gaps > 0 {
						bits = append(bits, fmt.Sprintf("%d 处中英两句各占一条时间轴", gaps))
					}
					if orders > 0 {
						bits = append(bits, fmt.Sprintf("%d 处中文在上（应为英文在上）", orders))
					}
					push("bilingual_unmerged", "low", "中英双语未统一："+strings.Join(bits, "；"),
						"merge_bilingual", Obj{"pairs": len(bp), "dups": len(dups)})
				}
				if len(dups) > 0 {
					push("lyric_duplicated", "low",
						fmt.Sprintf("%d 处歌词重复（同一时间轴出现相同内容）", len(dups)),
						"merge_bilingual", Obj{"dups": len(dups)})
				}
			}
			if n, samples := countTraditional(text); n >= 5 {
				push("traditional_text", "low",
					fmt.Sprintf("歌词正文有 %d 个繁体字（如 %s）", n, strings.Join(samples, "、")),
					"to_simplified", Obj{"count": n})
			}
		} else {
			push("encoding_bad", "high", "歌词读取失败："+err.Error(), "report", nil)
		}
	}
	if title != "" || artist != "" {
		expected := safeFilename(title)
		if artist != "" {
			expected = safeFilename(artist + " - " + title)
		}
		audioStem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		if lrcPath != "" {
			lrcStem := strings.TrimSuffix(filepath.Base(lrcPath), ".lrc")
			allowed := []string{expected, title, stemClean, audioStem, stripTrackPrefix(audioStem)}
			ok := false
			for _, x := range allowed {
				if x != "" && sameAudioName(lrcStem, x) {
					ok = true
					break
				}
			}
			if !ok {
				fix := "rename_lrc"
				extra := Obj{"expected_name": expected + ".lrc"}
				detail := fmt.Sprintf("歌词文件名「%s」与标签「%s」不符（仅提醒）", filepath.Base(lrcPath), expected)
				named := filepath.Join(filepath.Dir(lrcPath), expected+".lrc")
				if _, err := os.Stat(named); err == nil && !absEqual(named, lrcPath) {
					// 目标文件已经存在：直接改名只会撞名失败。改成“改用同名歌词”，
					// 不动磁盘上的任何文件，只把曲目指向已存在的规范歌词。
					fix = "adopt_named_lrc"
					extra = Obj{"target_lrc": named}
					detail = fmt.Sprintf("歌词文件名「%s」与标签不符；同目录已有规范歌词「%s」，可直接改用",
						filepath.Base(lrcPath), expected+".lrc")
				}
				push("filename_mismatch", "info", detail, fix, extra)
			}
		}
		if stemClean != "" && title != "" {
			kStem := audioNameKey(stemClean)
			kTitle := audioNameKey(title)
			kFull := audioNameKey(artist + " - " + title)
			if kStem != "" && !(kStem == kTitle || kStem == kFull ||
				(kTitle != "" && strings.Contains(kStem, kTitle)) || strings.Contains(kTitle, kStem)) {
				name := safeFilename(artist + " - " + title)
				push("filename_mismatch", "low",
					fmt.Sprintf("音频文件名「%s」与标题标签「%s」不符", audioStem, title),
					"rename_audio", Obj{"expected_name": name + filepath.Ext(path), "rename_only": true})
			}
		}
	}
	// 只有当「文件夹名确实像一个歌手目录」且和标签歌手明显不同时才提醒。
	// 目录层级错位（文件夹其实是专辑名/歌名/曲号前缀）时不报，避免误点把歌手标签改坏。
	artistDirMismatch := dirArtist != "" && artist != "" && !looksLikeAlbumFolder(dirArtist) &&
		!isVariousArtist(artist) && !isVariousArtist(dirArtist) &&
		!sameAudioName(artist, dirArtist) &&
		!sameAudioName(dirAlbum, dirArtist) &&
		!sameAudioName(title, dirArtist) &&
		!sameAudioName(stemClean, dirArtist)
	if artistDirMismatch {
		// 纯提醒：不挂任何修复动作。要改真实标签请走「刮削标签」，
		// 不能拿文件夹名覆盖，也不该让批量修复按 code 兜底去改歌词抬头。
		detail := fmt.Sprintf("标签演唱者「%s」与文件夹「%s」不一致（仅提醒；如要修正请点「刮削标签」按平台真实标签写入）", artist, dirArtist)
		push("tag_mismatch", "info", detail, "", Obj{"field": "artist", "current": artist})
	}
	albumCompare := albumTagBase
	if albumCompare == "" {
		albumCompare = album
	}
	albumDirMismatch := dirAlbum != "" && album != "" && !looksLikeAlbumFolder(dirAlbum) &&
		!sameAlbumName(dirAlbum, albumCompare) && !sameAudioName(album, dirAlbum) &&
		!sameAudioName(title, dirAlbum) && !sameAudioName(stemClean, dirAlbum)
	if albumDirMismatch {
		detail := fmt.Sprintf("专辑标签「%s」与文件夹「%s」不一致（仅提醒；如要修正请点「刮削标签」按平台真实标签写入）", album, dirAlbum)
		push("tag_mismatch", "info", detail, "", Obj{"field": "album", "current": album})
	}
	dirArtistOK := dirArtist != "" && !looksLikeAlbumFolder(dirArtist)
	rawArtist = strings.TrimSpace(artist)
	if rawArtist == "" && dirArtistOK {
		rawArtist = strings.TrimSpace(dirArtist)
	}
	pa := parseArtist(rawArtist)
	rec["artist_raw"] = rawArtist
	rec["artist_main"] = pa.Main
	rec["artist_feat"] = pa.Feat
	rec["artist_kind"] = pa.Kind
	rec["artist_id"] = shortHash(artistNormKey(pa.Main))
	rec["album_id"] = shortHash(artistNormKey(pa.Main) + "|" + groupKey(albumDisplay))
	rec["album_artist"] = pa.Main
	rec["album_artist_tag"] = strings.TrimSpace(audio.AlbumArtist)
	rec["album_name"] = albumDisplay
	rec["dir_album_raw"] = dirAlbumRaw
	setIssues(rec, issues)
	recomputeStatus(rec)
	return rec
}

package scan

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

var (
	// coverOnce 确保封面缓存目录只创建一次
	coverOnce sync.Once
	// coverExists 内存缓存已落盘的封面 md5，避免每首都 os.Stat
	coverExists sync.Map // map[string]struct{}
)

// embeddedCoverPath 只算路径、不写盘。路径同时包含音频路径和封面内容签名，
// 同一音频更换封面后不会继续命中旧图。
func embeddedCoverPath(audioPath string, data []byte) string {
	h := sha256.New()
	_, _ = h.Write([]byte(audioPath))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write(data)
	fname := "embedded-" + hex.EncodeToString(h.Sum(nil)) + ".jpg"
	return filepath.Join(store.DataDir(), "covers", fname)
}

// PickEmbeddedCover 扫描阶段算出内嵌封面的落地路径，并返回真正需要落盘的字节。
// 真正写盘由 FlushEmbeddedCovers 在扫描结束后统一做（单 goroutine 批量写入，
// 避免 4 worker 并发 os.MkdirAll / os.Stat / os.WriteFile 打 NAS）。
// 大于 200KB 的封面先缩成 240px 缩略图，避免整张原图常驻内存导致大库爆内存。
func PickEmbeddedCover(audioPath string, data []byte) (string, []byte) {
	if len(data) == 0 || len(data) > media.CoverEmbedMax {
		return "", nil
	}
	p := embeddedCoverPath(audioPath, data)
	if _, done := coverExists.Load(p); done {
		return p, nil
	}
	if _, err := os.Stat(p); err == nil {
		coverExists.Store(p, struct{}{})
		return p, nil
	}
	payload := data
	if len(data) > 200*1024 {
		thumb := media.ThumbnailJPEG(data)
		if len(thumb) == 0 {
			return "", nil
		}
		payload = thumb
	}
	return p, append([]byte(nil), payload...)
}

// EmbeddedCoverWork 扫描阶段暂存的封面写入任务（路径 → bytes）。
// 扫描结束后 FlushEmbeddedCovers 统一落盘。
var EmbeddedCoverWork sync.Map

// FlushEmbeddedCovers 扫描结束后单 goroutine 批量落盘内嵌封面。
func FlushEmbeddedCovers() {
	coverOnce.Do(func() { _ = os.MkdirAll(filepath.Join(store.DataDir(), "covers"), 0o750) })
	EmbeddedCoverWork.Range(func(k, v interface{}) bool {
		// 落盘后立刻从暂存表移除。这张表只是扫描期的缓冲，留着会让所有内嵌封面
		// 字节在进程生命周期内常驻（上千张专辑上百 MB，扫描后内存不回落）。
		// sync.Map 允许在 Range 内 Delete。
		defer EmbeddedCoverWork.Delete(k)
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
		if err := os.WriteFile(path, data, 0o600); err == nil {
			coverExists.Store(path, struct{}{})
		}
		return true
	})
}

// writePlaceholderLrc 写纯音乐占位歌词。新建文件没有留底，所以只做“写后读回校验”：
// 写入报错或内容不一致时由 TxWrite 删除半成品，并把错误返回给调用方记录，
// 不再像旧的硬链接直写那样静默失败。
func writePlaceholderLrc(target, text string) error {
	return store.TxWrite(target, func() error {
		return store.AtomicWrite(target, text)
	}, func(p string) error {
		got, err := os.ReadFile(p) // #nosec G304 -- p 为刚写入的占位歌词
		if err != nil {
			return err
		}
		if string(got) != text {
			return fmt.Errorf("读回内容与写入不一致（写入 %d 字节，读回 %d 字节）", len(text), len(got))
		}
		return nil
	})
}

func IssueList(rec Obj) []Obj {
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

func SetIssues(rec Obj, issues []Obj) {
	// nil slice 序列化成 JSON null，前端直接 t.issues.length 会崩。
	// 统一在这里归一成空数组，所有调用点都受益（含已标记/去重后清空的情况）。
	if issues == nil {
		issues = []Obj{}
	}
	rec["issues"] = issues
}

func GetExtra(i Obj) Obj {
	if m, ok := i["extra"].(Obj); ok {
		return m
	}
	return Obj{}
}

func RecomputeStatus(rec Obj) Obj {
	renameOn := renameAudioOn()
	vis := 0
	hasHigh := false
	for _, i := range IssueList(rec) {
		code := core.Str(i["code"])
		extra := GetExtra(i)
		if b, _ := extra["hidden"].(bool); b {
			continue
		}
		if code == "instrumental" {
			continue
		}
		if core.Str(i["level"]) == "info" {
			continue
		}
		if b, _ := extra["rename_only"].(bool); b && !renameOn {
			continue
		}
		vis++
		if core.Str(i["level"]) == "high" {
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
	cfg := store.LoadConfig()
	v, _ := cfg["rename_audio_with_lrc"].(bool)
	renameAudioCache.at = time.Now()
	renameAudioCache.val = v
	return v
}

// invalidateRenameAudioCache 在设置变更后同时清空时间与值，避免 3 秒窗口内读到旧值。
func InvalidateRenameAudioCache() {
	renameAudioCache.mu.Lock()
	renameAudioCache.at = time.Time{}
	renameAudioCache.val = false
	renameAudioCache.mu.Unlock()
}

func DropIssue(rec Obj, code string) {
	// 同 dropLyricIssues：nil slice 会序列化成 null 让前端 t.issues.length 崩溃。
	keep := []Obj{}
	for _, i := range IssueList(rec) {
		if core.Str(i["code"]) != code {
			keep = append(keep, i)
		}
	}
	SetIssues(rec, keep)
}

func AddIssue(rec Obj, code, level, detail, fix string, extra Obj) {
	DropIssue(rec, code)
	if extra == nil {
		extra = Obj{}
	}
	label := issueLabels[code]
	if label == "" {
		label = code
	}
	SetIssues(rec, append(IssueList(rec), Obj{
		"code": code, "label": label, "level": level, "detail": detail, "fix": fix, "extra": extra,
	}))
	RecomputeStatus(rec)
}

// ---------------- 逐曲检测 ----------------

func lyricSig(entries []Entry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, fmt.Sprintf("%.1f|%s", math.Round(e.Start*10)/10, core.NormLine(e.Text)))
	}
	return out
}

func lyricDiff(entries []Entry, inlineText string) (int, int, int, bool) {
	other := core.ParseText(core.NormalizeText(inlineText))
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
	limit := int(0.03 * float64(core.MaxInt(len(a), len(b))))
	if limit < 1 {
		limit = 1
	}
	if diff <= limit {
		return len(b), len(a), diff, false
	}
	return len(b), len(a), diff, true
}

func InspectTrack(path, lrcPath string, cfg Obj) Obj {
	biMode := core.NormalizeBiMode(core.Str(cfg["bi"]))
	audio, err := media.ReadAudio(path)
	if err != nil {
		// 仍然生成记录，避免整个库里少一首
		audio = &media.AudioInfo{Path: path, Format: strings.TrimPrefix(fileExt(path), ".")}
	}
	title := strings.TrimSpace(audio.Title)
	artist := strings.TrimSpace(audio.Artist)
	album := strings.TrimSpace(audio.Album)
	// 保存音频标签原值：补 LRC 抬头和抬头一致性检测只认元数据，
	// 不能用下面按文件名/目录兜底后的显示值（title/artist/album）。
	tagTitle, tagArtist, tagAlbum := title, artist, album
	tagTrack := normTrackNo(audio.Track)
	dirArtist, dirAlbum, dirDisc, dirAlbumRaw, discDir := ParseArtistDir(path)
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
	// 专辑显示名：标签优先，目录只做兜底。裸目录名不再直接当专辑名，
	// 避免平铺目录（如 /音乐/2）被显示成一张叫「2」的专辑。
	albumDisplay := AlbumDisplayName(albumTagBase, dirAlbum)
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
	// FLAC/MP3/M4A/WAV/APE 可完整写回；DSF 走完整 ID3；DFF 仅支持标题/歌手。
	tagWritable := tagSource == "flac" || tagSource == "mp3" ||
		tagSource == "m4a" || tagSource == "m4b" || tagSource == "mp4" ||
		tagSource == "wav" || tagSource == "ape" ||
		tagSource == "dsf" || tagSource == "dff"
	coverPath, coverBytes := PickEmbeddedCover(path, audio.Cover)
	if coverPath != "" && len(coverBytes) > 0 {
		// 扫描阶段只登记待写任务，真正写盘交给 FlushEmbeddedCovers（单 goroutine）
		EmbeddedCoverWork.Store(coverPath, coverBytes)
	}
	rec := Obj{
		"id":                  TrackID(path),
		"path":                path,
		"name":                filepath.Base(path),
		"title":               title,
		"artist":              artist,
		"album":               album,
		"tag_title":           tagTitle,
		"tag_artist":          tagArtist,
		"tag_album":           tagAlbum,
		"tag_track":           tagTrack,
		"album_display":       albumDisplay,
		"disc":                disc,
		"disc_dir":            discDir,
		"track_no":            trackNo,
		"duration":            math.Round(audio.Duration*100) / 100,
		"dir_artist":          dirArtist,
		"dir_album":           dirAlbum,
		"album_dir":           albumRoot,
		"artist_id":           "",
		"album_id":            "",
		"tag_source":          tagSource,
		"tag_writable":        tagWritable,
		"cover_embedded_path": coverPath,
		"lrc_path":            lrcPath,
		"lrc_name":            core.LrcNameOf(lrcPath),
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
		if dirArtist != "" && !LooksLikeAlbumFolder(dirArtist) {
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
		target := filepath.Join(filepath.Dir(path), core.SafeFilename(name)+".lrc")
		unlock := store.LockPath(target)
		if _, err := os.Stat(target); os.IsNotExist(err) {
			text := fmt.Sprintf(InstrumentalLrc, name, artist, albumDisplay)
			// 走写入事务：写临时文件 → 顶替 → 读回逐字节比对，失败自动删掉半成品。
			// 以前这里是“硬链接直写 + 失败静默”，在 exFAT/SMB 这类不支持硬链接的盘上
			// 会永远建不出占位歌词且不留任何痕迹。
			if werr := writePlaceholderLrc(target, text); werr == nil {
				rec["lrc_path"] = target
				rec["lrc_name"] = core.LrcNameOf(target)
				lrcPath = target
				Logf("INFO", "纯音乐写入占位歌词："+target)
			} else {
				Logf("WARN", "纯音乐占位歌词写入失败："+target+"："+werr.Error())
				rec["lrc_write_error"] = werr.Error()
			}
		}
		unlock()
	}
	if inst {
		push("instrumental", "low", fmt.Sprintf("纯音乐（%s），无需歌词", core.OrDefault(by, "名目标注")), "", Obj{"instrumental": true})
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
		if raw, err := os.ReadFile(lrcPath); err == nil { // #nosec G304 -- lrcPath 由已入库音频路径推导，且仅用于读取歌词
			info := core.DetectEncoding(raw)
			text := info.Text
			rec["lrc_encoding"] = info.Encoding
			parsed := core.ParseText(text)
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
				level, problems := core.CheckTimeline(parsed, dur)
				if len(problems) > 0 && level == "" {
					level = "low"
				}
				if len(problems) > 0 {
					push("timeline_invalid", level, strings.Join(problems, "；"), "repair_timeline",
						Obj{"hidden": true})
				}
			}
			if mp := core.MetaMismatch(parsed, tagTitle, tagArtist, tagAlbum); len(mp) > 0 {
				push("tag_mismatch", "low", strings.Join(mp, "；"), "fix_lrc_meta", nil)
			}
			ti := strings.TrimSpace(parsed.Meta["ti"])
			kTitle := ""
			if tagTitle != "" {
				kTitle = core.NormKey(tagTitle)
			}
			if kTitle != "" && !core.PlaceholderTiRe.MatchString(kTitle) {
				if ti == "" {
					push("lrc_no_title", "low", "歌词抬头没有歌名（[ti:] 缺失或为占位值）", "fix_lrc_meta",
						Obj{"target_title": tagTitle})
				} else {
					kTi := core.NormKey(ti)
					if core.PlaceholderTiRe.MatchString(kTi) && kTi != kTitle {
						push("lrc_no_title", "low", fmt.Sprintf("歌词抬头是曲号占位「%s」，不是歌名", ti),
							"fix_lrc_meta", Obj{"target_title": tagTitle})
					}
				}
			}
			var missMeta []string
			if strings.TrimSpace(tagArtist) != "" && strings.TrimSpace(parsed.Meta["ar"]) == "" {
				missMeta = append(missMeta, "歌手 [ar:]")
			}
			if strings.TrimSpace(tagAlbum) != "" && strings.TrimSpace(parsed.Meta["al"]) == "" {
				missMeta = append(missMeta, "专辑 [al:]")
			}
			if len(missMeta) > 0 {
				push("lrc_meta_missing", "low", "歌词抬头缺少"+strings.Join(missMeta, "、"),
					"fix_lrc_meta", nil)
			}
			if len(parsed.Entries) > 0 {
				bp := core.BilingualProblems(parsed.Entries, core.BilingualGap)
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
				dups := core.DuplicateLines(parsed.Entries, core.DupTsTol)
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
			if n, samples := core.CountTraditional(text); n >= 5 {
				push("traditional_text", "low",
					fmt.Sprintf("歌词正文有 %d 个繁体字（如 %s）", n, strings.Join(samples, "、")),
					"to_simplified", Obj{"count": n})
			}
		} else {
			push("encoding_bad", "high", "歌词读取失败："+err.Error(), "report", nil)
		}
	}
	audioStem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if lrcPath != "" {
		lrcName := filepath.Base(lrcPath)
		lrcStem := strings.TrimSuffix(lrcName, filepath.Ext(lrcName))
		if !strings.EqualFold(lrcStem, audioStem) {
			target := audioStem + ".lrc"
			fix := "rename_lrc"
			extra := Obj{"expected_name": target}
			detail := fmt.Sprintf("歌词文件名「%s」与音频「%s」不一致", filepath.Base(lrcPath), filepath.Base(path))
			targetPath := filepath.Join(filepath.Dir(lrcPath), target)
			if _, err := os.Stat(targetPath); err == nil && !core.AbsEqual(targetPath, lrcPath) {
				fix = "adopt_named_lrc"
				extra = Obj{"target_lrc": targetPath}
				detail = fmt.Sprintf("歌词文件名「%s」与音频「%s」不一致；同目录已有同名歌词「%s」，可直接改用",
					filepath.Base(lrcPath), filepath.Base(path), target)
			}
			push("filename_mismatch", "low", detail, fix, extra)
		}
	}
	// 音频文件名与标题标签的差异不再单独提示；文件名只保留
	// 「歌词主文件名与音频主文件名」这一条确定性检查。
	// 只有当「文件夹名确实像一个歌手目录」且和标签歌手明显不同时才提醒。
	// 目录层级错位（文件夹其实是专辑名/歌名/曲号前缀）时不报，避免误点把歌手标签改坏。
	artistDirMismatch := dirArtist != "" && artist != "" && !LooksLikeAlbumFolder(dirArtist) &&
		!IsVariousArtist(artist) && !IsVariousArtist(dirArtist) &&
		!SameAudioName(artist, dirArtist) &&
		!SameAudioName(dirAlbum, dirArtist) &&
		!SameAudioName(title, dirArtist) &&
		!SameAudioName(stemClean, dirArtist)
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
	albumDirMismatch := dirAlbum != "" && album != "" && !LooksLikeAlbumFolder(dirAlbum) &&
		!sameAlbumName(dirAlbum, albumCompare) && !SameAudioName(album, dirAlbum) &&
		!SameAudioName(title, dirAlbum) && !SameAudioName(stemClean, dirAlbum)
	if albumDirMismatch {
		detail := fmt.Sprintf("专辑标签「%s」与文件夹「%s」不一致（仅提醒；如要修正请点「刮削标签」按平台真实标签写入）", album, dirAlbum)
		push("tag_mismatch", "info", detail, "", Obj{"field": "album", "current": album})
	}
	dirArtistOK := dirArtist != "" && !LooksLikeAlbumFolder(dirArtist)
	rawArtist = strings.TrimSpace(artist)
	if rawArtist == "" && dirArtistOK {
		rawArtist = strings.TrimSpace(dirArtist)
	}
	pa := parseArtist(rawArtist)
	rec["artist_raw"] = rawArtist
	rec["artist_main"] = pa.Main
	rec["artist_feat"] = pa.Feat
	rec["artist_kind"] = pa.Kind
	rec["artist_id"] = shortHash(ArtistNormKey(pa.Main))
	rec["album_id"] = shortHash(ArtistNormKey(pa.Main) + "|" + groupKey(albumDisplay))
	rec["album_artist"] = pa.Main
	rec["album_artist_tag"] = strings.TrimSpace(audio.AlbumArtist)
	rec["album_name"] = albumDisplay
	rec["dir_album_raw"] = dirAlbumRaw
	SetIssues(rec, issues)
	RecomputeStatus(rec)
	return rec
}

package scan

// 逐曲检测：标签解读、封面引用、问题收集与音频读取失败标记。
import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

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
	return inspectTrackWithCovers(path, lrcPath, cfg, nil, nil)
}

// InspectTrackWithHint 与 InspectTrack 相同，额外带一条「歌词来源」提示。
// 目前只认 hint["lrc_trans"]（布尔）：为 true/false 时表示这个应用已经知道
// 这份歌词有没有合入平台官方译文，nil 表示未知（手工放进来的歌词、外站歌词都属此列）。
func InspectTrackWithHint(path, lrcPath string, cfg, hint Obj) Obj {
	return inspectTrackWithCovers(path, lrcPath, cfg, nil, hint)
}

// audioReadErrorKey 是 InspectTrack 的内部状态，不写曲库。RecheckTrack 需要知道
// 「这条记录是读音频失败后的兜底记录」才能避免把旧封面当成主动删除。
const audioReadErrorKey = "_audio_read_error"

// AudioReadFailed 判断本次 InspectTrack 是否读音频失败。
func AudioReadFailed(rec Obj) bool {
	if rec == nil {
		return false
	}
	_, ok := rec[audioReadErrorKey]
	return ok
}

// ClearAudioReadError 清掉内部标记，避免它被写进曲库或参与三方合并。
func ClearAudioReadError(rec Obj) {
	delete(rec, audioReadErrorKey)
}

// inspectCtx 是单曲检测的全部中间状态。检测分「读标签 → 建记录 → 查歌词 →
// 查文件名 → 收尾」五步，状态挂在 ctx 上，push 统一收集问题。
type inspectCtx struct {
	path    string
	lrcPath string
	cfg     Obj
	covers  *embeddedCoverSession

	biMode    string
	writeInst bool
	// transKnown/trans 来自 InspectTrackWithHint：true 表示这份歌词合入了平台官方译文。
	// 只有来源明确的歌词才走加权判定，未知来源照旧按形态判。
	transKnown bool
	trans      bool

	audio   *media.AudioInfo
	readErr error

	stem         string
	dirArtist    string
	dirAlbum     string
	dirDisc      int
	dirAlbumRaw  string
	discDir      string
	disc         int
	trackNo      string
	albumTagBase string
	albumTagDisc int

	title     string
	artist    string
	album     string
	tagTitle  string
	tagArtist string
	tagAlbum  string
	tagTrack  string

	albumDisplay string
	albumRoot    string

	inlineKey  string
	inlineText string

	tagSource   string
	tagWritable bool

	coverPath string
	coverHash string

	inst    bool
	instHit string
	instBy  string

	rec    Obj
	issues []Obj
}

func inspectTrackWithCovers(path, lrcPath string, cfg Obj, covers *embeddedCoverSession, hint Obj) Obj {
	writeInst, _ := cfg["write_instrumental_lrc"].(bool)
	c := &inspectCtx{
		path:      path,
		lrcPath:   lrcPath,
		cfg:       cfg,
		covers:    covers,
		biMode:    core.NormalizeBiMode(core.Str(cfg["bi"])),
		writeInst: writeInst,
	}
	if v, ok := hint["lrc_trans"].(bool); ok {
		c.transKnown, c.trans = true, v
	}
	c.loadAudio()
	c.deriveNames()
	c.attachCover()
	c.buildRecord()
	c.detectInstrumental()
	c.writePlaceholderLrcIfNeeded()
	c.checkLyrics()
	c.checkFilename()
	c.finish()
	return c.rec
}

// loadAudio 读标签，并把「标签原值」与「按文件名/目录兜底后的显示值」分开存。
func (c *inspectCtx) loadAudio() {
	c.audio, c.readErr = media.ReadAudio(c.path)
	if c.readErr != nil {
		// 仍然生成记录，避免整个库里少一首
		c.audio = &media.AudioInfo{Path: c.path, Format: strings.TrimPrefix(fileExt(c.path), ".")}
	}
	c.title = strings.TrimSpace(c.audio.Title)
	c.artist = strings.TrimSpace(c.audio.Artist)
	c.album = strings.TrimSpace(c.audio.Album)
	// 保存音频标签原值：补 LRC 抬头和抬头一致性检测只认元数据，
	// 不能用下面按文件名/目录兜底后的显示值（title/artist/album）。
	c.tagTitle, c.tagArtist, c.tagAlbum = c.title, c.artist, c.album
	c.tagTrack = normTrackNo(c.audio.Track)
	c.dirArtist, c.dirAlbum, c.dirDisc, c.dirAlbumRaw, c.discDir = ParseArtistDir(c.path)
	c.stem = strings.TrimSuffix(filepath.Base(c.path), filepath.Ext(c.path))
	c.albumTagBase, c.albumTagDisc = splitDisc(c.album)
	c.disc = c.dirDisc
	if c.disc == 0 {
		c.disc = c.albumTagDisc
	}
	c.trackNo = trackNoFromStem(c.stem)
	if c.title == "" {
		c.title = titleFromStem(c.stem, c.artist, c.dirArtist)
	}
	if c.artist == "" {
		c.artist = c.dirArtist
	}
	if c.album == "" {
		c.album = c.dirAlbum
	}
}

// trackNoFromStem 从文件名里认曲号：先认「01 - 」「01.」，再认开头纯数字。
func trackNoFromStem(stem string) string {
	m := trackNoRe.FindString(stem)
	if m == "" {
		m = trackNoHeadRe.FindString(stem)
	}
	if m == "" {
		return ""
	}
	return normTrackNo(m)
}

// deriveNames 计算专辑显示名、专辑根目录与内嵌歌词抬头。
func (c *inspectCtx) deriveNames() {
	// 专辑显示名：标签优先，目录只做兜底。裸目录名不再直接当专辑名，
	// 避免平铺目录（如 /音乐/2）被显示成一张叫「2」的专辑。
	c.albumDisplay = AlbumDisplayName(c.albumTagBase, c.dirAlbum)
	c.albumRoot = filepath.Dir(c.path)
	if c.discDir != "" {
		c.albumRoot = filepath.Dir(filepath.Dir(c.path))
	}
	for _, l := range c.audio.Lyrics {
		if c.inlineKey == "" {
			c.inlineKey = l.Key
			c.inlineText = l.Text
		}
	}
	c.tagSource = c.audio.Format
	// FLAC/MP3/M4A/WAV/APE 可完整写回；DSF 走完整 ID3；DFF 仅支持标题/歌手。
	c.tagWritable = c.tagSource == "flac" || c.tagSource == "mp3" ||
		c.tagSource == "m4a" || c.tagSource == "m4b" || c.tagSource == "mp4" ||
		c.tagSource == "wav" || c.tagSource == "ape" ||
		c.tagSource == "dsf" || c.tagSource == "dff"
}

// attachCover 取内嵌封面并算出内容寻址哈希。
func (c *inspectCtx) attachCover() {
	if c.covers != nil {
		c.coverPath, _ = c.covers.pick(c.path, c.audio.Cover)
	} else {
		var coverBytes []byte
		c.coverPath, coverBytes = PickEmbeddedCover(c.path, c.audio.Cover)
		if c.coverPath != "" && len(coverBytes) > 0 {
			// 单曲调用沿用全局暂存；全库扫描由独立 session 管理，避免跨扫描残留。
			EmbeddedCoverWork.Store(c.coverPath, coverBytes)
		}
	}
	if c.coverPath != "" {
		c.coverHash = strings.TrimSuffix(filepath.Base(c.coverPath), ".jpg")
	}
}

// buildRecord 拼出曲目记录骨架。
func (c *inspectCtx) buildRecord() {
	c.rec = Obj{
		"id":                  TrackID(c.path),
		"path":                c.path,
		"name":                filepath.Base(c.path),
		"title":               c.title,
		"artist":              c.artist,
		"album":               c.album,
		"tag_title":           c.tagTitle,
		"tag_artist":          c.tagArtist,
		"tag_album":           c.tagAlbum,
		"tag_track":           c.tagTrack,
		"album_display":       c.albumDisplay,
		"disc":                c.disc,
		"disc_dir":            c.discDir,
		"track_no":            c.trackNo,
		"duration":            math.Round(c.audio.Duration*100) / 100,
		"dir_artist":          c.dirArtist,
		"dir_album":           c.dirAlbum,
		"album_dir":           c.albumRoot,
		"artist_id":           "",
		"album_id":            "",
		"tag_source":          c.tagSource,
		"tag_writable":        c.tagWritable,
		"cover_embedded_path": c.coverPath,
		"cover_hash":          c.coverHash,
		"lrc_path":            c.lrcPath,
		"lrc_name":            core.LrcNameOf(c.lrcPath),
		"inline_key":          c.inlineKey,
		"lrc_encoding":        "",
		"lrc_lines":           0,
		"issues":              []interface{}{},
		"status":              "ok",
		"fixed_actions":       []interface{}{},
		"mtime":               c.audio.MTime,
	}
	if c.readErr != nil {
		// 只作单曲复检的内部信号：读音频失败时封面字段是空的，不能据此判断
		// 用户真的删掉了内嵌封面。全库扫描会在写库前清掉这个字段。
		c.rec[audioReadErrorKey] = c.readErr.Error()
	}
	if st, err := os.Stat(c.path); err == nil {
		c.rec["mtime"] = st.ModTime().Unix()
	}
}

// push 收集一条问题。
func (c *inspectCtx) push(code, level, detail, fix string, extra Obj) {
	label := issueLabels[code]
	if label == "" {
		label = code
	}
	c.issues = append(c.issues, Obj{"code": code, "label": label, "level": level,
		"detail": detail, "fix": fix, "extra": extra})
}

// pushManual 收集一条需要人工确认的问题（不会自动修）。
func (c *inspectCtx) pushManual(code, level, detail, fix string, extra Obj) {
	c.push(code, level, detail, fix, extra)
	c.issues[len(c.issues)-1]["manual"] = true
}

// detectInstrumental 判断是否纯音乐并记下判定来源。
func (c *inspectCtx) detectInstrumental() {
	rawArtist := c.artist
	if rawArtist == "" {
		if c.dirArtist != "" && !LooksLikeAlbumFolder(c.dirArtist) {
			rawArtist = c.dirArtist
		}
	}
	c.inst, c.instHit = isInstrumentalName(c.title, filepath.Base(c.path), rawArtist)
	c.rec["instrumental"] = c.inst
	if c.inst {
		c.instBy = "名目标注"
		if c.instHit != "" {
			c.instBy += "：" + c.instHit
		}
	}
	c.rec["instrumental_by"] = c.instBy
}

// writePlaceholderLrcIfNeeded 给没歌词的纯音乐写占位歌词（受开关控制）。
func (c *inspectCtx) writePlaceholderLrcIfNeeded() {
	if !c.inst || c.lrcPath != "" || !c.writeInst {
		return
	}
	// 占位歌词必须跟音频同名：用标签标题会撞到同目录里同名的其它 .lrc，
	// 甚至把“纯音乐”挂到别的曲目的歌词上。
	name := c.stem
	if name == "" {
		name = c.title
	}
	target := filepath.Join(filepath.Dir(c.path), core.SafeFilename(name)+".lrc")
	unlock := store.LockPath(target)
	if _, err := os.Stat(target); os.IsNotExist(err) {
		text := fmt.Sprintf(InstrumentalLrc, name, c.artist, c.albumDisplay)
		// 走写入事务：写临时文件 → 顶替 → 读回逐字节比对，失败自动删掉半成品。
		// 以前这里是“硬链接直写 + 失败静默”，在 exFAT/SMB 这类不支持硬链接的盘上
		// 会永远建不出占位歌词且不留任何痕迹。
		if werr := writePlaceholderLrc(target, text); werr == nil {
			c.rec["lrc_path"] = target
			c.rec["lrc_name"] = core.LrcNameOf(target)
			c.lrcPath = target
			Logf("INFO", "Instrumental: writing placeholder lyrics: "+target)
		} else {
			Logf("WARN", "Failed to write placeholder lyrics for instrumental: "+target+"："+werr.Error())
			c.rec["lrc_write_error"] = werr.Error()
		}
	}
	unlock()
}

// checkLyrics 分发歌词相关检查。
func (c *inspectCtx) checkLyrics() {
	if c.inst {
		c.push("instrumental", "low", fmt.Sprintf("纯音乐（%s），无需歌词", core.OrDefault(c.instBy, "名目标注")), "", Obj{"instrumental": true})
	}
	if c.lrcPath == "" && !c.inst && c.inlineKey == "" {
		c.push("lyric_missing", "high", "未找到同名 .lrc 歌词文件", "download_lyric", nil)
	} else if c.lrcPath == "" && !c.inst && c.inlineKey != "" {
		c.pushManual("inline_only", "info",
			fmt.Sprintf("音频内嵌有歌词（%s），但没有同名 .lrc（仅提醒，可导出一份 .lrc）", c.inlineKey),
			"export_inline_lyrics", Obj{"inline_key": c.inlineKey})
	}
	if c.lrcPath != "" {
		c.checkLrcFile()
	}
}

// checkLrcFile 读外挂歌词并逐项检查。
func (c *inspectCtx) checkLrcFile() {
	raw, err := os.ReadFile(c.lrcPath) // #nosec G304 -- lrcPath 由已入库音频路径推导，且仅用于读取歌词
	if err != nil {
		c.push("encoding_bad", "high", "歌词读取失败："+err.Error(), "report", nil)
		return
	}
	info := core.DetectEncoding(raw)
	text := info.Text
	c.rec["lrc_encoding"] = info.Encoding
	parsed := core.ParseText(text)
	c.rec["lrc_lines"] = len(parsed.Entries)
	// 判重（DuplicateLyrics）用的指纹在这里顺手算掉：扫描本来就要读
	// 歌词正文，存进记录后判重不必再逐首 os.ReadFile 一遍，
	// 增量扫描「不读全部歌词」的优化才不会被判重抵消。
	c.rec["lrc_fp"] = lyricFingerprint(text)
	c.checkInlineDiff(parsed)
	if info.NeedsConvert {
		c.push("encoding_bad", "high", fmt.Sprintf("编码为 %s：%s", info.Encoding, info.Note),
			"convert_encoding", Obj{"encoding": info.Encoding})
	}
	if !parsed.HasTimeline {
		c.push("no_timeline", "high", "歌词没有时间轴，无法滚动同步", "download_lyric",
			Obj{"fallback_fix": "report"})
	}
	// 不再生成 timeline_invalid（「时间轴异常」）提醒：该判定把长尾奏/纯音乐
	// 结尾的正常留白误报成错位，却放过真正整体错位的场景，方向偏且价值低。
	// 保留 CheckTimeline / repair_timeline 等代码以兼容历史库里已存的同类提醒。
	c.checkLrcMeta(parsed)
	c.checkBilingual(parsed)
	if n, samples := core.CountTraditional(text); n >= 5 {
		c.push("traditional_text", "low",
			fmt.Sprintf("歌词正文有 %d 个繁体字（如 %s）", n, strings.Join(samples, "、")),
			"to_simplified", Obj{"count": n})
	}
}

// checkInlineDiff 比对内嵌歌词与外挂 .lrc 的正文。
func (c *inspectCtx) checkInlineDiff(parsed core.Parsed) {
	if c.inlineText == "" || len(parsed.Entries) == 0 {
		return
	}
	if a, b, diff, mismatch := lyricDiff(parsed.Entries, c.inlineText); mismatch {
		c.pushManual("inline_mismatch", "info",
			fmt.Sprintf("内嵌歌词与外挂 .lrc 不一致（内嵌 %d 行 / 外挂 %d 行，差异约 %d 行，仅提醒）", a, b, diff),
			"write_inline_lyrics", Obj{"inline_key": c.inlineKey})
	}
}

// checkLrcMeta 检查抬头与标签的一致性。
func (c *inspectCtx) checkLrcMeta(parsed core.Parsed) {
	if mp := core.MetaMismatch(parsed, c.tagTitle, c.tagArtist, c.tagAlbum); len(mp) > 0 {
		c.push("tag_mismatch", "low", strings.Join(mp, "；"), "fix_lrc_meta", nil)
	}
	c.checkLrcTitle(parsed)
	var missMeta []string
	if strings.TrimSpace(c.tagArtist) != "" && strings.TrimSpace(parsed.Meta["ar"]) == "" {
		missMeta = append(missMeta, "歌手 [ar:]")
	}
	if strings.TrimSpace(c.tagAlbum) != "" && strings.TrimSpace(parsed.Meta["al"]) == "" {
		missMeta = append(missMeta, "专辑 [al:]")
	}
	if len(missMeta) > 0 {
		c.push("lrc_meta_missing", "low", "歌词抬头缺少"+strings.Join(missMeta, "、"),
			"fix_lrc_meta", nil)
	}
}

// checkLrcTitle 检查 [ti:] 缺失或只是曲号占位。
func (c *inspectCtx) checkLrcTitle(parsed core.Parsed) {
	ti := strings.TrimSpace(parsed.Meta["ti"])
	kTitle := ""
	if c.tagTitle != "" {
		kTitle = core.NormKey(c.tagTitle)
	}
	if kTitle == "" || core.PlaceholderTiRe.MatchString(kTitle) {
		return
	}
	if ti == "" {
		c.push("lrc_no_title", "low", "歌词抬头没有歌名（[ti:] 缺失或为占位值）", "fix_lrc_meta",
			Obj{"target_title": c.tagTitle})
		return
	}
	kTi := core.NormKey(ti)
	if core.PlaceholderTiRe.MatchString(kTi) && kTi != kTitle {
		c.push("lrc_no_title", "low", fmt.Sprintf("歌词抬头是曲号占位「%s」，不是歌名", ti),
			"fix_lrc_meta", Obj{"target_title": c.tagTitle})
	}
}

// checkBilingual 检查中英混排与重复行。
func (c *inspectCtx) checkBilingual(parsed core.Parsed) {
	if len(parsed.Entries) == 0 {
		return
	}
	bp := core.BilingualProblems(parsed.Entries, core.BilingualGap)
	if c.biMode == "merge" {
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
		c.pushBilingualParts(bp, len(dups))
	}
	if len(dups) > 0 {
		c.push("lyric_duplicated", "low",
			fmt.Sprintf("%d 处歌词重复（同一时间轴出现相同内容）", len(dups)),
			"merge_bilingual", Obj{"dups": len(dups)})
	}
}

// splitBilingual 按「有没有官方译文这个真值证据」把配对分成两堆：
// strong 可直接整理；weak 只提示。
// 判据统一成「只有平台确实给过译文才算强证据」：这时双行必然是原句+译文，可以放心
// 整理。来源未知与「确认没有译文」同档——两者都是「没有证据」，不能因为歌词是从
// 别处拷来的就换个标准；没有证据时中英分行更可能是原词本来就夹英文、或粉丝加的
// 注脚，按「双语未整理」提供一键整理会把原词改成「英文在上、中文在下」的译文格式。
func splitBilingual(bp []pair, transKnown, trans bool) (strong, weak []pair) {
	for _, p := range bp {
		if p.Kind == "inline" || !(transKnown && trans) {
			weak = append(weak, p)
			continue
		}
		strong = append(strong, p)
	}
	return strong, weak
}

// pushBilingualParts 按 inline/gap/order 三类分别计数，再分成两级问题：
// 强形态（中英各占一条时间轴、顺序不对）报 bilingual_unmerged，可直接整理；
// 弱形态（中英写在同一行）报 bilingual_suspect，只做提醒——同行混排分不清
// 「合并式译文」和「原句本来就中英混写」，不该和确定的双语混为一谈。
// 已知没有官方译文时，gap/order 也归到弱形态（见 splitBilingual）。
func (c *inspectCtx) pushBilingualParts(bp []pair, dups int) {
	strong, weak := splitBilingual(bp, c.transKnown, c.trans)
	gaps, orders := 0, 0
	for _, p := range strong {
		switch p.Kind {
		case "gap":
			gaps++
		case "order":
			orders++
		}
	}
	inlines, downgraded := 0, 0
	for _, p := range weak {
		if p.Kind == "inline" {
			inlines++
			continue
		}
		downgraded++
	}
	if gaps > 0 || orders > 0 {
		var bits []string
		if gaps > 0 {
			bits = append(bits, fmt.Sprintf("%d 处中英两句各占一条时间轴", gaps))
		}
		if orders > 0 {
			bits = append(bits, fmt.Sprintf("%d 处中文在上（应为英文在上）", orders))
		}
		c.push("bilingual_unmerged", "low",
			"平台有官方译文，但中英双语未统一："+strings.Join(bits, "；"),
			"merge_bilingual", Obj{"pairs": gaps + orders, "dups": dups})
	}
	if inlines > 0 || downgraded > 0 {
		var bits []string
		if inlines > 0 {
			bits = append(bits, fmt.Sprintf("%d 处中英写在同一行", inlines))
		}
		if downgraded > 0 {
			// 没有真值证据时不替用户下结论：确认没有译文的与来源未知的，都只说
			// 「没有证据」，引导用户自己看，而不是让他以为这一定是原词。
			why := "未确认有官方译文"
			if c.transKnown && !c.trans {
				why = "没有官方译文"
			}
			bits = append(bits, fmt.Sprintf("%d 处中英分行但%s（多半是原词或注脚）", downgraded, why))
		}
		c.push("bilingual_suspect", "low", "疑似双语："+strings.Join(bits, "；"),
			"merge_bilingual", Obj{"pairs": inlines + downgraded, "dups": dups})
	}
}

// checkFilename 检查歌词文件名是否与音频同名，并给出可直接采用的替代文件。
func (c *inspectCtx) checkFilename() {
	if c.lrcPath == "" {
		return
	}
	audioStem := strings.TrimSuffix(filepath.Base(c.path), filepath.Ext(c.path))
	lrcName := filepath.Base(c.lrcPath)
	lrcStem := strings.TrimSuffix(lrcName, filepath.Ext(lrcName))
	if strings.EqualFold(lrcStem, audioStem) {
		return
	}
	// 音频文件名与标题标签的差异不再单独提示；文件名只保留
	// 「歌词主文件名与音频主文件名」这一条确定性检查。
	target := audioStem + ".lrc"
	fix := "rename_lrc"
	extra := Obj{"expected_name": target}
	detail := fmt.Sprintf("歌词文件名「%s」与音频「%s」不一致", filepath.Base(c.lrcPath), filepath.Base(c.path))
	targetPath := filepath.Join(filepath.Dir(c.lrcPath), target)
	if _, err := os.Stat(targetPath); err == nil && !core.AbsEqual(targetPath, c.lrcPath) {
		fix = "adopt_named_lrc"
		extra = Obj{"target_lrc": targetPath}
		detail = fmt.Sprintf("歌词文件名「%s」与音频「%s」不一致；同目录已有同名歌词「%s」，可直接改用",
			filepath.Base(c.lrcPath), filepath.Base(c.path), target)
	}
	c.push("filename_mismatch", "low", detail, fix, extra)
}

// finish 解析歌手/专辑标识并落问题清单。
func (c *inspectCtx) finish() {
	// 只有当「文件夹名确实像一个歌手目录」且和标签歌手明显不同时才提醒。
	// 目录层级错位（文件夹其实是专辑名/歌名/曲号前缀）时不报，避免误点把歌手标签改坏。
	// 不再生成「文件夹名 vs 音频标签」的 tag_mismatch 纯提醒（歌手/专辑两个维度）。
	// 命名习惯（中英文别名、群星合辑等）差异导致该类提醒价值低且无法自动修复。
	// LRC 抬头 vs 标签不符（core.MetaMismatch，low 级、可修复）仍然保留。
	dirArtistOK := c.dirArtist != "" && !LooksLikeAlbumFolder(c.dirArtist)
	rawArtist := strings.TrimSpace(c.artist)
	if rawArtist == "" && dirArtistOK {
		rawArtist = strings.TrimSpace(c.dirArtist)
	}
	pa := parseArtist(rawArtist)
	c.rec["artist_raw"] = rawArtist
	c.rec["artist_main"] = pa.Main
	c.rec["artist_feat"] = pa.Feat
	c.rec["artist_kind"] = pa.Kind
	c.rec["artist_id"] = shortHash(ArtistNormKey(pa.Main))
	c.rec["album_id"] = shortHash(ArtistNormKey(pa.Main) + "|" + groupKey(c.albumDisplay))
	c.rec["album_artist"] = pa.Main
	c.rec["album_artist_tag"] = strings.TrimSpace(c.audio.AlbumArtist)
	c.rec["album_name"] = c.albumDisplay
	c.rec["dir_album_raw"] = c.dirAlbumRaw
	// 来源标记要原样写回记录：全库扫描的三方合并按「旧记录有、新记录没有」删字段，
	// 不写回来，重扫一次这个证据就丢了，「平台明确没有译文」的降级判断随之失效。
	if c.transKnown {
		c.rec["lrc_trans"] = c.trans
	}
	SetIssues(c.rec, c.issues)
	RecomputeStatus(c.rec)
}

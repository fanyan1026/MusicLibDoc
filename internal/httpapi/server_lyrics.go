package httpapi

// 歌词相关路由：读取/编辑/保存/偏移与歌词预览。

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func (s *Server) handleLyrics(w http.ResponseWriter, r *http.Request) {
	rec, ok := lyricsTrack(w, r)
	if !ok {
		return
	}
	p := core.Str(rec["lrc_path"])
	text, enc := "", ""
	if p != "" {
		if b, err := os.ReadFile(p); err == nil { // #nosec G304 G703 -- p 来自已入库 rec，上面已校验音乐目录边界
			di := core.DetectEncoding(b)
			text, enc = di.Text, di.Encoding
		}
	}
	parsed := core.ParseText(text)
	var plain []interface{}
	for _, e := range parsed.Entries {
		plain = append(plain, core.Obj{"t": e.Start, "text": e.Text})
	}
	// 双语交错：同一时间戳的两行并成一条（英文在上、中文在下）
	lines := MergeSameTimeForPlay(parsed.Entries)
	meta := core.Obj{}
	for k, v := range parsed.Meta {
		meta[k] = v
	}
	dur, _ := rec["duration"].(float64)
	// 可调区间给前端直接画偏移输入框的上下限，避免前端自己算一套口径。
	rangeObj := core.Obj{"min_ms": -3600000, "max_ms": 3600000, "max_known": false}
	if first, last, ok := core.RawTimeRange(text); ok {
		lo, hi, known := core.OffsetRange(first, last, dur)
		rangeObj = core.Obj{"min_ms": lo, "max_ms": hi, "max_known": known}
	}
	WriteJSON(w, 200, core.Obj{"lines": lines, "plain": plain, "encoding": enc,
		"raw": lyricsRawPreview(text), "bilingual": lyricsBilingualCount(lines), "meta": meta,
		"duration": dur, "offset_range": rangeObj,
		"play": lyricsPlayInfo(rec), "track": core.Str(rec["name"])})
}

// lyricsTrack 取出曲目并校验路径边界与 ACL，返回 false 表示已回写错误响应。
func lyricsTrack(w http.ResponseWriter, r *http.Request) (core.Obj, bool) {
	id := r.URL.Query().Get("track")
	rec := jobs.TrackByID(id)
	if rec == nil {
		WriteErrC(w, 404, "track_not_found", "曲目不存在", nil)
		return nil, false
	}
	// 与 1.8.38 app.py 的 _track_or_err 一致：只允许曲库里的音乐目录内文件
	if !jobs.TrackLrcPathOK(rec) {
		WriteErrC(w, 403, "track_path_outside_library", "曲目或歌词路径不在音乐目录内", nil)
		return nil, false
	}
	if !aclAllows(r, core.Str(rec["path"])) {
		WriteErrC(w, 403, "track_access_denied", "当前用户无权访问该曲目", nil)
		return nil, false
	}
	return rec, true
}

// lyricsPlayInfo 汇总播放端要的采样信息与是否需要转码/修封面。
func lyricsPlayInfo(rec core.Obj) core.Obj {
	path := core.Str(rec["path"])
	audio := probeStream(path)
	play := core.Obj{"sample_rate": audio["sample_rate"], "bits": audio["bits"],
		"channels": audio["channels"], "fix": false, "transcode": false}
	isFlac := strings.EqualFold(filepath.Ext(path), ".flac")
	if isFlac && FlacBadPicture(path) {
		play["fix"] = true
	}
	isDSD := strings.EqualFold(filepath.Ext(path), ".dsf") ||
		strings.EqualFold(filepath.Ext(path), ".dff")
	switch {
	case isDSD:
		play["dsd"] = true
		if findFFmpeg() == "" {
			play["ffmpeg_missing"] = true
		} else {
			play["transcode"] = true
		}
	case NeedsTranscode(audio) && findFFmpeg() != "":
		play["transcode"] = true
	}
	return play
}

// lyricsBilingualCount 统计双语行数量（合并后的行内含换行即为双语）。
func lyricsBilingualCount(lines []interface{}) int {
	n := 0
	for _, l := range lines {
		if o, ok := l.(core.Obj); ok && strings.Contains(core.Str(o["text"]), "\n") {
			n++
		}
	}
	return n
}

// lyricsRawPreview 回传原文前 3000 字符，避免大歌词把接口响应撑爆。
func lyricsRawPreview(text string) string {
	if len([]rune(text)) > 3000 {
		return string([]rune(text)[:3000])
	}
	return text
}

func (s *Server) handleLrcEdit(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("track_id")
	rec := jobs.TrackByID(id)
	if rec == nil {
		WriteErrC(w, 404, "track_not_found", "曲目不存在", nil)
		return
	}
	if !jobs.TrackLrcPathOK(rec) {
		WriteErrC(w, 403, "track_path_outside_library", "曲目或歌词路径不在音乐目录内", nil)
		return
	}
	if !TrackACLAllows(r, rec) {
		WriteErrC(w, 403, "track_access_denied", "当前用户无权访问该曲目", nil)
		return
	}
	path := core.Str(rec["lrc_path"])
	text := ""
	info := core.Obj{"encoding": "", "needs_convert": false}
	if path != "" {
		if raw, err := os.ReadFile(path); err == nil { // #nosec G304 G703 -- 入库路径由 TrackLrcPathOK 校验在授权音乐目录内
			di := core.DetectEncoding(raw)
			text = di.Text
			info = core.Obj{"encoding": di.Encoding, "needs_convert": di.NeedsConvert}
		}
	}
	badLines := 0
	var samples []interface{}
	for i, ln := range strings.Split(text, "\n") {
		if strings.ContainsRune(ln, '\ufffd') {
			badLines++
			if len(samples) < 20 {
				samples = append(samples, core.Obj{"line": i + 1, "text": ln})
			}
		}
	}
	lines := len(core.ParseText(text).Entries)
	resp := core.Obj{"track": core.Obj{"name": core.Str(rec["name"])}, "text": text, "path": path,
		"lrc_info": info, "stats": core.Obj{"lines": lines, "bad_lines": badLines, "bad_samples": samples}}
	if GatewayViewer(r) {
		delete(resp, "path")
	}
	WriteJSON(w, 200, resp)
}

func (s *Server) handleLrcSave(w http.ResponseWriter, r *http.Request) {
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	id := core.Str(body["id"])
	text := core.Str(body["text"])
	dryRun := true
	if b, ok := body["dry_run"].(bool); ok {
		dryRun = b
	}
	rec := jobs.TrackByID(id)
	if rec == nil {
		WriteErrC(w, 404, "track_not_found", "曲目不存在", nil)
		return
	}
	base := core.CopyObj(rec)
	if !jobs.TrackLrcPathOK(rec) {
		WriteErrC(w, 403, "track_path_outside_library", "曲目或歌词路径不在音乐目录内", nil)
		return
	}
	if !TrackACLAllows(r, rec) {
		WriteErrC(w, 403, "track_access_denied", "当前用户无权访问该曲目", nil)
		return
	}
	text = core.NormalizeText(text)
	if strings.TrimSpace(text) == "" {
		// 空文本会把 .lrc 写成 0 字节，而 lrc_path 一旦指过去，扫描只会判成
		// “无时间轴”而不是“没有歌词”，自动补歌词也会当它已存在。宁可拒绝。
		WriteErrC(w, 400, "lyrics_text_empty", "歌词内容为空，已拒绝写入空文件", nil)
		return
	}
	target := core.Str(rec["lrc_path"])
	if target == "" {
		stem := strings.TrimSuffix(filepath.Base(core.Str(rec["path"])), filepath.Ext(core.Str(rec["path"])))
		target = filepath.Join(filepath.Dir(core.Str(rec["path"])), stem+".lrc")
	}
	lines := len(core.ParseText(text).Entries)
	if !dryRun && !s.commitLrcSave(w, rec, base, text, target) {
		return
	}
	msg, code := "歌词已保存", "lyrics_saved"
	if dryRun {
		// dry_run 默认开启：不写盘就不能回“已保存”，否则漏传参数的调用方
		// 会以为文件已经落盘。
		msg, code = "预检通过，未写盘", "lyrics_dry_run_precheck"
	}
	WriteJSON(w, 200, core.Obj{"ok": true, "message": msg, "message_code": code, "dry_run": dryRun,
		"lines": lines, "bytes": len([]byte(text)), "path": target})
}

// commitLrcSave 把歌词文本写进 .lrc 并落库。失败时已经回写好错误响应，
// 返回 false 让调用方直接结束。
func (s *Server) commitLrcSave(w http.ResponseWriter, rec, base core.Obj, text, target string) bool {
	// 同一个 .lrc 被两个请求/任务同时保存时会互相覆盖；写盘 + 复检 + 落库
	// 全程按目标路径串行，和 writeAudioTagsWithCover 用的是同一把路径锁。
	unlock := store.LockPath(target)
	defer unlock()
	// 用户在编辑器里整份覆盖的是自己校对过的内容：覆盖前留一份 .bak，
	// 与自动补轴/批量重下走同一套「留底再写」口径。
	if err := fix.WriteTextWithBackup(target, text); err != nil {
		WriteErrC(w, 500, "lyrics_write_failed", "写入失败："+err.Error(), causeDetail(err))
		return false
	}
	rec["lrc_path"] = target
	rec["lrc_name"] = filepath.Base(target)
	rec["edited_at"] = time.Now().Unix()
	fresh := jobs.RecheckTrack(rec, target, store.LoadConfig())
	fix.ApplyManual(fresh, fix.ManualOf(rec), nil)
	if err := jobs.SaveTrackBatch([]core.Obj{fresh}, []core.Obj{base}); err != nil {
		WriteErrC(w, 500, "lyrics_saved_index_failed", "歌词文件已写入，但曲库保存失败："+err.Error(), causeDetail(err))
		return false
	}
	return true
}

func (s *Server) handleLrcOffset(w http.ResponseWriter, r *http.Request) {
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	offsetValue, ok := body["offset_ms"].(float64)
	if !ok || offsetValue < -3600000 || offsetValue > 3600000 || offsetValue != float64(int(offsetValue)) {
		WriteErrC(w, 400, "lyrics_offset_invalid", "offset_ms 必须是 -3600000 到 3600000 之间的整数", nil)
		return
	}
	rec := jobs.TrackByID(core.Str(body["id"]))
	if rec == nil {
		WriteErrC(w, 404, "track_not_found", "曲目不存在", nil)
		return
	}
	base := core.CopyObj(rec)
	if !jobs.TrackLrcPathOK(rec) {
		WriteErrC(w, 403, "track_path_outside_library", "曲目或歌词路径不在音乐目录内", nil)
		return
	}
	if !TrackACLAllows(r, rec) {
		WriteErrC(w, 403, "track_access_denied", "当前用户无权访问该曲目", nil)
		return
	}
	target := core.Str(rec["lrc_path"])
	if target == "" {
		WriteErrC(w, 400, "track_lyrics_missing", "这首曲目还没有可调整的歌词文件", nil)
		return
	}
	offsetMS := int(offsetValue)
	unlock := store.LockPath(target)
	defer unlock()
	raw, err := os.ReadFile(target) // #nosec G304 G703 -- 前面 TrackLrcPathOK(rec) 已校验歌词路径在授权音乐目录内
	if err != nil {
		err = core.NewDetailError("lrc_read_io", err, core.Obj{"path": filepath.Base(target), "detail": err.Error()})
		WriteErrC(w, 500, "lyrics_read_failed", "读取歌词失败："+err.Error(), causeDetail(err))
		return
	}
	text := core.DetectEncoding(raw).Text
	upperKnown, ok := offsetGuard(w, text, rec, offsetMS)
	if !ok {
		return
	}
	text = core.FoldLRCOffset(text, offsetMS)
	if !s.commitLrcOffset(w, rec, base, text, target) {
		return
	}
	offLabel := offsetSecLabel(offsetMS)
	resp := core.Obj{"ok": true, "message": "偏移已写入时间戳（" + offLabel + " 秒）",
		"message_code": "lyrics_offset_saved", "message_params": core.Obj{"offset": offLabel},
		"offset_ms": offsetMS, "folded": true,
		"lines": len(core.ParseText(text).Entries), "path": target}
	if !upperKnown {
		// 时长没探测出来：只知道下界，往后推多远算越界无从判断。不拦，
		// 但必须明说——否则用户会以为上界已被校验过。
		resp["warning"] = "时长未探测，上界无法校验；请试听确认末句仍在歌内"
		resp["warning_code"] = "lyrics_offset_upper_unknown"
	}
	WriteJSON(w, 200, resp)
}

// commitLrcOffset 把折算后的时间轴写回文件并落库；失败时已回写错误响应。
func (s *Server) commitLrcOffset(w http.ResponseWriter, rec, base core.Obj, text, target string) bool {
	// 偏移也是手动改动：写回前同样留一份 .bak，方便听感判断失误后回退。
	if err := fix.WriteTextWithBackup(target, text); err != nil {
		WriteErrC(w, 500, "lyrics_write_failed", "写入失败："+err.Error(), causeDetail(err))
		return false
	}
	rec["edited_at"] = time.Now().Unix()
	fresh := jobs.RecheckTrack(rec, target, store.LoadConfig())
	fix.ApplyManual(fresh, fix.ManualOf(rec), nil)
	if err := jobs.SaveTrackBatch([]core.Obj{fresh}, []core.Obj{base}); err != nil {
		WriteErrC(w, 500, "lyrics_saved_index_failed", "歌词文件已写入，但曲库保存失败："+err.Error(), causeDetail(err))
		return false
	}
	return true
}

// offsetGuard 校验整体偏移是否落在可调区间，返回 (上界已知, 是否放行)；
// 不放行时已回写错误响应。偏移只有一个自由度：按原始时间戳算区间，越界
// 就拒绝并回传区间。不再把负数时间夹到 0——夹 0 会让前几句挤在同一秒，是
// 伪造数据。时长未知时上界无从判断，只校验下界并放行，由调用方给提示。
func offsetGuard(w http.ResponseWriter, text string, rec core.Obj, offsetMS int) (upperKnown, ok bool) {
	if offsetMS == 0 {
		return true, true
	}
	first, last, has := core.RawTimeRange(text)
	if !has {
		WriteErrC(w, 400, "lyrics_offset_no_timeline", "歌词没有时间轴，无法整体偏移", nil)
		return true, false
	}
	dur, _ := rec["duration"].(float64)
	lo, hi, known, feasible := core.OffsetFeasible(first, last, dur, offsetMS)
	if feasible {
		return known, true
	}
	minLabel, maxLabel := offsetSecLabel(lo), offsetSecLabel(hi)
	WriteErrC(w, 400, "lyrics_offset_infeasible",
		fmt.Sprintf("偏移超出可调范围（%s ~ %s）", minLabel, maxLabel),
		core.Obj{"min": minLabel, "max": maxLabel, "min_ms": lo, "max_ms": hi,
			"max_known": known, "offset_ms": offsetMS})
	return known, false
}

// offsetSecLabel 把毫秒格式化成带符号的秒，用于回执与越界提示。
func offsetSecLabel(ms int) string {
	sec := float64(ms) / 1000
	sign := ""
	if sec > 0 {
		sign = "+"
	}
	return fmt.Sprintf("%s%.1f", sign, sec)
}

func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("track_id")
	rec := jobs.TrackByID(id)
	if rec == nil {
		WriteErrC(w, 404, "track_not_found", "曲目不存在", nil)
		return
	}
	if !jobs.TrackLrcPathOK(rec) {
		WriteErrC(w, 403, "track_path_outside_library", "曲目或歌词路径不在音乐目录内", nil)
		return
	}
	if !TrackACLAllows(r, rec) {
		WriteErrC(w, 403, "track_access_denied", "当前用户无权访问该曲目", nil)
		return
	}
	text, enc, needs := "", "", false
	if p := core.Str(rec["lrc_path"]); p != "" {
		if raw, err := os.ReadFile(p); err == nil { // #nosec G304 G703 -- 上面已用 TrackLrcPathOK 校验路径在授权音乐目录内
			info := core.DetectEncoding(raw)
			text, enc, needs = info.Text, info.Encoding, info.NeedsConvert
		}
	}
	WriteJSON(w, 200, core.Obj{"track": core.Obj{"name": core.Str(rec["name"]), "title": core.Str(rec["title"])},
		"lrc": text, "lrc_info": core.Obj{"encoding": enc, "needs_convert": needs}})
}

// registerLyricRoutes routes: 候选检索/写入、试听预览与歌词编辑。
func (s *Server) registerLyricRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/candidates", RequireAuth(s.handleCandidates))
	mux.HandleFunc("/api/candidates/save", RequireAuth(s.handleCandidatesSave))
	mux.HandleFunc("/api/preview", RequireAuth(s.handlePreview))
	mux.HandleFunc("/api/lrc/edit", RequireAuth(s.handleLrcEdit))
	mux.HandleFunc("/api/lrc/save", RequireAuth(s.handleLrcSave))
	mux.HandleFunc("/api/lrc/offset", RequireAuth(s.handleLrcOffset))
	mux.HandleFunc("/api/lyrics", RequireAuth(s.handleLyrics))
}

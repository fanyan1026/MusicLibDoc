package httpapi

// 诊断路由：目录探测、Cookie 检测、网络探测、音频/封面自检。
// 音频自检的步骤函数（basics/stat/probe/playPath）都在这里，便于对照排障。

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/playback"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"github.com/fanyan1026/MusicLibDoc/internal/sysids"
	"net"
)

func (s *Server) handleDirProbe(w http.ResponseWriter, r *http.Request) {
	if GatewayViewer(r) {
		WriteErrC(w, http.StatusForbidden, "viewer_dirprobe_denied", "只读访客不能使用目录权限体检", nil)
		return
	}
	// 一次拿到 results + at + running：三者分开读时，体检完成或清理的瞬间
	// 会出现「未体检 + 已有结果」或「空结果 + 有时间」，前端会停止轮询或显示旧结果。
	results, at, running := store.DirProbeSnapshot(dirProbeFailedJSONCap)
	// pending 的目录检查结果只在真正渲染体检区的请求里消费：
	// refreshDirProbe 启动前也会 GET 一次状态，若无条件消费，提示会被吞掉。
	var warns []string
	if r.URL.Query().Get("consume_warnings") == "1" {
		warns = store.TakePendingDirWarnings()
	}
	// 每个根只回传前 200 条失败目录，避免整库只读时 JSON 体积失控；
	// 真实总数和截断标记一起返回，完整清单走 /api/dirprobe/failed。
	WriteJSON(w, 200, core.Obj{
		"results":  results,
		"at":       at.Format("2006-01-02 15:04:05"),
		"probed":   !at.IsZero() || len(results) > 0,
		"running":  running,
		"checked":  store.DirProbeChecked(),
		"warnings": warns,
	})
}

func (s *Server) handleDirProbeFailed(w http.ResponseWriter, r *http.Request) {
	if GatewayViewer(r) {
		WriteErrC(w, http.StatusForbidden, "viewer_dirprobe_denied", "只读访客不能查看目录权限体检", nil)
		return
	}
	if r.Method != http.MethodGet {
		WriteErrC(w, 405, "method_get_only", "请用 GET", nil)
		return
	}
	var b strings.Builder
	total := 0
	for _, p := range store.DirProbeResults() {
		if len(p.Failed) == 0 {
			continue
		}
		fmt.Fprintf(&b, "== %s（%d 个失败目录，体检时间 %s）==\n", p.Dir, len(p.Failed), p.At)
		for _, f := range p.Failed {
			b.WriteString(f.Dir)
			if f.Reason != "" {
				b.WriteString("  —  " + f.Reason)
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
		total += len(p.Failed)
	}
	if total == 0 {
		b.WriteString("没有失败目录。\n")
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="dirprobe-failed.txt"`)
	w.WriteHeader(200)
	_, _ = w.Write([]byte(b.String()))
}

func (s *Server) handleDirProbeRefresh(w http.ResponseWriter, r *http.Request) {
	if GatewayViewer(r) {
		WriteErrC(w, http.StatusForbidden, "viewer_dirprobe_denied", "只读访客不能使用目录权限体检", nil)
		return
	}
	if r.Method != http.MethodPost {
		WriteErrC(w, 405, "method_post_only", "请用 POST", nil)
		return
	}
	started := store.StartDirProbe()
	WriteJSON(w, 200, core.Obj{"ok": true, "already_running": !started})
}

func (s *Server) handleDirProbeCancel(w http.ResponseWriter, r *http.Request) {
	if GatewayViewer(r) {
		WriteErrC(w, http.StatusForbidden, "viewer_dirprobe_denied", "只读访客不能使用目录权限体检", nil)
		return
	}
	if r.Method != http.MethodPost {
		WriteErrC(w, 405, "method_post_only", "请用 POST", nil)
		return
	}
	store.CancelDirProbe()
	WriteJSON(w, 200, core.Obj{"ok": true})
}

func (s *Server) handleCookieCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		WriteErrC(w, 405, "method_post_only", "只支持 POST", nil)
		return
	}
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	cfg := store.LoadConfig()
	now := time.Now().Unix()
	// 体检平台清单来自注册表：有 Cookie 键的平台都要体检，返回键用平台内部代号
	// （前端传回来的也是这个键）。新增平台不需要在这里加一行。
	out := core.Obj{}
	for _, s := range provider.Sources() {
		if s.CookieKey == "" {
			continue
		}
		cookie := provider.ProviderCookie(cfg, s.CookieKey)
		// 只有显式粘贴了新 Cookie 才覆盖；空串表示「沿用已保存的 Cookie」。
		// 保存后前端输入框出于安全不回显明文，若把空串当成覆盖值，重新打开
		// 设置页的自动检测就会误报「未填写」，让人以为 Cookie 没保存上。
		if v, ok := body[s.CookieKey]; ok {
			if str := strings.TrimSpace(core.Str(v)); str != "" {
				cookie = str
			}
		}
		h, _ := provider.CookieHealthFor(cfg, s.Name, cookie)
		out[s.Name] = core.Obj{"state": h.State, "message": h.Message, "ts": now,
			"message_code": h.Code, "message_params": h.Params}
	}
	WriteJSON(w, 200, out)
}

func (s *Server) handleNetprobe(w http.ResponseWriter, r *http.Request) {
	hosts := netProbeHosts
	var rows []interface{}
	okCount := 0
	for _, h := range hosts {
		start := time.Now()
		conn, err := net.DialTimeout("tcp", h, netProbeDialTimeout)
		ms := time.Since(start).Milliseconds()
		cell := core.Obj{"ok": err == nil, "ms": ms}
		if err != nil {
			cell["err"] = err.Error()
		} else {
			okCount++
			_ = conn.Close() // 探测连接已建立，关闭失败不影响连通性结论
		}
		rows = append(rows, core.Obj{"host": h, "ipv4": []interface{}{}, "tcp4": cell,
			"tls4": cell, "tcp6": nil, "http": cell})
	}
	verdict := "所有歌词源都连不上，检查 NAS 的出网 / DNS / 代理设置"
	verdictCode := "netprobe_all_down"
	if okCount == len(hosts) {
		verdict = "所有歌词源都能直连，歌词检索应该没问题"
		verdictCode = "netprobe_all_ok"
	} else if okCount > 0 {
		verdict = fmt.Sprintf("%d/%d 个源可连通，失败的源会在检索时被跳过", okCount, len(hosts))
		verdictCode = "netprobe_partial"
	}
	WriteJSON(w, 200, core.Obj{"rows": rows, "verdict": verdict, "verdict_code": verdictCode,
		"verdict_params": core.Obj{"ok": okCount, "total": len(hosts)}})
}

func (s *Server) handleDiagAudio(w http.ResponseWriter, r *http.Request) {
	if GatewayViewer(r) {
		WriteErrC(w, http.StatusForbidden, "viewer_diag_denied", "只读访客不能使用诊断接口", nil)
		return
	}
	id := r.URL.Query().Get("track")
	out := diagAudioBasics(r, id, s.repo())
	if out["step"] == "track_missing" {
		WriteJSON(w, 200, out)
		return
	}
	path := core.Str(out["path"])
	if !diagAudioStat(out, path) {
		WriteJSON(w, 200, out)
		return
	}
	diagAudioProbe(out, path)
	playPath, ok := diagAudioPlayPath(out, path)
	if !ok {
		WriteJSON(w, 200, out)
		return
	}
	f, err := os.Open(playPath) // #nosec G304 G703 -- 诊断只读，路径来自库记录
	if err != nil {
		out["step"] = "open_failed"
		out["open_path"] = playPath
		out["open_error"] = err.Error()
		WriteJSON(w, 200, out)
		return
	}
	_ = f.Close()
	out["step"] = "ok"
	out["open_path"] = playPath
	WriteJSON(w, 200, out)
}

// diagAudioBasics 汇总曲目路径、目录配置与权限判定；曲目不存在时 step=track_missing。
func diagAudioBasics(r *http.Request, id string, repo library.TrackRepository) core.Obj {
	out := core.Obj{"track_id": id}
	rec := repo.Get(id)
	if rec == nil {
		out["step"] = "track_missing"
		return out
	}
	path := core.Str(rec["path"])
	out["name"] = core.Str(rec["name"])
	out["path"] = path
	out["lrc_path"] = core.Str(rec["lrc_path"])
	dirs := core.ParseStringList(store.LoadConfig()["music_dirs"])
	out["music_dirs"] = dirs
	out["safe_inside"] = safeInside(path, dirs)
	out["acl_allows"] = aclAllows(r, path)
	return out
}

// diagAudioStat 落 stat 结果与 uid/gid/权限位；失败时写入 diagnosis 并返回 false。
// stat 成功但 open 失败时，最常见根因是「飞牛应用账号」与「文件属主」不是同一个
// Unix 用户：stat 只需要目录 x 权限，open 读内容需要文件 r 权限。
func diagAudioStat(out core.Obj, path string) bool {
	fi, err := os.Stat(path) // #nosec G703 -- path 来自 library.Tracks.Get 的曲库记录，非请求可控
	if err != nil {
		out["step"] = "stat_failed"
		out["stat_error"] = err.Error()
		out["diagnosis"] = diagnoseStatFailure(path)
		return false
	}
	out["stat_ok"] = true
	out["size"] = fi.Size()
	out["is_dir"] = fi.IsDir()
	puid, pgid := sysids.ProcessIDs()
	fuid, fgid := sysids.FileIDs(fi)
	out["process_uid"] = puid
	out["process_gid"] = pgid
	out["file_uid"] = fuid
	out["file_gid"] = fgid
	out["file_mode"] = fi.Mode().String()
	return true
}

// diagAudioProbe 补 ffprobe 结果、是否需要转码、以及 FLAC 坏封面判定。
func diagAudioProbe(out core.Obj, path string) {
	out["ext"] = strings.ToLower(filepath.Ext(path))
	info := audioProber.Probe(path)
	out["probe"] = info
	out["needs_transcode"] = playback.NeedsTranscode(info)
	if isFlacBadPicture(path, info) {
		out["flac_bad_picture"] = true
	}
}

// diagAudioPlayPath 选择实际播放路径：FLAC 封面损坏时改用修复缓存。
func diagAudioPlayPath(out core.Obj, path string) (string, bool) {
	if !isFlac(path) || !playback.BadPicture(path) {
		return path, true
	}
	if fixed := playCache.FlacFix(path); fixed != "" {
		out["flac_fix_cache"] = fixed
		return fixed, true
	}
	out["step"] = "flac_fix_failed"
	return "", false
}

func isFlac(path string) bool {
	return strings.EqualFold(filepath.Ext(path), ".flac")
}

func isFlacBadPicture(path string, info core.Obj) bool {
	return isFlac(path) && playback.BadPicture(path)
}

func (s *Server) handleDiagCover(w http.ResponseWriter, r *http.Request) {
	if GatewayViewer(r) {
		WriteErrC(w, http.StatusForbidden, "viewer_diag_denied", "只读访客不能使用诊断接口", nil)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	tracks := diagCoverTracks()
	fmt.Fprintf(w, "tracks total: %d\n", len(tracks))
	diagCoverCounts(w, tracks)
	byAlbum := diagCoverGroup(tracks)
	fmt.Fprintf(w, "unique albums: %d\n\n", len(byAlbum))
	diagCoverSamples(w, byAlbum, 15)
}

func diagCoverTracks() []core.Obj {
	var tracks []core.Obj
	store.DbRead(func(lib *model.Library) {
		for _, t := range lib.Tracks {
			tracks = append(tracks, t.Obj())
		}
	})
	return tracks
}

// diagCoverCounts 统计 album_dir / 新老封存字段的覆盖率，定位「字段整批丢失」。
func diagCoverCounts(w io.Writer, tracks []core.Obj) {
	var noDir, hasDir, hasEmbeddedPath, hasOldEmbedded int
	for _, t := range tracks {
		if core.Str(t["album_dir"]) != "" {
			hasDir++
		} else {
			noDir++
		}
		if core.Str(t["cover_embedded_path"]) != "" {
			hasEmbeddedPath++
		}
		if v, ok := t["cover_embedded"]; ok {
			switch v.(type) {
			case string, []byte, []interface{}:
				hasOldEmbedded++
			}
		}
	}
	fmt.Fprintf(w, "with album_dir: %d  (empty: %d)\n", hasDir, noDir)
	fmt.Fprintf(w, "with cover_embedded_path: %d\n", hasEmbeddedPath)
	fmt.Fprintf(w, "with old cover_embedded: %d\n", hasOldEmbedded)
}

func diagCoverGroup(tracks []core.Obj) map[string][]core.Obj {
	byAlbum := map[string][]core.Obj{}
	for _, t := range tracks {
		if aid := core.Str(t["album_id"]); aid != "" {
			byAlbum[aid] = append(byAlbum[aid], t)
		}
	}
	return byAlbum
}

// diagCoverSamples 按专辑抽样打印三个封面的来源，limit 控制条数避免刷爆终端。
func diagCoverSamples(w io.Writer, byAlbum map[string][]core.Obj, limit int) {
	n := 0
	for aid, ts := range byAlbum {
		if n >= limit {
			break
		}
		diagCoverOne(w, aid, ts)
		n++
	}
}

func diagCoverOne(w io.Writer, aid string, ts []core.Obj) {
	first := ts[0]
	dir := core.Str(first["album_dir"])
	single := diagCoverIsSingle(first, ts)
	top := !single
	var findCv, embCv, finalCv string
	if dir == "" {
		findCv = "(album_dir empty)"
	} else if findCv = scan.FindCover(dir, top); findCv == "" {
		findCv = "(not found)"
	}
	if embCv = scan.CoverFromEmbedded(ts); embCv == "" {
		embCv = "(not found)"
	}
	if finalCv = scan.CoverURL(aid, dir, top, ts); finalCv == "" {
		finalCv = "(EMPTY — 这就是问题！)"
	}
	// ID 通常是 hash，但诊断接口要对任何数据都安全：短 ID/非 ASCII 时
	// 直接切片会 panic 或切出半个 UTF-8 字符，用 rune 安全截断。
	shortID := aid
	if rs := []rune(aid); len(rs) > 8 {
		shortID = string(rs[:8])
	}
	fmt.Fprintf(w, "ALBUM %s  single=%v top=%v\n", shortID, single, top)
	fmt.Fprintf(w, "  dir      = %s\n", dir)
	fmt.Fprintf(w, "  scan.FindCover= %s\n", findCv)
	fmt.Fprintf(w, "  embedded = %s\n", embCv)
	fmt.Fprintf(w, "  FINAL    = %s\n\n", finalCv)
}

// diagCoverIsSingle 判断专辑是否按单曲处理：单曲、或只有一条且没有专辑艺人标签。
func diagCoverIsSingle(first core.Obj, ts []core.Obj) bool {
	if single, _ := first["is_single"].(bool); single {
		return true
	}
	return len(ts) == 1 && strings.TrimSpace(core.Str(first["album_artist_tag"])) == ""
}

// registerDiagRoutes routes: 目录体检、网络探测与逐段诊断。
func (s *Server) registerDiagRoutes(mux *http.ServeMux) {
	// 目录访问体检：只返回用户手动触发过的全库体检结果，绝不自动探测。
	// 没体检过时 probed=false，前端显示「未体检」，不默认给全库打绿勾。
	// 只读访客不能看：结果含音乐目录的绝对路径，且排错是管理员职责。
	mux.HandleFunc("/api/dirprobe", RequireAuth(s.handleDirProbe))
	// 完整失败目录清单（纯文本下载）。体检结果里被截断的部分只能从这里拿到；
	// 内容包含完整文件系统路径，和 /api/dirprobe 一样拒绝只读访客。
	mux.HandleFunc("/api/dirprobe/failed", RequireAuth(s.handleDirProbeFailed))
	// 手动全库体检：后台遍历所有音乐目录（会唤醒磁盘），不设目录上限。
	// 已有一轮在跑时 TryLock 会被拒绝，返回 already_running，不让用户误以为已触发。
	mux.HandleFunc("/api/dirprobe/refresh", RequireAuth(s.handleDirProbeRefresh))
	// 取消正在进行的全库体检：保留上一次的完整结果，不写入半份结论。
	mux.HandleFunc("/api/dirprobe/cancel", RequireAuth(s.handleDirProbeCancel))
	// 【兼容 / 排查接口】Diagnostics: 打开 http://NAS:8899/api/diag/audio?track=<id> 看试听管线断在哪一步。
	// 专辑页的「试听诊断」入口已撤，新版界面不再调用；仅保留作排障（只读访客会被处理器拒绝）。
	// 逐段返回：曲目是否存在、库里的 path、stat 结果、是否在音乐目录、ACL、
	// 封面/转码判定与缓存路径、最终能否 os.Open。定位「试听 404」用。
	mux.HandleFunc("/api/diag/audio", RequireAuth(s.handleDiagAudio))
	// Diagnostics: 打开 http://NAS:8899/api/diag/cover 看封面管线断在哪一步。
	mux.HandleFunc("/api/diag/cover", RequireAuth(s.handleDiagCover))
	mux.HandleFunc("/api/cookie/check", RequireAuth(s.handleCookieCheck))
	mux.HandleFunc("/api/netprobe", RequireAuth(s.handleNetprobe))
}

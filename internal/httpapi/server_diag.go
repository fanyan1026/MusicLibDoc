package httpapi

// 本文件承接 server.go 里原本内联注册的登录/凭据类 handler。
// 抽出后 Handler 只剩路由表，单函数体量与单文件都可控。

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"net"
)

func handleDirProbe(w http.ResponseWriter, r *http.Request) {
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

func handleDirProbeFailed(w http.ResponseWriter, r *http.Request) {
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

func handleDirProbeRefresh(w http.ResponseWriter, r *http.Request) {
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

func handleDirProbeCancel(w http.ResponseWriter, r *http.Request) {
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

func handleCookieCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		WriteErrC(w, 405, "method_post_only", "只支持 POST", nil)
		return
	}
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	cfg := store.LoadConfig()
	netCookie := provider.ProviderCookie(cfg, "netease")
	qqCookie := provider.ProviderCookie(cfg, "qq")
	// 只有显式粘贴了新 Cookie 才覆盖；空串表示「沿用已保存的 Cookie」。
	// 保存后前端输入框出于安全不回显明文，若把空串当成覆盖值，重新打开
	// 设置页的自动检测就会误报「未填写」，让人以为 Cookie 没保存上。
	if v, ok := body["netease"]; ok {
		if s := strings.TrimSpace(core.Str(v)); s != "" {
			netCookie = s
		}
	}
	if v, ok := body["qq"]; ok {
		if s := strings.TrimSpace(core.Str(v)); s != "" {
			qqCookie = s
		}
	}
	netHealth := provider.NeteaseCookieHealth(cfg, netCookie)
	qqHealth := provider.QqCookieHealth(cfg, qqCookie)
	now := time.Now().Unix()
	WriteJSON(w, 200, core.Obj{
		"netease": core.Obj{"state": netHealth.State, "message": netHealth.Message, "ts": now,
			"message_code": netHealth.Code, "message_params": netHealth.Params},
		"qq": core.Obj{"state": qqHealth.State, "message": qqHealth.Message, "ts": now,
			"message_code": qqHealth.Code, "message_params": qqHealth.Params},
	})
}

func handleNetprobe(w http.ResponseWriter, r *http.Request) {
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
	verdict := "三个源都连不上，检查 NAS 的出网 / DNS / 代理设置"
	verdictCode := "netprobe_all_down"
	if okCount == len(hosts) {
		verdict = "三个源都能直连，歌词检索应该没问题"
		verdictCode = "netprobe_all_ok"
	} else if okCount > 0 {
		verdict = fmt.Sprintf("%d/%d 个源可连通，失败的源会在检索时被跳过", okCount, len(hosts))
		verdictCode = "netprobe_partial"
	}
	WriteJSON(w, 200, core.Obj{"rows": rows, "verdict": verdict, "verdict_code": verdictCode,
		"verdict_params": core.Obj{"ok": okCount, "total": len(hosts)}})
}

func handleDiagAudio(w http.ResponseWriter, r *http.Request) {
	if GatewayViewer(r) {
		WriteErrC(w, http.StatusForbidden, "viewer_diag_denied", "只读访客不能使用诊断接口", nil)
		return
	}
	id := r.URL.Query().Get("track")
	out := core.Obj{"track_id": id}
	rec := jobs.TrackByID(id)
	if rec == nil {
		out["step"] = "track_missing"
		WriteJSON(w, 200, out)
		return
	}
	path := core.Str(rec["path"])
	out["name"] = core.Str(rec["name"])
	out["path"] = path
	out["lrc_path"] = core.Str(rec["lrc_path"])
	conf := store.LoadConfig()
	dirs := core.ParseStringList(conf["music_dirs"])
	out["music_dirs"] = dirs
	out["safe_inside"] = safeInside(path, dirs)
	out["acl_allows"] = aclAllows(r, path)
	fi, err := os.Stat(path) // #nosec G703 -- path 来自 jobs.TrackByID 的曲库记录，非请求可控
	if err != nil {
		out["step"] = "stat_failed"
		out["stat_error"] = err.Error()
		out["diagnosis"] = diagnoseStatFailure(path)
		WriteJSON(w, 200, out)
		return
	}
	out["stat_ok"] = true
	out["size"] = fi.Size()
	out["is_dir"] = fi.IsDir()
	out["ext"] = strings.ToLower(filepath.Ext(path))
	// stat 成功但 open 失败时，最常见的根因是「飞牛应用账号」与「文件属主」
	// 不是同一个 Unix 用户：stat 只需要目录 x 权限，open 读内容需要文件 r 权限。
	// 把进程 uid/gid 和文件 uid/gid/权限位一起带回前端，一眼就能区分是
	// 当前用户 ACL、路径失效，还是应用账号 OS 权限不足。
	puid, pgid := processIDs()
	fuid, fgid := fileIDs(fi)
	out["process_uid"] = puid
	out["process_gid"] = pgid
	out["file_uid"] = fuid
	out["file_gid"] = fgid
	out["file_mode"] = fi.Mode().String()
	info := probeStream(path)
	out["probe"] = info
	out["needs_transcode"] = NeedsTranscode(info)
	out["flac_bad_picture"] = strings.EqualFold(filepath.Ext(path), ".flac") && FlacBadPicture(path)
	playPath := path
	if strings.EqualFold(filepath.Ext(path), ".flac") && FlacBadPicture(path) {
		if fixed := flacFixCache(path); fixed != "" {
			playPath = fixed
			out["flac_fix_cache"] = fixed
		} else {
			out["step"] = "flac_fix_failed"
			WriteJSON(w, 200, out)
			return
		}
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

func handleDiagCover(w http.ResponseWriter, r *http.Request) {
	if GatewayViewer(r) {
		WriteErrC(w, http.StatusForbidden, "viewer_diag_denied", "只读访客不能使用诊断接口", nil)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	var tracks []core.Obj
	store.DbRead(func(db core.Obj) {
		all := store.DbTracks(db)
		for _, v := range all {
			if t, ok := v.(core.Obj); ok {
				tracks = append(tracks, t)
			}
		}
	})
	fmt.Fprintf(w, "tracks total: %d\n", len(tracks))

	// Check album_dir field
	noDir := 0
	hasDir := 0
	hasEmbeddedPath := 0
	hasOldEmbedded := 0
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
			case string:
				hasOldEmbedded++
			case []byte, []interface{}:
				hasOldEmbedded++
			}
		}
	}
	fmt.Fprintf(w, "with album_dir: %d  (empty: %d)\n", hasDir, noDir)
	fmt.Fprintf(w, "with cover_embedded_path: %d\n", hasEmbeddedPath)
	fmt.Fprintf(w, "with old cover_embedded: %d\n", hasOldEmbedded)

	// Group by album, print first 15
	byAlbum := map[string][]core.Obj{}
	for _, t := range tracks {
		aid := core.Str(t["album_id"])
		if aid != "" {
			byAlbum[aid] = append(byAlbum[aid], t)
		}
	}
	fmt.Fprintf(w, "unique albums: %d\n\n", len(byAlbum))

	n := 0
	for aid, ts := range byAlbum {
		if n >= 15 {
			break
		}
		first := ts[0]
		dir := core.Str(first["album_dir"])
		single, _ := first["is_single"].(bool)
		if !single && len(ts) == 1 && strings.TrimSpace(core.Str(first["album_artist_tag"])) == "" {
			single = true
		}
		top := !single
		var findCv, embCv, finalCv string
		if dir == "" {
			findCv = "(album_dir empty)"
		} else {
			findCv = scan.FindCover(dir, top)
			if findCv == "" {
				findCv = "(not found)"
			}
		}
		embCv = scan.CoverFromEmbedded(ts)
		if embCv == "" {
			embCv = "(not found)"
		}
		finalCv = scan.CoverURL(aid, dir, top, ts)
		if finalCv == "" {
			finalCv = "(EMPTY — 这就是问题！)"
		}
		// ID 通常是 hash，但诊断接口要对任何数据都安全：短 ID/非 ASCII 时
		// 直接切片会 panic 或切出半个 UTF-8 字符，用 rune 安全截断。
		shortID := aid
		rs := []rune(aid)
		if len(rs) > 8 {
			shortID = string(rs[:8])
		}
		fmt.Fprintf(w, "ALBUM %s  single=%v top=%v\n", shortID, single, top)
		fmt.Fprintf(w, "  dir      = %s\n", dir)
		fmt.Fprintf(w, "  scan.FindCover= %s\n", findCv)
		fmt.Fprintf(w, "  embedded = %s\n", embCv)
		fmt.Fprintf(w, "  FINAL    = %s\n\n", finalCv)
		n++
	}
}

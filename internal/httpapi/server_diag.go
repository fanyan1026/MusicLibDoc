package httpapi

// 诊断路由：目录探测、Cookie 检测、网络探测、封面自检。
// 封面自检的统计与抽样函数都在这里，便于对照排障。

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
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
	WriteJSON(w, 200, map[string]any{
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
	WriteJSON(w, 200, map[string]any{"ok": true, "already_running": !started})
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
	WriteJSON(w, 200, map[string]any{"ok": true})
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
	out := map[string]any{}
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
		out[s.Name] = map[string]any{"state": h.State, "message": h.Message, "ts": now,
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
		cell := map[string]any{"ok": err == nil, "ms": ms}
		if err != nil {
			cell["err"] = err.Error()
		} else {
			okCount++
			_ = conn.Close() // 探测连接已建立，关闭失败不影响连通性结论
		}
		rows = append(rows, map[string]any{"host": h, "ipv4": []interface{}{}, "tcp4": cell,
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
	WriteJSON(w, 200, map[string]any{"rows": rows, "verdict": verdict, "verdict_code": verdictCode,
		"verdict_params": map[string]any{"ok": okCount, "total": len(hosts)}})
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

func diagCoverTracks() []map[string]any {
	var tracks []map[string]any
	store.DbRead(func(lib *model.Library) {
		for _, t := range lib.Tracks {
			tracks = append(tracks, t.Obj())
		}
	})
	return tracks
}

// diagCoverCounts 统计 album_dir / 新老封存字段的覆盖率，定位「字段整批丢失」。
func diagCoverCounts(w io.Writer, tracks []map[string]any) {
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

func diagCoverGroup(tracks []map[string]any) map[string][]map[string]any {
	byAlbum := map[string][]map[string]any{}
	for _, t := range tracks {
		if aid := core.Str(t["album_id"]); aid != "" {
			byAlbum[aid] = append(byAlbum[aid], t)
		}
	}
	return byAlbum
}

// diagCoverSamples 按专辑抽样打印三个封面的来源，limit 控制条数避免刷爆终端。
func diagCoverSamples(w io.Writer, byAlbum map[string][]map[string]any, limit int) {
	n := 0
	for aid, ts := range byAlbum {
		if n >= limit {
			break
		}
		diagCoverOne(w, aid, ts)
		n++
	}
}

func diagCoverOne(w io.Writer, aid string, ts []map[string]any) {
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
func diagCoverIsSingle(first map[string]any, ts []map[string]any) bool {
	if single, _ := first["is_single"].(bool); single {
		return true
	}
	return len(ts) == 1 && strings.TrimSpace(core.Str(first["album_artist_tag"])) == ""
}

// registerDiagRoutes routes: 目录体检、网络探测与封面诊断。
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
	// Diagnostics: 打开 http://NAS:8899/api/diag/cover 看封面管线断在哪一步。
	mux.HandleFunc("/api/diag/cover", RequireAuth(s.handleDiagCover))
	mux.HandleFunc("/api/cookie/check", RequireAuth(s.handleCookieCheck))
	mux.HandleFunc("/api/netprobe", RequireAuth(s.handleNetprobe))
}

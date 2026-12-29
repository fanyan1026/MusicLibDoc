package httpapi

// 诊断路由：目录探测、Cookie 检测、网络探测、音频/封面自检。
// 音频自检的步骤函数（basics/stat/probe/playPath）都在这里，便于对照排障。
// 封面自检的统计与抽样函数也在本文件。

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/playback"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"github.com/fanyan1026/MusicLibDoc/internal/sysids"
)

type dirProbeResponse struct {
	Results  []store.DirProbe `json:"results"`
	At       string           `json:"at"`
	Probed   bool             `json:"probed"`
	Running  bool             `json:"running"`
	Checked  int64            `json:"checked"`
	Warnings []string         `json:"warnings"`
}

type dirProbeRefreshResponse struct {
	OK             bool `json:"ok"`
	AlreadyRunning bool `json:"already_running"`
}

type okResponse struct {
	OK bool `json:"ok"`
}

type diagAudioProbeView struct {
	SampleRate int    `json:"sample_rate"`
	Bits       int    `json:"bits"`
	Channels   int    `json:"channels"`
	Codec      string `json:"codec,omitempty"`
}

type cookieCheckItem struct {
	State         string       `json:"state"`
	Message       string       `json:"message"`
	TS            int64        `json:"ts"`
	MessageCode   string       `json:"message_code"`
	MessageParams provider.Obj `json:"message_params"`
}

type netprobeCell struct {
	OK  bool   `json:"ok"`
	MS  int64  `json:"ms"`
	Err string `json:"err,omitempty"`
}

type netprobeRow struct {
	Host string        `json:"host"`
	IPv4 []interface{} `json:"ipv4"`
	TCP4 netprobeCell  `json:"tcp4"`
	TLS4 netprobeCell  `json:"tls4"`
	TCP6 any           `json:"tcp6"`
	HTTP netprobeCell  `json:"http"`
}

type netprobeVerdictParams struct {
	OK    int `json:"ok"`
	Total int `json:"total"`
}

type netprobeResponse struct {
	Rows          []netprobeRow         `json:"rows"`
	Verdict       string                `json:"verdict"`
	VerdictCode   string                `json:"verdict_code"`
	VerdictParams netprobeVerdictParams `json:"verdict_params"`
}

func (s *Server) handleDirProbe(w http.ResponseWriter, r *http.Request) {
	if GatewayViewer(r) {
		WriteErrC(w, http.StatusForbidden, "viewer_dirprobe_denied", "只读访客不能使用目录权限体检", nil)
		return
	}
	// 查询接口只接受 GET/HEAD；POST/PUT/DELETE 不能借道触发体检读取或消费提示。
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		WriteErrC(w, 405, "method_get_only", "请用 GET", nil)
		return
	}
	// 一次拿到 results + at + running：三者分开读时，体检完成或清理的瞬间
	// 会出现「未体检 + 已有结果」或「空结果 + 有时间」，前端会停止轮询或显示旧结果。
	results, at, running := store.DirProbeSnapshot(dirProbeFailedJSONCap)
	// pending 的目录检查结果只在真正渲染体检区的 GET 请求里消费：
	// refreshDirProbe 启动前也会 GET 一次状态，若无条件消费，提示会被吞掉；
	// HEAD 只是探活，同样不能有副作用。
	var warns []string
	if r.Method == http.MethodGet && r.URL.Query().Get("consume_warnings") == "1" {
		warns = store.TakePendingDirWarnings()
	}
	// 每个根只回传前 200 条失败目录，避免整库只读时 JSON 体积失控；
	// 真实总数和截断标记一起返回，完整清单走 /api/dirprobe/failed。
	WriteJSON(w, 200, dirProbeResponse{
		Results: results, At: at.Format("2006-01-02 15:04:05"),
		Probed: !at.IsZero() || len(results) > 0, Running: running,
		Checked: store.DirProbeChecked(), Warnings: warns,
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
	WriteJSON(w, 200, dirProbeRefreshResponse{OK: true, AlreadyRunning: !started})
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
	WriteJSON(w, 200, okResponse{OK: true})
}

func (s *Server) cookieCheck(r *http.Request) (httpkit.Response, error) {
	if r.Method != "POST" {
		return httpkit.Response{}, httpkit.NewHandlerError(405, "method_post_only", "只支持 POST", nil)
	}
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	cfg := store.LoadConfig()
	now := time.Now().Unix()
	// 体检平台清单来自注册表：有 Cookie 键的平台都要体检，返回键用平台内部代号
	// （前端传回来的也是这个键）。新增平台不需要在这里加一行。
	out := map[string]cookieCheckItem{}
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
		out[s.Name] = cookieCheckItem{State: h.State, Message: h.Message, TS: now,
			MessageCode: h.Code, MessageParams: h.Params}
	}
	return httpkit.Response{Body: out}, nil
}

func (s *Server) handleNetprobe(w http.ResponseWriter, r *http.Request) {
	hosts := netProbeHosts
	var rows []netprobeRow
	okCount := 0
	for _, h := range hosts {
		start := time.Now()
		conn, err := net.DialTimeout("tcp", h, netProbeDialTimeout)
		ms := time.Since(start).Milliseconds()
		cell := netprobeCell{OK: err == nil, MS: ms}
		if err != nil {
			cell.Err = err.Error()
		} else {
			okCount++
			_ = conn.Close() // 探测连接已建立，关闭失败不影响连通性结论
		}
		rows = append(rows, netprobeRow{Host: h, IPv4: []interface{}{}, TCP4: cell,
			TLS4: cell, TCP6: nil, HTTP: cell})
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
	WriteJSON(w, 200, netprobeResponse{Rows: rows, Verdict: verdict, VerdictCode: verdictCode,
		VerdictParams: netprobeVerdictParams{OK: okCount, Total: len(hosts)}})
}

// handleDiagAudio 还原旧兼容入口 /api/diag/audio 的诊断结果。响应字段随 step
// 动态变化（track_missing/open_failed/...），刻意保留 map[string]any 兼容 DTO，
// 不参与导出 API 的 typed map 收口；新接口不要再照此扩展动态 map。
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
	// 库记录被历史脏数据指到音乐目录外时只说明越界，不再 stat/open/ffprobe 该文件；
	// acl_allows 仍只作展示，权限失败要靠后续 open 结果定位。
	if inside, _ := out["safe_inside"].(bool); !inside {
		out["step"] = "outside_music_dirs"
		out["diagnosis"] = "曲目路径不在已配置的音乐目录内，已跳过文件探测"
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
// 与 handleDiagAudio 共用兼容诊断 map DTO（字段随 step 变化），不是新的导出模型。
func diagAudioBasics(r *http.Request, id string, repo library.TrackRepository) map[string]any {
	out := map[string]any{"track_id": id}
	rec, ok := repo.GetTrack(id)
	if !ok {
		out["step"] = "track_missing"
		return out
	}
	path := rec.Path
	out["name"] = rec.Name
	out["path"] = path
	out["lrc_path"] = rec.LrcPath
	dirs := core.ParseStringList(store.LoadConfig()["music_dirs"])
	out["music_dirs"] = dirs
	out["safe_inside"] = safeInside(path, dirs)
	out["acl_allows"] = aclAllows(r, path)
	return out
}

// diagAudioStat 落 stat 结果与 uid/gid/权限位；失败时写入 diagnosis 并返回 false。
// stat 成功但 open 失败时，最常见根因是「飞牛应用账号」与「文件属主」不是同一个
// Unix 用户：stat 只需要目录 x 权限，open 读内容需要文件 r 权限。
func diagAudioStat(out map[string]any, path string) bool {
	fi, err := os.Stat(path) // #nosec G703 -- path 来自曲库记录，非请求可控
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
func diagAudioProbe(out map[string]any, path string) {
	out["ext"] = strings.ToLower(filepath.Ext(path))
	info := audioProber.Probe(path)
	out["probe"] = diagAudioProbeView{
		SampleRate: info.SampleRate, Bits: info.Bits, Channels: info.Channels, Codec: info.Codec,
	}
	out["needs_transcode"] = playback.NeedsTranscode(info)
	if isFlacBadPicture(path) {
		out["flac_bad_picture"] = true
	}
}

// diagAudioPlayPath 选择实际播放路径：FLAC 封面损坏时改用修复缓存。
func diagAudioPlayPath(out map[string]any, path string) (string, bool) {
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

func isFlacBadPicture(path string) bool {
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

func diagCoverTracks() []model.Track {
	var tracks []model.Track
	store.DbRead(func(lib *model.Library) {
		for _, t := range lib.Tracks {
			tracks = append(tracks, t)
		}
	})
	return tracks
}

// diagCoverCounts 统计 album_dir / 新老封存字段的覆盖率，定位「字段整批丢失」。
func diagCoverCounts(w io.Writer, tracks []model.Track) {
	var noDir, hasDir, hasEmbeddedPath, hasOldEmbedded int
	for _, t := range tracks {
		if t.AlbumDir != "" {
			hasDir++
		} else {
			noDir++
		}
		if core.Str(t.Extra["cover_embedded_path"]) != "" {
			hasEmbeddedPath++
		}
		if v, ok := t.Extra["cover_embedded"]; ok {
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

func diagCoverGroup(tracks []model.Track) map[string][]model.Track {
	byAlbum := map[string][]model.Track{}
	for _, t := range tracks {
		if aid := t.AlbumID; aid != "" {
			byAlbum[aid] = append(byAlbum[aid], t)
		}
	}
	return byAlbum
}

// diagCoverSamples 按专辑抽样打印三个封面的来源，limit 控制条数避免刷爆终端。
func diagCoverSamples(w io.Writer, byAlbum map[string][]model.Track, limit int) {
	n := 0
	for aid, ts := range byAlbum {
		if n >= limit {
			break
		}
		diagCoverOne(w, aid, ts)
		n++
	}
}

func diagCoverOne(w io.Writer, aid string, ts []model.Track) {
	first := ts[0]
	dir := first.AlbumDir
	single := diagCoverIsSingle(first, ts)
	top := !single
	var findCv, embCv, finalCv string
	if dir == "" {
		findCv = "(album_dir empty)"
	} else if findCv = scan.FindCover(dir, top); findCv == "" {
		findCv = "(not found)"
	}
	oldTracks := model.TracksToObj(ts)
	if embCv = scan.CoverFromEmbedded(oldTracks); embCv == "" {
		embCv = "(not found)"
	}
	if finalCv = scan.CoverURL(aid, dir, top, oldTracks); finalCv == "" {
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
func diagCoverIsSingle(first model.Track, ts []model.Track) bool {
	if single, _ := first.Extra["is_single"].(bool); single {
		return true
	}
	return len(ts) == 1 && strings.TrimSpace(core.Str(first.Extra["album_artist_tag"])) == ""
}

// registerDiagRoutes routes: 目录体检、网络探测、音频与封面诊断。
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
	// 逐段返回：曲目是否存在、库里的 path、stat 结果、是否在音乐目录、ACL、
	// 封面/转码判定与缓存路径、最终能否 os.Open。定位「试听 404」用。
	mux.HandleFunc("/api/diag/audio", RequireAuth(s.handleDiagAudio))
	// Diagnostics: 打开 http://NAS:8899/api/diag/cover 看封面管线断在哪一步。
	mux.HandleFunc("/api/diag/cover", RequireAuth(s.handleDiagCover))
	mux.HandleFunc("/api/cookie/check", RequireAuth(httpkit.Handle(s.cookieCheck)))
	mux.HandleFunc("/api/netprobe", RequireAuth(s.handleNetprobe))
}

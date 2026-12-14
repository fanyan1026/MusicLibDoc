package httpapi

// 本文件承接 server.go 里原本内联注册的登录/凭据类 handler。
// 抽出后 Handler 只剩路由表，单函数体量与单文件都可控。

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func handleLibrary(w http.ResponseWriter, r *http.Request) {
	lib := scan.LibraryCache.Get()
	viewer := GatewayViewer(r)
	// skeleton=1：剥掉每张专辑的曲目明细，只下发「有哪些专辑」。
	// 页面首屏只用到专辑本身（名字/歌手/封面/统计），曲目等打开专辑时
	// 再用 /api/library/album?id= 单独拉。不带这个参数时保持原样，
	// 导出、第三方这类需要整份数据的调用方不受影响。
	skel := r.URL.Query().Get("skeleton") == "1"
	switch {
	case skel && viewer:
		// 骨架 + 只读访客合并处理：一次复制同时脱敏与剥离曲目。
		lib = viewerSkeleton(lib)
	case skel:
		lib = scan.Skeleton(lib)
	case viewer:
		lib = libraryForViewer(lib)
	}
	WriteJSONCacheable(w, r, 200, lib, weakETag("library", scan.LibraryCache.Revision(), boolMark(viewer), boolMark(skel), etagUser(r)))
}

func handleLibraryAlbum(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	if id == "" {
		WriteErrC(w, 400, "missing_id", "缺少 id", nil)
		return
	}
	lib := scan.LibraryCache.Get()
	if GatewayViewer(r) {
		lib = libraryForViewer(lib)
	}
	al := scan.AlbumByID(lib, id)
	if al == nil {
		WriteErrC(w, 404, "album_not_found", "专辑不存在", nil)
		return
	}
	WriteJSON(w, 200, core.Obj{"ok": true, "album": al})
}

func handleTracks(w http.ResponseWriter, r *http.Request) {
	tracks := jobs.TrackList()
	viewer := GatewayViewer(r)
	out := make([]interface{}, 0, len(tracks))
	for _, t := range tracks {
		if viewer {
			t = trackForViewer(t)
		}
		out = append(out, t)
	}
	WriteJSONCacheable(w, r, 200, core.Obj{"tracks": out}, weakETag("tracks", strconv.FormatUint(store.DataVersion(), 10), boolMark(viewer), etagUser(r)))
}

func handleTrackOne(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	rec := jobs.TrackByID(id)
	if rec == nil {
		WriteErrC(w, 404, "track_not_found", "曲目不存在", nil)
		return
	}
	if GatewayViewer(r) {
		rec = trackForViewer(rec)
	}
	WriteJSON(w, 200, core.Obj{"ok": true, "track": rec})
}

func handleTrackFlag(w http.ResponseWriter, r *http.Request) {
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	id := core.Str(body["id"])
	rec := jobs.TrackByID(id)
	if rec == nil {
		WriteErrC(w, 404, "track_not_found", "曲目不存在", nil)
		return
	}
	dryRun := false
	if b, ok := body["dry_run"].(bool); ok {
		dryRun = b
	}
	flag := core.Str(body["flag"])
	val, _ := body["value"].(bool)
	// 带读取基线落盘：标记只改 flags/manual 相关字段，后台任务在这期间
	// 写入的 lrc_path、标签、核对结论不能被整条记录覆盖。
	base := core.CopyObj(rec)
	ok, code, msg, params := fix.SetFlag(rec, flag, val, dryRun)
	if !ok {
		WriteErrC(w, 400, code, msg, params)
		return
	}
	// 历史脏数据：旧版本可能把清空的 issues 存成 JSON null，这里无论取消还是
	// 标记都归一成 []，既修复库里的脏数据，也保证返回前端的记录不会让
	// t.issues.length 抛「Cannot read properties of null」。
	scan.SetIssues(rec, scan.IssueList(rec))
	if !dryRun {
		if err := jobs.SaveTrackBatch([]core.Obj{rec}, []core.Obj{base}); err != nil {
			WriteErrC(w, 500, "mark_save_failed", "标记保存失败："+err.Error(), core.Obj{"detail": err.Error()})
			return
		}
	}
	WriteJSON(w, 200, core.Obj{"ok": true, "message": msg, "message_code": code, "track": rec})
}

func handleTrackFlagBatch(w http.ResponseWriter, r *http.Request) {
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	ids := core.ParseStringList(body["ids"])
	flag := core.Str(body["flag"])
	val, _ := body["value"].(bool)
	dryRun := false
	if b, ok := body["dry_run"].(bool); ok {
		dryRun = b
	}
	if len(ids) == 0 {
		WriteErrC(w, 400, "no_tracks_selected", "未选择曲目", nil)
		return
	}
	switch flag {
	case "instrumental", "perfect", "notbilingual", "clear":
	default:
		WriteErrC(w, 400, "unsupported_mark", "不支持的标记："+flag, core.Obj{"flag": flag})
		return
	}
	tracks, skipped, updated, updatedBases := applyFlagBatch(ids, flag, val, dryRun)
	if len(updated) > 0 && !dryRun {
		// 一次落盘；带读取基线，避免覆盖并发任务刚写入的其它字段。
		if err := jobs.SaveTrackBatch(updated, updatedBases); err != nil {
			WriteErrC(w, 500, "mark_save_failed", "标记保存失败："+err.Error(), core.Obj{"detail": err.Error()})
			return
		}
		scan.LibraryCache.Reset()
	}
	msg, code := flagBatchMessage(flag, len(tracks), len(skipped))
	WriteJSON(w, 200, core.Obj{"ok": true, "message": msg, "tracks": tracks, "skipped": skipped,
		"message_code":   code,
		"message_params": core.Obj{"n": len(tracks), "skipped": len(skipped)}})
}

// applyFlagBatch 逐条改标记，返回成功与跳过的明细以及待落盘记录和读取基线。
func applyFlagBatch(ids []string, flag string, val, dryRun bool) (tracks, skipped []interface{}, updated, updatedBases []core.Obj) {
	tracks = []interface{}{}
	skipped = []interface{}{}
	for _, id := range ids {
		rec := jobs.TrackByID(id)
		if rec == nil {
			skipped = append(skipped, core.Obj{"id": id, "reason": "曲目不存在（可能还没扫描）", "reason_code": "track_not_found"})
			continue
		}
		base := core.CopyObj(rec)
		if flag == "clear" {
			// 与 1.8.38 批量「取消标记」一致：三种人工标记一起撤销
			for _, n := range []string{"instrumental", "perfect", "notbilingual"} {
				fix.SetFlag(rec, n, false, true)
			}
			scan.SetIssues(rec, scan.IssueList(rec)) // 归一历史 null issues
			updated = append(updated, rec)
			updatedBases = append(updatedBases, base)
			tracks = append(tracks, rec)
			continue
		}
		if ok, code, msg, params := fix.SetFlag(rec, flag, val, dryRun); ok {
			scan.SetIssues(rec, scan.IssueList(rec)) // 同单曲入口：归一历史 null issues
			updated = append(updated, rec)
			updatedBases = append(updatedBases, base)
			tracks = append(tracks, rec)
		} else {
			skipped = append(skipped, core.Obj{"id": id, "name": core.Str(rec["name"]), "reason": msg, "reason_code": code,
				"reason_params": params})
		}
	}
	return tracks, skipped, updated, updatedBases
}

// flagBatchMessage 组装回显文案与 message_code，保持与前端既有约定一致。
func flagBatchMessage(flag string, done, skipped int) (string, string) {
	label := map[string]string{"perfect": "标记已处理", "instrumental": "标记纯音乐",
		"notbilingual": "标记非双语", "clear": "取消标记"}[flag]
	msg := label + fmt.Sprintf(" %d 首", done)
	if skipped > 0 {
		msg += fmt.Sprintf("，跳过 %d 首", skipped)
	}
	code := map[string]string{
		"perfect": "flag_batch_perfect", "instrumental": "flag_batch_instrumental",
		"notbilingual": "flag_batch_notbilingual", "clear": "flag_batch_clear",
	}[flag]
	return msg, code
}

func handleArtistAliasSuggest(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		WriteErrC(w, 405, "method_post_only", "只支持 POST", nil)
		return
	}
	// 联网别名查询最多跑 120 秒，同步接口会被飞牛网关判 504。
	// 改为后台任务：秒回 job 快照，结果通过 /api/job 的 summary 取回。
	j := jobs.StartArtistAliases()
	WriteJSON(w, 200, j.Snapshot())
}

func handleSources(w http.ResponseWriter, r *http.Request) {
	cfg := store.LoadConfig()
	src := core.Obj{}
	for _, name := range []string{"lrclib", "netease", "qq"} {
		state := "unknown"
		msg, msgCode := "", ""
		if provider.ProviderOn(cfg, name) {
			if name == "lrclib" {
				if lr, ok := cfg["lrclib"].(core.Obj); ok && core.Str(lr["contact"]) == "" {
					state, msg = "warn", "LRCLIB 对匿名客户端限流较严，建议在「歌词选项」填联系邮箱；遇到 429 或提示受限时尤其需要"
					msgCode = "source_lrclib_contact_missing"
				} else {
					state = "ok"
				}
			} else {
				state = "ok"
			}
		} else {
			state, msg, msgCode = "warn", "已在设置里关闭", "source_disabled"
		}
		label := map[string]string{"lrclib": "LRCLIB", "netease": "网易云", "qq": "QQ音乐"}[name]
		src[name] = core.Obj{"state": state, "message": msg, "message_code": msgCode,
			"ts": time.Now().Unix(), "label": label}
	}
	out := core.Obj{"sources": src}
	if r.URL.Query().Get("probe") == "1" {
		// 同步接口里串行打多个平台，最坏要几分钟：飞牛网关/反代早超时了，
		// 用户拿到的是 504 错误页而不是 JSON。这里给整次探测一个总超时，
		// 用 WithCtx 把 ctx 挂到 provider 层，超时即中断在途请求。
		probeCtx, cancelProbe := context.WithTimeout(r.Context(), providerProbeTimeout)
		defer cancelProbe()
		pcfg, done := provider.WithCtx(cfg, probeCtx)
		defer done()
		sample := core.Obj{"netease": 0, "qq": 0, "qq_lyric": false, "timeout": false}
		probeTrack := core.Obj{"title": "海阔天空", "artist": "BEYOND", "duration": 0}
		if c := provider.SearchNetease(pcfg, probeTrack, 8); len(c) > 0 {
			sample["netease"] = len(c)
		}
		if probeCtx.Err() == nil {
			if c := provider.SearchQQ(pcfg, probeTrack, 8); len(c) > 0 {
				sample["qq"] = len(c)
				if lyric := provider.QqLyric(pcfg, c[0].ID); strings.TrimSpace(lyric) != "" {
					sample["qq_lyric"] = true
				}
			}
		}
		if probeCtx.Err() != nil {
			sample["timeout"] = true
			out["probe_note"] = fmt.Sprintf("探测超时（%d 秒），部分平台状态可能没取到，可稍后重试", int(providerProbeTimeout/time.Second))
		}
		out["sample"] = sample
	}
	WriteJSON(w, 200, out)
}

func handleLogs(w http.ResponseWriter, r *http.Request) {
	b, err := os.ReadFile(store.LogFile())
	if err != nil {
		WriteJSON(w, 200, core.Obj{"text": ""})
		return
	}
	lines := strings.Split(string(b), "\n")
	if len(lines) > 400 {
		lines = lines[len(lines)-400:]
	}
	WriteJSON(w, 200, core.Obj{"text": strings.Join(lines, "\n")})
}

func handleReport(w http.ResponseWriter, r *http.Request) {
	rows := [][]string{{"曲目", "专辑", "状态", "问题", "详情", "歌词路径"}}
	lib := scan.LibraryCache.Get()
	// 缓存为空 / builder 未注入时 albums 可能是 nil，直接断言会 panic。
	albums, _ := lib["albums"].([]core.Obj)
	for _, al := range albums {
		tracks, _ := al["tracks"].([]interface{})
		for _, tv := range tracks {
			t, ok := tv.(core.Obj)
			if !ok {
				continue
			}
			var codes, details []string
			if iss, ok := t["issues"].([]interface{}); ok {
				for _, iv := range iss {
					if i, ok := iv.(core.Obj); ok {
						codes = append(codes, core.Str(i["label"]))
						details = append(details, core.Str(i["detail"]))
					}
				}
			}
			rows = append(rows, []string{core.Str(t["name"]), core.Str(al["name"]), core.Str(t["status"]),
				strings.Join(codes, " / "), strings.Join(details, "；"), core.Str(t["lrc_name"])})
		}
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=MusicLibDoc-report.csv")
	_, _ = w.Write([]byte("\xEF\xBB\xBF"))
	for _, r := range rows {
		for i := range r {
			r[i] = CSVCell(r[i])
		}
		_, _ = w.Write([]byte(strings.Join(r, ",") + "\n"))
	}
}

func handleDownload(w http.ResponseWriter, r *http.Request) {
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	title := core.Str(body["title"])
	if title == "" {
		title = "匹配歌词"
	}
	j := jobs.StartDownload(body, title)
	if j == nil {
		WriteErrC(w, 409, "download_busy", "已有下载任务在进行，请等待完成后再试", nil)
		return
	}
	WriteJSON(w, 200, j.Snapshot())
}

// registerLibraryRoutes routes: 曲库视图与单曲读取、曲目标记。
func registerLibraryRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/library", RequireAuth(handleLibrary))
	// 单张专辑：骨架版曲库里没有曲目，前端打开专辑时按 id 补这一张。
	// 从完整视图里取，不重算，保证和列表里的统计口径一致。
	mux.HandleFunc("/api/library/album", RequireAuth(handleLibraryAlbum))
	mux.HandleFunc("/api/library/top-dirs", RequireAuth(handleLibraryTopDirs))
	mux.HandleFunc("/api/tracks", RequireAuth(handleTracks))
	mux.HandleFunc("/api/track", RequireAuth(handleTrackOne))
	mux.HandleFunc("/api/track/flag", RequireAuth(handleTrackFlag))
	mux.HandleFunc("/api/track/flag-batch", RequireAuth(handleTrackFlagBatch))
}

// registerIntakeRoutes routes: 入库账本的读取、撤销与更正。
func registerIntakeRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/intake/recent", RequireAuth(handleIntakeRecent))
	mux.HandleFunc("/api/intake/revert", RequireAuth(handleIntakeRevert))
	mux.HandleFunc("/api/intake/forget", RequireAuth(handleIntakeForget))
	mux.HandleFunc("/api/intake/mark", RequireAuth(handleIntakeMark))
	mux.HandleFunc("/api/intake/move", RequireAuth(handleIntakeMove))
}

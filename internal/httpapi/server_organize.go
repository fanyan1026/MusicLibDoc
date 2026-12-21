package httpapi

// 自动整理：预览（只读）、执行（任务化）、以及入库账本的查询与撤销。

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"net/http"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 看到的却是旧配置算出来的路径（只有「删除源文件」来自新表单），很容易搬错目录。
func organizeCfg(body core.Obj) core.Obj { return app.OrganizeCfg(body) }

// handleOrganizePreview 只算路径，不碰磁盘。
func (s *Server) handleOrganizePreview(w http.ResponseWriter, r *http.Request) {
	var body core.Obj
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		b, ok := ReadBodyOrReject(w, r)
		if !ok {
			return
		}
		body = b
	}
	cfg := organizeCfg(body)
	res, err := organize.Collect(cfg, organize.DefaultLimit)
	if err != nil {
		if errors.Is(err, organize.ErrBadConfig) {
			WriteErrC(w, 400, "organize_bad_config", "「待整理」或「目标音乐库」目录没设置好：请先填写两个存在的绝对路径", nil)
			return
		}
		// 具体目录单独给参数：detail 是中文诊断，英文界面只剩兜底文案时
		// 用户看不到到底是哪个目录读不了。只读访客不能拿到绝对路径和底层错误。
		org, _ := cfg["organize"].(core.Obj)
		inbox := core.Str(org["inbox"])
		if GatewayViewer(r) {
			WriteErrC(w, 500, "organize_preview_failed", "整理预览失败", core.Obj{"dir": viewerPath(r, inbox)})
			return
		}
		WriteErrC(w, 500, "organize_preview_failed", "整理预览失败："+err.Error(), core.Obj{"dir": inbox, "detail": err.Error()})
		return
	}

	// 目录边界通过后再按当前使用用户做 ACL：只读访客对「待整理」目录无权时，
	// 不应枚举其中的文件名、标签或规划结果。
	orgCfg, _ := cfg["organize"].(core.Obj)
	inboxPreview := core.Str(orgCfg["inbox"])
	if inboxPreview != "" && !aclAllows(r, inboxPreview) {
		WriteErrC(w, 403, "organize_dir_access_denied", "当前用户无权访问待整理目录", nil)
		return
	}

	items := make([]core.Obj, 0, len(res.Items))
	for _, it := range res.Items {
		// 逐曲目复查 ACL：目录放行不代表目录内每个子项都可读（跨授权子目录）。
		if it.Src != "" && !aclAllows(r, it.Src) {
			continue
		}
		// filepath.Base("") 会返回 "."，随行文件为空时必须留空，
		// 否则前端会显示「随行：歌词 . · 封面 .」。
		lyric, cover := "", ""
		if it.Lyric != "" {
			lyric = filepath.Base(it.Lyric)
		}
		if it.Cover != "" {
			cover = filepath.Base(it.Cover)
		}
		items = append(items, core.Obj{
			"src": it.Src, "dst": it.Dst, "dir": it.DstDir, "name": it.DstName,
			"ext": it.Ext, "conflict": it.Conflict, "verdict": it.Verdict,
			"reason": it.Reason, "quality": it.Quality, "target_quality": it.TargetQuality,
			"title": it.Title, "artist": it.Artist, "album_artist": it.AlbumArtist, "album": it.Album,
			"track": it.Track, "disc": it.Disc, "year": it.Year,
			"category": it.Category, "size": it.Size, "duration": it.Duration,
			"notes": it.Notes, "dir_hint": it.DirHint, "reused": it.ReusedDir,
			"blocked": it.Blocked,
			// 随行文件：只报「有没有」，不把待整理目录里的文件名塞进预览。
			"lyric": lyric,
			"cover": cover,
			"warn":  it.Conflict == "" && (len(it.Notes) > 0 || it.DirHint != ""),
		})
	}
	summary := organize.Summarize(res.Items)
	// 只读访客只给展示字段：绝对路径换成文件名/目录名，规划结果本身照常可见。
	for i, it := range items {
		items[i] = maskViewerPaths(r, it, "src", "dst", "dir")
	}

	warnings := res.Warnings
	if warnings == nil {
		warnings = []string{}
	}
	WriteJSON(w, 200, core.Obj{
		"dry_run":   true,
		"inbox":     viewerPath(r, res.Inbox),
		"root":      viewerPath(r, res.Root),
		"template":  res.Template,
		"overwrite": res.Overwrite,
		"items":     items,
		"summary": core.Obj{
			"total":       summary.Total,
			"ready":       summary.Ready,
			"warned":      summary.Warned,
			"conflicts":   summary.Conflicts,
			"uncertain":   summary.Uncertain,
			"inbox_total": res.Total,
			"limit":       res.Limit,
			"truncated":   res.Truncated(),
		},
		"warnings": warnings,
	})
}

// handleOrganizeStyle 返回内置命名风格，并从曲库现有路径反推当前库的形状。
// 反推用的是已经收进库的曲目，不含待整理目录，避免把「还没整理的」当成库的形状。
func (s *Server) handleOrganizeStyle(w http.ResponseWriter, r *http.Request) {
	// 纯只读：只读配置和曲库路径反推库形状，不写任何东西，前端也用 GET 拉取。
	// 不要给它加 RequireWrite——那会让设置页的「命名风格」下拉直接 405。
	cfg := store.LoadConfig()
	org, _ := cfg["organize"].(core.Obj)
	root := strings.TrimSpace(core.Str(org["root"]))
	var tracks store.Obj
	store.DbRead(func(db core.Obj) { tracks = store.DbTracks(db) })
	paths := make([]string, 0, len(tracks))
	for _, raw := range tracks {
		t, ok := raw.(core.Obj)
		if !ok {
			continue
		}
		if p := strings.TrimSpace(core.Str(t["path"])); p != "" {
			paths = append(paths, p)
		}
	}
	out := core.Obj{
		"presets": organize.Presets(),
		"root":    viewerPath(r, root),
		"tracks":  len(paths),
	}
	if g, ok := organize.DetectTemplate(paths, root); ok {
		out["detected"] = g
	}
	WriteJSON(w, 200, out)
}

// storedOrganizeDeleteSource 读取设置里保存的「整理成功后删除源文件」开关。
// 缺省为 false（与设置文案「默认关闭」一致），缺失时宁可保留源文件。
func storedOrganizeDeleteSource() bool {
	cfg := store.LoadConfig()
	if org, ok := cfg["organize"].(core.Obj); ok {
		if v, ok := org["delete_source"].(bool); ok {
			return v
		}
	}
	return false
}

// handleOrganizeRun 真正执行一次整理（任务化，可看进度）。
func (s *Server) handleOrganizeRun(w http.ResponseWriter, r *http.Request) {
	if !RequireWrite(w, r) {
		return
	}
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	// 请求没带 delete_source 时沿用已保存的整理开关；以前默认 true 会绕过用户
	// 设置的「整理成功后保留源文件」。只有显式传了布尔值才覆盖。
	deleteSource := storedOrganizeDeleteSource()
	if v, ok := body["delete_source"].(bool); ok {
		deleteSource = v
	}
	// 表单里的整理配置随任务一起提交：任务在后台重新读到的仍是同一份目录/模板，
	// 不会再出现「预览按新表单、执行按旧配置」的两套口径。
	var override core.Obj
	if raw, ok := body["organize"].(core.Obj); ok {
		if po, ok := store.SanitizeConfigPatch(core.Obj{"organize": raw})["organize"].(core.Obj); ok {
			override = po
		}
	}
	job := s.manager().StartOrganize(deleteSource, core.Str(body["title"]), override)
	if job == nil {
		WriteErrC(w, 409, "organize_busy", "已有扫描或全自动任务在进行，请等它结束后再整理", nil)
		return
	}
	// 直接回一份任务快照：前端拿到就能开始跟随进度，不用再猜 id 去列表里找。
	WriteJSON(w, 200, core.Obj{"ok": true, "job": job.Snapshot(), "delete_source": deleteSource})
}

// handleOrganizeTags 修改单个文件的文本标签。
// 允许两种来源：①「待整理」目录里的文件——改完前端重新预览，目标路径会按新标签重算；
// ②本应用刚刚放进库里、账本里还有记录的曲目——「最近入库」工作台里改标签用。
// 第二种按账本目标路径白名单比对，不接受任意路径，避免变成「认证用户可写库内任意文件」。
func (s *Server) handleOrganizeTags(w http.ResponseWriter, r *http.Request) {
	if !RequireWrite(w, r) {
		return
	}
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	src := strings.TrimSpace(core.Str(body["src"]))
	if src == "" {
		WriteErrC(w, 400, "missing_src_path", "缺少文件路径", nil)
		return
	}
	cfg := store.LoadConfig()
	org, _ := cfg["organize"].(core.Obj)
	inbox := strings.TrimSpace(core.Str(org["inbox"]))
	libTarget := intakeTagTarget(src)
	if inbox == "" && !libTarget {
		WriteErrC(w, 400, "organize_inbox_unset", "待整理目录未设置", nil)
		return
	}
	if !pathWithin(inbox, src) && !libTarget {
		WriteErrC(w, 400, "organize_path_not_allowed", "只允许修改「待整理」目录里的文件，或本应用入库过的曲目", nil)
		return
	}
	st, err := os.Stat(src)
	if err != nil || !st.Mode().IsRegular() {
		WriteErrC(w, 400, "file_not_regular", "文件不存在或不是普通文件", core.Obj{"name": filepath.Base(src)})
		return
	}
	if !store.IsAudioExt(strings.ToLower(filepath.Ext(src))) {
		WriteErrC(w, 400, "unsupported_audio_format", "不是支持的音频格式", core.Obj{"name": filepath.Base(src)})
		return
	}
	updates := map[string]string{}
	for _, k := range []string{"title", "artist", "album", "album_artist", "year", "track", "disc", "genre"} {
		if v, ok := body[k]; ok {
			updates[k] = strings.TrimSpace(core.Str(v))
		}
	}
	if len(updates) == 0 {
		WriteErrC(w, 400, "organize_tags_empty", "没有要写入的标签", nil)
		return
	}
	if err := media.WriteAudioTags(src, updates, nil, false); err != nil {
		WriteErrC(w, 500, "tag_write_failed", "写标签失败："+err.Error(), tagDetail(err))
		return
	}
	// 「最近入库」里的曲目已经进了曲库索引：文件标签写完后必须同步刷新索引，
	// 否则工作台列表仍按旧索引回填标题/歌手/专辑，看着像没改成功。
	// 待整理目录里的文件不在曲库，不需要同步。
	if libTarget {
		if err := syncLibraryIndexAfterOrganizeTagsWithRepo(src, cfg, s.repo()); err != nil {
			WriteErrC(w, 500, "tags_saved_index_failed",
				"标签已写入，但曲库索引保存失败："+err.Error(), core.Obj{"detail": err.Error()})
			return
		}
	}
	WriteJSON(w, 200, core.Obj{"ok": true, "src": viewerPath(r, src), "in_library": libTarget})
}

// syncLibraryIndexAfterOrganizeTags 按文件当前标签重建该曲目的索引记录。
// 走和单曲复检同一条读取口径，避免只改 title 却把 album/artist 留在旧值；
// 专辑名/专辑艺人变化时再按扫描口径整组重算 album_id，并迁移专辑元数据。
func syncLibraryIndexAfterOrganizeTags(src string, cfg core.Obj) error {
	return syncLibraryIndexAfterOrganizeTagsWithRepo(src, cfg, library.Tracks)
}

func syncLibraryIndexAfterOrganizeTagsWithRepo(src string, cfg core.Obj, repo library.TrackRepository) error {
	all := repo.List()
	var cur core.Obj
	for _, t := range all {
		if filepath.Clean(core.Str(t["path"])) == filepath.Clean(src) {
			cur = t
			break
		}
	}
	if cur == nil {
		// 账本命中但曲库索引里没有（文件刚移入、还没扫描）：没有可同步的记录。
		return nil
	}
	fresh := jobs.RecheckTrack(cur, core.Str(cur["lrc_path"]), cfg)
	reid := recomputeAlbumIDsForRecs(all, []core.Obj{fresh})
	if err := repo.SaveBatch([]core.Obj{fresh}, []core.Obj{cur}); err != nil {
		return err
	}
	if len(reid) > 0 {
		artistChanged := core.Str(fresh["album_artist"]) != core.Str(cur["album_artist"])
		migrateAlbumMetaAfterReidWithRepo(repo, reid, core.Str(fresh["album_name"]), artistChanged, []core.Obj{fresh})
	}
	return nil
}

const maxOrganizeTagBatch = app.MaxOrganizeTagBatch

func (s *Server) handleOrganizeTagsBatch(w http.ResponseWriter, r *http.Request) {
	if !RequireWrite(w, r) {
		return
	}
	body, ok := ReadBodyOrRejectLimit(w, r, MaxCoverBodyBytes)
	if !ok {
		return
	}
	inbox, srcs, fail := app.OrganizeTagBatchList(body["srcs"])
	if fail != nil {
		WriteErrC(w, statusOfTagFail(fail), fail.Code, fail.Msg, fail.Params)
		return
	}
	tb, fail := app.OrganizeTagBatchFrom(body)
	if fail != nil {
		WriteErrC(w, statusOfTagFail(fail), fail.Code, fail.Msg, fail.Params)
		return
	}
	res, fail := app.ApplyOrganizeTagBatch(inbox, srcs, tb)
	if fail != nil {
		WriteErrC(w, statusOfTagFail(fail), fail.Code, fail.Msg, fail.Params)
		return
	}
	WriteJSON(w, 200, core.Obj{
		"ok": res.Failed == 0, "updated": res.Updated, "failed": res.Failed,
		"errors": res.Errors, "error_items": res.Items,
	})
}

func statusOfTagFail(fail *app.TagEditFail) int {
	if fail.Status > 0 {
		return fail.Status
	}
	return 500
}

// pathWithin 判断 p 是否严格在 root 内部（root 自身不算）。
//
// 不再用「Clean + 字符串前缀」：那套口径与 store.SafeInside 不一致，遇到
// root 内指向库外的符号链接会把库外路径判成库内。手动入库还允许 overwrite，
// 一旦写穿就是库外文件被覆盖。这里直接复用 SafeInside 的解析口径（绝对化 +
// EvalSymlinks，目标不存在时解析父目录）。
func pathWithin(root, p string) bool { return app.PathWithin(root, p) }

// intakeTagTarget 判断路径是不是本应用入库过、还没结案的曲目目标。
// 只认账本里的 dst：文件后来被用户自己挪走、账本没跟着走的，一律不认。
func intakeTagTarget(p string) bool { return app.IntakeTagTarget(p) }

// outcomeResponse 把执行结果里的说明同时给出中文兜底和稳定 code；
// 多条说明按顺序放在 note_parts，单条仍保留 note_code/note_params 便于旧前端。
func outcomeResponse(out organize.Outcome) core.Obj { return app.OutcomeResponse(out) }

// registerOrganizeRoutes routes: 自动整理预览/执行与整理相关标签。
func (s *Server) registerOrganizeRoutes(mux *http.ServeMux) {
	// 自动整理预览：只算路径，不碰文件（P1）。
	// 放在 /api/tracks 之前注册，和曲库读接口归在一起。
	mux.HandleFunc("/api/organize/preview", RequireAuth(s.handleOrganizePreview))
	// 执行整理与入库账本。执行是任务化的，前端拿 job_id 看进度；
	// 账本只读，撤销是唯一的写操作。
	mux.HandleFunc("/api/organize/run", RequireAuth(s.handleOrganizeRun))
	mux.HandleFunc("/api/organize/one", RequireAuth(s.handleOrganizeOne))
	mux.HandleFunc("/api/organize/tags", RequireAuth(s.handleOrganizeTags))
	mux.HandleFunc("/api/organize/tags/batch", RequireAuth(s.handleOrganizeTagsBatch))
	mux.HandleFunc("/api/organize/style", RequireAuth(s.handleOrganizeStyle))
}

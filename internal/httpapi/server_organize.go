package httpapi

// 自动整理：预览（只读）、执行（任务化）、以及入库账本的查询与撤销。

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"net/http"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// organizeCfg 返回本次操作真正生效的整理配置：前端带当前表单快照就叠在已保存配置上。
// 以前预览/执行都只读 store.LoadConfig()，用户改完待整理目录/模板没点保存就直接预览，
// 看到的却是旧配置算出来的路径（只有「删除源文件」来自新表单），很容易搬错目录。
func organizeCfg(body core.Obj) core.Obj {
	cfg := store.LoadConfig()
	if len(body) == 0 {
		return cfg
	}
	raw, ok := body["organize"].(core.Obj)
	if !ok || len(raw) == 0 {
		return cfg
	}
	// 复用配置写入的白名单校验：前端传的是表单原值，非法值（含 ".." 的模板、空目录名）就地丢弃。
	patch := store.SanitizeConfigPatch(core.Obj{"organize": raw})
	po, ok := patch["organize"].(core.Obj)
	if !ok || len(po) == 0 {
		return cfg
	}
	base := core.Obj{}
	if cur, ok := cfg["organize"].(core.Obj); ok {
		for k, v := range cur {
			base[k] = v
		}
	}
	cfg["organize"] = store.MergeObj(base, po)
	return cfg
}

// handleOrganizePreview 只算路径，不碰磁盘。
func handleOrganizePreview(w http.ResponseWriter, r *http.Request) {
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
		WriteErr(w, organizeErrCode(err), organizeErrText(err))
		return
	}

	items := make([]core.Obj, 0, len(res.Items))
	for _, it := range res.Items {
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

// organizeErrCode 把配置类错误映射成 400，其余按 500。
func organizeErrCode(err error) int {
	if errors.Is(err, organize.ErrBadConfig) {
		return 400
	}
	return 500
}

func organizeErrText(err error) string {
	if errors.Is(err, organize.ErrBadConfig) {
		return "「待整理」或「目标音乐库」目录没设置好：请先填写两个存在的绝对路径"
	}
	return err.Error()
}

// handleOrganizeStyle 返回内置命名风格，并从曲库现有路径反推当前库的形状。
// 反推用的是已经收进库的曲目，不含待整理目录，避免把「还没整理的」当成库的形状。
func handleOrganizeStyle(w http.ResponseWriter, r *http.Request) {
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

// handleOrganizeRun 真正执行一次整理（任务化，可看进度）。
func handleOrganizeRun(w http.ResponseWriter, r *http.Request) {
	if !RequireWrite(w, r) {
		return
	}
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	deleteSource := true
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
	job := jobs.StartOrganize(deleteSource, core.Str(body["title"]), override)
	if job == nil {
		WriteErr(w, 409, "已有扫描或全自动任务在进行，请等它结束后再整理")
		return
	}
	// 直接回一份任务快照：前端拿到就能开始跟随进度，不用再猜 id 去列表里找。
	WriteJSON(w, 200, core.Obj{"ok": true, "job": job.Snapshot(), "delete_source": deleteSource})
}

// handleOrganizeTags 修改待整理目录里单个文件的文本标签。
// 只允许「待整理」目录内的音频文件；改完前端重新预览，目标路径会按新标签重算。
func handleOrganizeTags(w http.ResponseWriter, r *http.Request) {
	if !RequireWrite(w, r) {
		return
	}
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	src := strings.TrimSpace(core.Str(body["src"]))
	if src == "" {
		WriteErr(w, 400, "缺少文件路径")
		return
	}
	cfg := store.LoadConfig()
	org, _ := cfg["organize"].(core.Obj)
	inbox := strings.TrimSpace(core.Str(org["inbox"]))
	if inbox == "" {
		WriteErr(w, 400, "待整理目录未设置")
		return
	}
	if !pathWithin(inbox, src) {
		WriteErr(w, 400, "只允许修改「待整理」目录里的文件")
		return
	}
	st, err := os.Stat(src)
	if err != nil || !st.Mode().IsRegular() {
		WriteErr(w, 400, "文件不存在或不是普通文件")
		return
	}
	if !store.IsAudioExt(strings.ToLower(filepath.Ext(src))) {
		WriteErr(w, 400, "不是支持的音频格式")
		return
	}
	updates := map[string]string{}
	for _, k := range []string{"title", "artist", "album", "album_artist", "year", "track", "disc", "genre"} {
		if v, ok := body[k]; ok {
			updates[k] = strings.TrimSpace(core.Str(v))
		}
	}
	if len(updates) == 0 {
		WriteErr(w, 400, "没有要写入的标签")
		return
	}
	if err := media.WriteAudioTags(src, updates, nil, false); err != nil {
		WriteErr(w, 500, "写标签失败："+err.Error())
		return
	}
	WriteJSON(w, 200, core.Obj{"ok": true, "src": viewerPath(r, src)})
}

// pathWithin 判断 p 是否严格在 root 内部（root 自身不算）。
//
// 不再用「Clean + 字符串前缀」：那套口径与 store.SafeInside 不一致，遇到
// root 内指向库外的符号链接会把库外路径判成库内。手动入库还允许 overwrite，
// 一旦写穿就是库外文件被覆盖。这里直接复用 SafeInside 的解析口径（绝对化 +
// EvalSymlinks，目标不存在时解析父目录）。
func pathWithin(root, p string) bool {
	if strings.TrimSpace(root) == "" || strings.TrimSpace(p) == "" {
		return false
	}
	if filepath.Clean(root) == filepath.Clean(p) {
		return false
	}
	return store.SafeInside(p, []string{root})
}

// handleOrganizeOne 手动入库：人确认过的单条落位。
//
// 和自动整理的区别只有两点，其余校验完全共用：
//   - 目标路径由人给（预览算出来的，或者人改过的），不信规划；
//   - 允许显式覆盖已存在的同名文件（自动流程永远不给这个开关）。
//
// 目标在库内、扩展名不变、源存在且可读这些硬约束仍然由服务端再审一遍，
// 前端改路径不能绕过。
func handleOrganizeOne(w http.ResponseWriter, r *http.Request) {
	if !RequireWrite(w, r) {
		return
	}
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	src := strings.TrimSpace(core.Str(body["src"]))
	dst := strings.TrimSpace(core.Str(body["dst"]))
	if src == "" || dst == "" {
		WriteErr(w, 400, "缺少源文件或目标路径")
		return
	}
	cfg := store.LoadConfig()
	org, _ := cfg["organize"].(core.Obj)
	root := strings.TrimSpace(core.Str(org["root"]))
	if root == "" || !store.ValidMusicDir(root) {
		WriteErr(w, 400, "目标音乐库目录未设置，无法入库")
		return
	}

	dst = filepath.Clean(dst)
	if !pathWithin(root, dst) {
		WriteErr(w, 400, "目标路径必须落在「目标音乐库」目录里")
		return
	}

	fi, err := os.Stat(src)
	if err != nil {
		WriteErr(w, 400, "源文件不存在："+err.Error())
		return
	}
	if fi.IsDir() {
		WriteErr(w, 400, "源路径是目录")
		return
	}
	ext := strings.ToLower(filepath.Ext(src))
	if !store.IsAudioExt(ext) {
		WriteErr(w, 400, "源文件不是支持的音频格式")
		return
	}
	if !strings.EqualFold(filepath.Ext(dst), ext) {
		WriteErr(w, 400, "目标文件扩展名必须和源文件一致")
		return
	}
	if dst == filepath.Clean(src) {
		WriteErr(w, 400, "目标路径和源路径相同")
		return
	}
	if dfi, statErr := os.Stat(dst); statErr == nil {
		if dfi.IsDir() {
			WriteErr(w, 400, "目标路径是一个目录")
			return
		}
		// 路径字符串不同不代表是两个文件：软链/硬链可以指向同一份数据。
		// 覆盖+删源时 os.Remove(src) 会把刚落位的目标删掉，这里直接拒绝。
		if os.SameFile(fi, dfi) {
			WriteErr(w, 400, "源文件与目标路径指向同一个文件（软链/硬链），不能互相覆盖")
			return
		}
	}

	deleteSource := true
	if v, ok := body["delete_source"].(bool); ok {
		deleteSource = v
	}
	overwrite, _ := body["overwrite"].(bool)

	// 源路径边界：只允许「待整理目录 / 音乐目录」里的文件入库。
	// 否则已认证调用者可以让进程把库外任意可读音频复制进来，再删掉原文件
	// 及其同名歌词——这是删除白名单外文件的能力，必须挡住。
	if !IntakeSourceAllowed(cfg, root, src) {
		WriteErr(w, 400, "源文件必须位于待整理目录或音乐目录内")
		return
	}

	// 随行文件（同名 .lrc、专辑封面）跟着一起入库：手动入库也享受，不另外要开关。
	lyric, cover := organize.SidecarsFor(src)
	out := organize.ExecuteItem(organize.Item{
		Src: src, Dst: dst, DstDir: filepath.Dir(dst), DstName: filepath.Base(dst),
		Lyric: lyric, Cover: cover,
	}, organize.ExecOptions{DeleteSource: deleteSource, Overwrite: overwrite})

	if out.Status == organize.ExecPlaced {
		ledgerNote := ""
		if led, err := intake.Default(); err == nil {
			newEntry, aerr := led.Add(intake.Entry{
				Source: intake.SourceInbox, Src: src, Dst: dst, Size: fi.Size(),
				Status: intake.StatusPlaced, Note: "手动入库",
				Sidecars: out.Sidecars,
			})
			if aerr != nil {
				ledgerNote = "文件已入库，但入库账本保存失败（撤销记录可能丢失）：" + aerr.Error()
			} else if overwrite {
				// 覆盖入库后，仍指着同一目标路径的旧记录必须作废：
				// 否则点撤销会把现在占位的这一首搬到旧歌的待整理目录。
				if old, ok := led.FindByDst(dst); ok && old.ID != newEntry.ID &&
					(old.Status == intake.StatusPlaced || old.Status == intake.StatusScanned) {
					if _, uerr := led.UpdateChecked(old.ID, intake.StatusReverted,
						"目标路径被手动入库覆盖，原记录作废（避免撤销搬错文件）"); uerr != nil {
						ledgerNote = "文件已入库，但旧记录作废失败：" + uerr.Error()
					}
				}
			}
		} else {
			ledgerNote = "文件已入库，但入库账本不可用（撤销记录可能丢失）：" + err.Error()
		}
		WriteJSON(w, 200, core.Obj{
			"status": out.Status, "note": out.Note, "dst": dst,
			"sidecars": len(out.Sidecars), "ledger_warning": ledgerNote,
		})
		return
	}
	WriteJSON(w, 200, core.Obj{
		"status": out.Status, "note": out.Note, "dst": dst,
		"sidecars": len(out.Sidecars),
	})
}

// IntakeSourceAllowed 判断手动入库的源路径是否在允许范围内：
// 待整理目录、目标音乐库、以及配置的所有音乐目录。
//
// 源路径不设边界时，已认证调用者能让进程读取并复制库外任意音频，
// 开启删源后还会连带删除原文件及其同名歌词。
func IntakeSourceAllowed(cfg store.Obj, root, src string) bool {
	allowed := store.MusicDirs(cfg)
	if strings.TrimSpace(root) != "" {
		allowed = append(allowed, root)
	}
	if org, ok := cfg["organize"].(store.Obj); ok {
		if inbox := strings.TrimSpace(core.Str(org["inbox"])); inbox != "" {
			allowed = append(allowed, inbox)
		}
	}
	return store.SafeInside(src, allowed)
}

// handleIntakeRecent 返回最近的入库记录，并附上曲库里的当前状态。
// 账本只记事实（谁、从哪来、到哪去）；「现在处理到哪一步」一律从曲库现读，
// 不维护第二套状态机，避免状态漂移。
func handleIntakeRecent(w http.ResponseWriter, r *http.Request) {
	led, err := intake.Default()
	if err != nil {
		WriteErr(w, 500, "入库账本不可用："+err.Error())
		return
	}
	limit := int(core.NumOr(r.URL.Query().Get("limit"), 50))
	if limit <= 0 || limit > 300 {
		limit = 50
	}
	entries := led.List(limit, r.URL.Query().Get("source"), r.URL.Query().Get("status"))

	tracksByPath := map[string]core.Obj{}
	store.DbRead(func(db core.Obj) {
		for _, raw := range store.DbTracks(db) {
			t, ok := raw.(core.Obj)
			if !ok {
				continue
			}
			if p := core.Str(t["path"]); p != "" {
				tracksByPath[p] = t
			}
		}
	})

	items := make([]core.Obj, 0, len(entries))
	for _, e := range entries {
		o := core.Obj{
			"id": e.ID, "at": e.At, "source": e.Source,
			"src": viewerPath(r, e.Src), "dst": viewerPath(r, e.Dst), "size": e.Size,
			"status": e.Status, "note": e.Note,
		}
		if len(e.Sidecars) > 0 {
			// 只报文件名：完整路径对用户没意义，还占屏幕。
			names := make([]interface{}, 0, len(e.Sidecars))
			for _, sc := range e.Sidecars {
				names = append(names, filepath.Base(sc))
			}
			o["sidecars"] = names
		}
		if t, ok := tracksByPath[e.Dst]; ok {
			// 已经进库了就把账本推到 scanned。扫描侧的推进只在「本次新增」时生效，
			// 万一那一轮扫描被整理任务占着槽位没跑成，这里现读曲库也能自愈。
			if e.Status == intake.StatusPlaced {
				if hit, serr := led.UpdateChecked(e.ID, intake.StatusScanned, "已入库"); hit {
					e.Status = intake.StatusScanned
					o["status"] = intake.StatusScanned
				} else if serr != nil {
					store.Logf("WARN", "入库账本推进状态失败："+serr.Error())
				}
			}
			o["in_library"] = true
			o["track_status"] = core.Str(t["status"])
			o["lrc"] = core.Str(t["lrc_path"]) != "" || core.Str(t["inline_key"]) != ""
			o["auto_at"] = core.NumOr(t["auto_at"], 0)
			o["auto_try"] = core.NumOr(t["auto_try"], 0)
			o["issues"] = t["issues"]
			o["album"] = core.Str(t["album"])
			o["title"] = core.Str(t["name"])
		}
		items = append(items, o)
	}
	WriteJSON(w, 200, core.Obj{"items": items})
}

// handleIntakeRevert 撤销一条入库：文件从库里搬回原处，并清理空的专辑目录。
func handleIntakeRevert(w http.ResponseWriter, r *http.Request) {
	if !RequireWrite(w, r) {
		return
	}
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(core.Str(body["id"]))
	if id == "" {
		WriteErr(w, 400, "缺少记录 id")
		return
	}
	led, err := intake.Default()
	if err != nil {
		WriteErr(w, 500, "入库账本不可用："+err.Error())
		return
	}
	e, ok := led.FindByID(id)
	if !ok {
		WriteErr(w, 404, "找不到这条入库记录")
		return
	}
	if e.Status != intake.StatusPlaced && e.Status != intake.StatusScanned {
		WriteErr(w, 409, "这条记录已经处理过，不能撤销")
		return
	}
	// 扫描补记的记录 Src==Dst：文件本来就在库里，没有「退回」这回事。
	// 直接说清楚并提示忽略，别让用户反复点撤销每次都 500。
	if sameCleanPath(e.Src, e.Dst) {
		WriteErr(w, 409, "这条记录是扫描补记的（源与目标相同），没有可退回的位置；如不再需要跟踪，请点「忽略」结案")
		return
	}

	cfg := store.LoadConfig()
	org, _ := cfg["organize"].(core.Obj)
	root := strings.TrimSpace(core.Str(org["root"]))
	if root == "" || !store.ValidMusicDir(root) {
		WriteErr(w, 400, "目标音乐库目录未设置，无法撤销")
		return
	}

	// 撤销是「把库里的文件搬回 e.Src」，随行文件也退回 e.Src 的同级目录。
	// 账本正常由服务端生成、可信；但一旦被污染（旧版本迁移、手工改 intake.json），
	// 这里就是任意路径写入。源路径必须落在「待整理目录或任一音乐目录」内。
	allowed := append([]string{root}, store.MusicDirs(cfg)...)
	if inbox := strings.TrimSpace(core.Str(org["inbox"])); inbox != "" {
		allowed = append(allowed, inbox)
	}
	if !store.SafeInside(e.Src, allowed) {
		WriteErr(w, 400, "这条记录的源路径不在待整理目录或音乐目录内，已拒绝撤销")
		return
	}

	if err := organize.RevertItem(e.Src, e.Dst, root, allowed, e.Size); err != nil {
		WriteErr(w, 500, "撤销失败："+err.Error())
		return
	}
	// 随行文件一起退回原目录；退不回去的（目标已有同名）就留在库里，
	// 如实报给用户看，不悄悄删掉别人的文件。
	moved, kept, shared := organize.RevertSidecars(e.Sidecars, filepath.Dir(e.Src))
	note := "已撤销，文件退回 " + filepath.Base(e.Src)
	if len(moved) > 0 {
		note += "；随行文件退回 " + strconv.Itoa(len(moved)) + " 个"
	}
	if len(kept) > 0 {
		note += "；未能退回 " + strconv.Itoa(len(kept)) + " 个（目标已有同名文件）"
	}
	if len(shared) > 0 {
		note += "；专辑共用封面保留在库里 " + strconv.Itoa(len(shared)) + " 个"
	}
	// 随行文件退完之后再清空目录：先清会把仍装着侧车的目录留下来。
	organize.PruneEmptyDirs(filepath.Dir(e.Dst), root)
	if _, serr := led.UpdateChecked(e.ID, intake.StatusReverted, note); serr != nil {
		// 文件已经退回原处，但账本没写进去：重启后这条记录会「复活」成已入库。
		// 不能报成功让用户以为一切都对上了。
		WriteErr(w, 500, "文件已退回原目录，但入库账本保存失败："+serr.Error()+"；重启后记录可能仍显示为已入库，请重试撤销或手改 data/intake.json")
		return
	}
	WriteJSON(w, 200, core.Obj{
		"ok": true, "sidecars_moved": len(moved), "sidecars_kept": len(kept),
	})
}

// sameCleanPath 判断两个路径是否指向同一位置（账本里 src==dst 的扫描补记）。
func sameCleanPath(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if a == "" || b == "" {
		return false
	}
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

// handleIntakeForget 把一条永远撤销不了的入库记录结案（忽略）。
// 不删文件、不动曲库，只改账本状态：记录保留可追溯，但不再参与撤销与
// 「路径归整理所有」的判定。
func handleIntakeForget(w http.ResponseWriter, r *http.Request) {
	if !RequireWrite(w, r) {
		return
	}
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(core.Str(body["id"]))
	if id == "" {
		WriteErr(w, 400, "缺少记录 id")
		return
	}
	led, err := intake.Default()
	if err != nil {
		WriteErr(w, 500, "入库账本不可用："+err.Error())
		return
	}
	e, ok := led.FindByID(id)
	if !ok {
		WriteErr(w, 404, "找不到这条入库记录")
		return
	}
	if e.Status != intake.StatusPlaced && e.Status != intake.StatusScanned {
		WriteErr(w, 409, "这条记录已经处理过，无需忽略")
		return
	}
	if _, serr := led.UpdateChecked(id, intake.StatusIgnored, "用户手动忽略：不再跟踪这条记录"); serr != nil {
		WriteErr(w, 500, "修改账本失败："+serr.Error())
		return
	}
	WriteJSON(w, 200, core.Obj{"ok": true, "status": intake.StatusIgnored})
}

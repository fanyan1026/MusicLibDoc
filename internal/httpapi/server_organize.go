package httpapi

// 自动整理：预览（只读）、执行（任务化）、以及入库账本的查询与撤销。

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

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
		if errors.Is(err, organize.ErrBadConfig) {
			WriteErrC(w, 400, "organize_bad_config", "「待整理」或「目标音乐库」目录没设置好：请先填写两个存在的绝对路径", nil)
			return
		}
		// 具体目录单独给参数：detail 是中文诊断，英文界面只剩兜底文案时
		// 用户看不到到底是哪个目录读不了。
		org, _ := cfg["organize"].(core.Obj)
		WriteErrC(w, 500, "organize_preview_failed", "整理预览失败："+err.Error(), core.Obj{"dir": core.Str(org["inbox"]), "detail": err.Error()})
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
	WriteJSON(w, 200, core.Obj{"ok": true, "src": viewerPath(r, src)})
}

// 待整理批量改标签：同一张专辑一次改公共字段。
// 只接受待整理目录里的文件；先全部校验再写，避免一半在库外时已经改了另一半。
const maxOrganizeTagBatch = 500

func handleOrganizeTagsBatch(w http.ResponseWriter, r *http.Request) {
	if !RequireWrite(w, r) {
		return
	}
	body, ok := ReadBodyOrRejectLimit(w, r, MaxCoverBodyBytes)
	if !ok {
		return
	}
	cfg := store.LoadConfig()
	org, _ := cfg["organize"].(core.Obj)
	inbox := strings.TrimSpace(core.Str(org["inbox"]))
	if inbox == "" {
		WriteErrC(w, 400, "organize_inbox_unset", "待整理目录未设置", nil)
		return
	}

	srcs := core.ParseStringList(body["srcs"])
	if len(srcs) == 0 {
		WriteErrC(w, 400, "organize_srcs_missing", "缺少要修改的文件", nil)
		return
	}
	if len(srcs) > maxOrganizeTagBatch {
		WriteErrC(w, 400, "batch_too_large", "一次最多批量修改 "+strconv.Itoa(maxOrganizeTagBatch)+" 首", core.Obj{"max": maxOrganizeTagBatch})
		return
	}

	updates := map[string]string{}
	for _, k := range []string{"artist", "album_artist", "album", "year", "disc", "genre"} {
		if v, ok := body[k]; ok {
			// 批量里空字符串表示「这项不修改」；逐首清空仍走单文件接口。
			if s := strings.TrimSpace(core.Str(v)); s != "" {
				updates[k] = s
			}
		}
	}
	if len(updates) == 0 {
		// 允许只换封面；下面会再判断 cover 是否真的有字节。
		if strings.TrimSpace(core.Str(body["cover_data"])) == "" {
			WriteErrC(w, 400, "organize_tags_empty", "没有要写入的标签", nil)
			return
		}
	}

	var cover []byte
	if raw := strings.TrimSpace(core.Str(body["cover_data"])); raw != "" {
		if i := strings.Index(raw, ","); strings.HasPrefix(raw, "data:") && i >= 0 {
			raw = raw[i+1:]
		}
		b, err := base64.StdEncoding.DecodeString(raw)
		if err != nil {
			WriteErrC(w, 400, "cover_invalid_base64", "封面数据不是有效的 base64", nil)
			return
		}
		if len(b) == 0 || len(b) > media.CoverEmbedMax {
			WriteErrC(w, 400, "cover_empty", "封面为空或超过大小上限", nil)
			return
		}
		norm, _, err := media.NormalizeCoverForEmbedding(b)
		if err != nil {
			err = core.NewDetailError("cover_decode_failed", err, core.Obj{"detail": err.Error()})
			WriteErrC(w, 400, "cover_unrecognized", "封面无法识别："+err.Error(), causeDetail(err))
			return
		}
		cover = norm
	}

	seen := map[string]bool{}
	clean := make([]string, 0, len(srcs))
	for _, raw := range srcs {
		src := strings.TrimSpace(raw)
		if src == "" || seen[src] {
			continue
		}
		seen[src] = true
		if !pathWithin(inbox, src) {
			WriteErrC(w, 400, "batch_outside_unsorted", "批量改标签只允许待整理目录里的文件："+filepath.Base(src), core.Obj{"name": filepath.Base(src)})
			return
		}
		st, err := os.Stat(src)
		if err != nil || !st.Mode().IsRegular() {
			WriteErrC(w, 400, "file_not_regular", "文件不存在或不是普通文件："+filepath.Base(src), core.Obj{"name": filepath.Base(src)})
			return
		}
		if !store.IsAudioExt(strings.ToLower(filepath.Ext(src))) {
			WriteErrC(w, 400, "unsupported_audio_format", "不是支持的音频格式："+filepath.Base(src), core.Obj{"name": filepath.Base(src)})
			return
		}
		clean = append(clean, src)
	}
	if len(clean) == 0 {
		WriteErrC(w, 400, "organize_files_empty", "没有可修改的文件", nil)
		return
	}

	updated := 0
	errs := make([]string, 0)
	errItems := make([]core.Obj, 0)
	for _, src := range clean {
		var err error
		if len(cover) > 0 {
			err = media.WriteAudioTagsWithCover(src, updates, cover, nil, false)
		} else {
			err = media.WriteAudioTags(src, updates, nil, false)
		}
		if err != nil {
			name := filepath.Base(src)
			detail := tagDetail(err)
			detail["name"] = name
			errs = append(errs, name+"："+err.Error())
			errItems = append(errItems, core.Obj{
				"error_code": "batch_tag_write_failed",
				"params":     detail,
				"error":      name + "：" + err.Error(),
			})
			continue
		}
		updated++
	}
	WriteJSON(w, 200, core.Obj{
		"ok": len(errs) == 0, "updated": updated, "failed": len(errs),
		"errors": errs, "error_items": errItems,
	})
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

// intakeTagTarget 判断路径是不是本应用入库过、还没结案的曲目目标。
// 只认账本里的 dst：文件后来被用户自己挪走、账本没跟着走的，一律不认。
func intakeTagTarget(p string) bool {
	clean := filepath.Clean(strings.TrimSpace(p))
	if clean == "" || clean == "." {
		return false
	}
	led, err := intake.Default()
	if err != nil {
		return false
	}
	for _, e := range led.List(0, "", "") {
		if e.Status != intake.StatusPlaced && e.Status != intake.StatusScanned {
			continue
		}
		if strings.EqualFold(filepath.Clean(e.Dst), clean) {
			return true
		}
	}
	return false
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
		WriteErrC(w, 400, "organize_src_dst_missing", "缺少源文件或目标路径", nil)
		return
	}
	cfg := store.LoadConfig()
	org, _ := cfg["organize"].(core.Obj)
	root := strings.TrimSpace(core.Str(org["root"]))
	if root == "" || !store.ValidMusicDir(root) {
		WriteErrC(w, 400, "organize_target_root_unset", "目标音乐库目录未设置，无法入库", nil)
		return
	}

	dst = filepath.Clean(dst)
	if !pathWithin(root, dst) {
		WriteErrC(w, 400, "organize_target_outside_root", "目标路径必须落在「目标音乐库」目录里", nil)
		return
	}

	fi, err := os.Stat(src)
	if err != nil {
		WriteErrC(w, 400, "source_file_missing", "源文件不存在："+err.Error(), core.Obj{"path": src})
		return
	}
	if fi.IsDir() {
		WriteErrC(w, 400, "organize_source_is_dir", "源路径是目录", nil)
		return
	}
	ext := strings.ToLower(filepath.Ext(src))
	if !store.IsAudioExt(ext) {
		WriteErrC(w, 400, "organize_source_not_audio", "源文件不是支持的音频格式", nil)
		return
	}
	if !strings.EqualFold(filepath.Ext(dst), ext) {
		WriteErrC(w, 400, "organize_target_ext_mismatch", "目标文件扩展名必须和源文件一致", nil)
		return
	}
	if dst == filepath.Clean(src) {
		WriteErrC(w, 400, "organize_same_path", "目标路径和源路径相同", nil)
		return
	}
	if dfi, statErr := os.Stat(dst); statErr == nil {
		if dfi.IsDir() {
			WriteErrC(w, 400, "organize_target_is_dir", "目标路径是一个目录", nil)
			return
		}
		// 路径字符串不同不代表是两个文件：软链/硬链可以指向同一份数据。
		// 覆盖+删源时 os.Remove(src) 会把刚落位的目标删掉，这里直接拒绝。
		if os.SameFile(fi, dfi) {
			WriteErrC(w, 400, "organize_same_file", "源文件与目标路径指向同一个文件（软链/硬链），不能互相覆盖", nil)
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
		WriteErrC(w, 400, "organize_source_outside_roots", "源文件必须位于待整理目录或音乐目录内", nil)
		return
	}
	// 手动/整张入库和自动入库共用同一套完整性校验；设置开启但机器上找不到
	// ffmpeg 时，手动操作只降级为警告（人已经明确确认过入库），自动入库仍严格暂停。
	integrityWarning := ""
	integrityWarnCode := ""
	var integrityWarnParams core.Obj
	if ok, issue, warning := jobs.CheckIntegrityForIngestDetail(org, src); !ok {
		msg := issue.Text
		if msg == "" {
			msg = "文件未通过完整性校验"
		}
		WriteErrC(w, 400, issue.API, msg, issue.Payload())
		return
	} else if warning != nil {
		integrityWarning = warning.Text
		integrityWarnCode = warning.Code
		integrityWarnParams = warning.Params
	}

	// 随行文件（同名 .lrc、专辑封面）跟着一起入库：手动入库也享受，不另外要开关。
	lyric, cover := organize.SidecarsFor(src)
	out := organize.ExecuteItem(organize.Item{
		Src: src, Dst: dst, DstDir: filepath.Dir(dst), DstName: filepath.Base(dst),
		Lyric: lyric, Cover: cover,
	}, organize.ExecOptions{DeleteSource: deleteSource, Overwrite: overwrite})

	if out.Status == organize.ExecPlaced {
		ledgerNote, ledgerCode := "", ""
		var ledgerParams core.Obj
		if led, err := intake.Default(); err == nil {
			newEntry, aerr := led.Add(intake.Entry{
				Source: intake.SourceInbox, Src: src, Dst: dst, Size: fi.Size(),
				Status: intake.StatusPlaced, Note: "手动入库",
				NoteParts: []intake.NotePart{{Text: "手动入库", Code: "intake_note_manual"}},
				// 手动/整张入库也必须有任务号：否则不进「最近入库」待确认队列，
				// 用户点完整张入库就找不到撤销入口。
				JobID:    "manual",
				Sidecars: out.Sidecars,
			})
			if aerr != nil {
				ledgerNote = "入库账本保存失败（撤销记录可能丢失）：" + aerr.Error()
				ledgerCode = "intake_ledger_save_failed"
				ledgerParams = core.Obj{"detail": aerr.Error()}
			} else if overwrite {
				// 覆盖入库后，仍指着同一目标路径的旧记录必须作废：
				// 否则点撤销会把现在占位的这一首搬到旧歌的待整理目录。
				if old, ok := led.FindByDst(dst); ok && old.ID != newEntry.ID &&
					(old.Status == intake.StatusPlaced || old.Status == intake.StatusScanned) {
					msg := "目标路径被手动入库覆盖，原记录作废（避免撤销搬错文件）"
					if _, uerr := led.UpdateCheckedParts(old.ID, intake.StatusReverted, msg,
						[]intake.NotePart{{Text: msg, Code: "intake_note_void_overwritten"}}); uerr != nil {
						ledgerNote = "旧记录作废失败：" + uerr.Error()
						ledgerCode = "intake_ledger_void_failed"
						ledgerParams = core.Obj{"detail": uerr.Error()}
					}
				}
			}
		} else {
			ledgerNote = "入库账本不可用（撤销记录可能丢失）：" + err.Error()
			ledgerCode = "intake_ledger_unavailable"
			ledgerParams = core.Obj{"detail": err.Error()}
		}
		resp := outcomeResponse(out)
		resp["dst"] = dst
		resp["sidecars"] = len(out.Sidecars)
		resp["ledger_warning"] = ledgerNote
		resp["ledger_warning_code"] = ledgerCode
		if len(ledgerParams) > 0 {
			resp["ledger_warning_params"] = ledgerParams
		}
		resp["integrity_warning"] = integrityWarning
		resp["integrity_warning_code"] = integrityWarnCode
		if len(integrityWarnParams) > 0 {
			resp["integrity_warning_params"] = integrityWarnParams
		}
		WriteJSON(w, 200, resp)
		return
	}
	resp := outcomeResponse(out)
	resp["dst"] = dst
	resp["sidecars"] = len(out.Sidecars)
	WriteJSON(w, 200, resp)
}

// outcomeResponse 把执行结果里的说明同时给出中文兜底和稳定 code；
// 多条说明按顺序放在 note_parts，单条仍保留 note_code/note_params 便于旧前端。
func outcomeResponse(out organize.Outcome) core.Obj {
	resp := core.Obj{"status": out.Status, "note": out.Note}
	switch len(out.Notes) {
	case 0:
	case 1:
		resp["note_code"] = out.Notes[0].Code
		if len(out.Notes[0].Params) > 0 {
			resp["note_params"] = out.Notes[0].Params
		}
	default:
		parts := make([]interface{}, 0, len(out.Notes))
		for _, p := range out.Notes {
			part := core.Obj{"note_code": p.Code, "text": p.Text}
			if len(p.Params) > 0 {
				part["note_params"] = p.Params
			}
			parts = append(parts, part)
		}
		resp["note_parts"] = parts
	}
	return resp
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

// intakeAlbumKey 与前端「同目录即同一张专辑」的判定保持一致。
func intakeAlbumKey(p string) string {
	return filepath.ToSlash(filepath.Dir(p))
}

// intakePage 按 offset/limit 切页；limit=0 表示从 offset 起全部。
func intakePage(all []intake.Entry, offset, limit int) ([]intake.Entry, bool) {
	if offset > len(all) {
		offset = len(all)
	}
	if len(all) == 0 || offset == len(all) {
		return []intake.Entry{}, false
	}
	end := len(all)
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	return all[offset:end], end < len(all)
}

// IntakeMaintenance 是后台维护入口：归档超期已确认记录，并把「已落位且已进曲库」
// 的记录推进到 scanned。放到定时任务里跑，读列表接口就不再负责写账本。
func IntakeMaintenance() {
	led, err := intake.Default()
	if err != nil {
		store.Logf("WARN", "Failed to maintain the intake ledger: "+err.Error())
		return
	}
	if n, aerr := led.ArchiveConfirmed(time.Now().AddDate(0, 0, -intake.ConfirmedRetentionDays).Unix()); aerr != nil {
		store.Logf("WARN", "Failed to archive confirmed intake records: "+aerr.Error())
	} else if n > 0 {
		store.Logf("INFO", "Archived "+strconv.Itoa(n)+" confirmed intake records past the retention period")
	}

	entries := led.List(0, "", "")
	placed := make([]intake.Entry, 0, len(entries))
	for _, e := range entries {
		if e.Status == intake.StatusPlaced {
			placed = append(placed, e)
		}
	}
	if len(placed) == 0 {
		return
	}
	tracksByPath := map[string]bool{}
	store.DbRead(func(db core.Obj) {
		for _, raw := range store.DbTracks(db) {
			t, ok := raw.(core.Obj)
			if !ok {
				continue
			}
			if p := core.Str(t["path"]); p != "" {
				tracksByPath[p] = true
			}
		}
	})
	ids := make([]string, 0, len(placed))
	for _, e := range placed {
		if tracksByPath[e.Dst] {
			ids = append(ids, e.ID)
		}
	}
	if len(ids) > 0 {
		if _, serr := led.UpdateCheckedManyParts(ids, intake.StatusPlaced, intake.StatusScanned, "已入库",
			[]intake.NotePart{{Text: "已入库", Code: "intake_note_checked"}}); serr != nil {
			store.Logf("WARN", "Failed to batch-advance intake ledger status: "+serr.Error())
		}
	}
}

// handleIntakeRecent 返回最近的入库记录，并附上曲库里的当前状态。
// 账本只记事实（谁、从哪来、到哪去）；「现在处理到哪一步」一律从曲库现读，
// 不维护第二套状态机，避免状态漂移。
func handleIntakeRecent(w http.ResponseWriter, r *http.Request) {
	led, err := intake.Default()
	if err != nil {
		WriteErrC(w, 500, "intake_ledger_unavailable", "入库账本不可用："+err.Error(), causeDetail(err))
		return
	}
	limit := 50
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		// Query 里是字符串，core.NumOr 不解析字符串；0 必须被当成 0（不截断），
		// 不能再回落到默认 50。
		if n, cerr := strconv.Atoi(raw); cerr == nil {
			limit = n
		}
		if limit < 0 {
			limit = 50
		}
		if limit > 1200 {
			limit = 1200
		}
	}
	offset := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("offset")); raw != "" {
		if n, cerr := strconv.Atoi(raw); cerr == nil && n > 0 {
			offset = n
		}
	}
	scope := r.URL.Query().Get("scope")
	var entries []intake.Entry
	total, truncated, hasMore := 0, false, false
	albumCounts := map[string]int{}
	switch scope {
	case "queue", "confirmed":
		var all []intake.Entry
		if scope == "queue" {
			all = led.Queue(0)
		} else {
			all = led.Confirmed(0)
		}
		total = len(all)
		for _, e := range all {
			albumCounts[intakeAlbumKey(e.Dst)]++
		}
		entries, hasMore = intakePage(all, offset, limit)
		truncated = hasMore
	default:
		// 不带 scope 的老接口也按完整集合算 total；limit 只控制返回条数。
		all := led.List(0, r.URL.Query().Get("source"), r.URL.Query().Get("status"))
		total = len(all)
		for _, e := range all {
			albumCounts[intakeAlbumKey(e.Dst)]++
		}
		entries, hasMore = intakePage(all, offset, limit)
		truncated = hasMore
	}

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
			"status": e.Status, "note": e.Note, "review": e.Review,
			"job_id": e.JobID,
		}
		if len(e.NoteParts) > 0 {
			parts := make([]interface{}, 0, len(e.NoteParts))
			for _, p := range e.NoteParts {
				part := core.Obj{"note_code": p.Code, "text": p.Text}
				if len(p.Params) > 0 {
					part["note_params"] = p.Params
				}
				parts = append(parts, part)
			}
			o["note_parts"] = parts
		}
		albumKey := intakeAlbumKey(e.Dst)
		o["album_key"] = albumKey
		if n := albumCounts[albumKey]; n > 0 {
			o["album_count"] = n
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
			o["in_library"] = true
			o["track_status"] = core.Str(t["status"])
			o["lrc"] = core.Str(t["lrc_path"]) != "" || core.Str(t["inline_key"]) != ""
			o["auto_at"] = core.NumOr(t["auto_at"], 0)
			o["auto_try"] = core.NumOr(t["auto_try"], 0)
			o["issues"] = t["issues"]
			o["album"] = core.Str(t["album"])
			o["title"] = core.Str(t["name"])
			// 工作台改标签要拿库里现值回填（文件标签与曲库索引同源，扫描后一致）。
			o["tag_title"] = core.Str(t["tag_title"])
			o["tag_artist"] = core.Str(t["tag_artist"])
			o["tag_album"] = core.Str(t["tag_album"])
			o["album_artist_tag"] = core.Str(t["album_artist_tag"])
			o["artist"] = core.Str(t["artist"])
			o["track_no"] = core.Str(t["track_no"])
			o["disc"] = core.Str(t["disc"])
		}
		items = append(items, o)
	}
	WriteJSON(w, 200, core.Obj{
		"items": items, "queue": len(led.Queue(0)),
		"confirmed": len(led.Confirmed(0)), "total": total, "truncated": truncated,
		"offset": offset, "has_more": hasMore,
	})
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
		WriteErrC(w, 400, "intake_record_id_missing", "缺少记录 id", nil)
		return
	}
	led, err := intake.Default()
	if err != nil {
		WriteErrC(w, 500, "intake_ledger_unavailable", "入库账本不可用："+err.Error(), causeDetail(err))
		return
	}
	e, ok := led.FindByID(id)
	if !ok {
		WriteErrC(w, 404, "intake_record_not_found", "找不到这条入库记录", nil)
		return
	}
	if e.Status == intake.StatusArchived {
		WriteErrC(w, 409, "intake_record_archived", "这条记录已过 30 天保留期，已归档，不能再撤销入库", nil)
		return
	}
	if e.Status != intake.StatusPlaced && e.Status != intake.StatusScanned {
		WriteErrC(w, 409, "intake_record_handled", "这条记录已经处理过，不能撤销", nil)
		return
	}
	// 扫描补记的记录 Src==Dst：文件本来就在库里，没有「退回」这回事。
	// 直接说清楚并提示忽略，别让用户反复点撤销每次都 500。
	if sameCleanPath(e.Src, e.Dst) {
		WriteErrC(w, 409, "intake_record_no_source", "这条记录是扫描补记的（源与目标相同），没有可退回的位置；如不再需要跟踪，请点「忽略」结案", nil)
		return
	}

	cfg := store.LoadConfig()
	org, _ := cfg["organize"].(core.Obj)
	root := strings.TrimSpace(core.Str(org["root"]))
	if root == "" || !store.ValidMusicDir(root) {
		WriteErrC(w, 400, "intake_target_root_unset", "目标音乐库目录未设置，无法撤销", nil)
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
		WriteErrC(w, 400, "intake_source_outside_roots", "这条记录的源路径不在待整理目录或音乐目录内，已拒绝撤销", nil)
		return
	}

	if err := organize.RevertItem(e.Src, e.Dst, root, allowed, e.Size); err != nil {
		WriteErrC(w, 500, "intake_undo_failed", "撤销失败："+err.Error(), causeDetail(err))
		return
	}
	// 随行文件一起退回原目录；退不回去的（目标已有同名）就留在库里，
	// 如实报给用户看，不悄悄删掉别人的文件。
	moved, kept, shared := organize.RevertSidecars(e.Sidecars, filepath.Dir(e.Src))
	note := "已撤销，文件退回 " + filepath.Base(e.Src)
	parts := []intake.NotePart{{
		Text: note, Code: "intake_undo_returned", Params: core.Obj{"name": filepath.Base(e.Src)},
	}}
	if len(moved) > 0 {
		t := "随行文件退回 " + strconv.Itoa(len(moved)) + " 个"
		note += "；" + t
		parts = append(parts, intake.NotePart{Text: t, Code: "intake_undo_sidecars_moved", Params: core.Obj{"n": len(moved)}})
	}
	if len(kept) > 0 {
		t := "未能退回 " + strconv.Itoa(len(kept)) + " 个（目标已有同名文件）"
		note += "；" + t
		parts = append(parts, intake.NotePart{Text: t, Code: "intake_undo_sidecars_kept", Params: core.Obj{"n": len(kept)}})
	}
	if len(shared) > 0 {
		t := "专辑共用封面保留在库里 " + strconv.Itoa(len(shared)) + " 个"
		note += "；" + t
		parts = append(parts, intake.NotePart{Text: t, Code: "intake_undo_cover_shared", Params: core.Obj{"n": len(shared)}})
	}
	// 随行文件退完之后再清空目录：先清会把仍装着侧车的目录留下来。
	organize.PruneEmptyDirs(filepath.Dir(e.Dst), root)
	if _, serr := led.UpdateCheckedParts(e.ID, intake.StatusReverted, note, parts); serr != nil {
		// 文件已经退回原处，但账本没写进去：重启后这条记录会「复活」成已入库。
		// 不能报成功让用户以为一切都对上了。
		WriteErrC(w, 500, "intake_undo_ledger_failed", "文件已退回原目录，但入库账本保存失败："+serr.Error()+"；重启后记录可能仍显示为已入库，请重试撤销或手改 data/intake.json", causeDetail(serr))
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
		WriteErrC(w, 400, "intake_record_id_missing", "缺少记录 id", nil)
		return
	}
	led, err := intake.Default()
	if err != nil {
		WriteErrC(w, 500, "intake_ledger_unavailable", "入库账本不可用："+err.Error(), causeDetail(err))
		return
	}
	e, ok := led.FindByID(id)
	if !ok {
		WriteErrC(w, 404, "intake_record_not_found", "找不到这条入库记录", nil)
		return
	}
	if e.Status == intake.StatusArchived {
		WriteErrC(w, 409, "intake_record_archived", "这条记录已过 30 天保留期，已归档，无需忽略", nil)
		return
	}
	if e.Status != intake.StatusPlaced && e.Status != intake.StatusScanned {
		WriteErrC(w, 409, "intake_record_handled", "这条记录已经处理过，无需忽略", nil)
		return
	}
	msg := "用户手动忽略：不再跟踪这条记录"
	if _, serr := led.UpdateCheckedParts(id, intake.StatusIgnored, msg,
		[]intake.NotePart{{Text: msg, Code: "intake_note_ignored"}}); serr != nil {
		WriteErrC(w, 500, "intake_ledger_update_failed", "修改账本失败："+serr.Error(), causeDetail(serr))
		return
	}
	WriteJSON(w, 200, core.Obj{"ok": true, "status": intake.StatusIgnored})
}

// handleIntakeMark 人工确认一条自动入库记录（或撤销确认）。
// 不动文件、不动曲库，只改账本里的 review 标记：确认后就不再进「最近入库」的待确认列表。
func handleIntakeMark(w http.ResponseWriter, r *http.Request) {
	if !RequireWrite(w, r) {
		return
	}
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(core.Str(body["id"]))
	if id == "" {
		WriteErrC(w, 400, "intake_record_id_missing", "缺少记录 id", nil)
		return
	}
	review := strings.TrimSpace(core.Str(body["review"]))
	if review != "" && review != intake.ReviewOK {
		WriteErrC(w, 400, "intake_review_invalid", "review 只能是空串（取消确认）或 ok（确认无误）", nil)
		return
	}
	led, err := intake.Default()
	if err != nil {
		WriteErrC(w, 500, "intake_ledger_unavailable", "入库账本不可用："+err.Error(), causeDetail(err))
		return
	}
	entry, ok := led.FindByID(id)
	if !ok {
		WriteErrC(w, 404, "intake_record_not_found", "找不到这条入库记录", nil)
		return
	}
	if entry.Status == intake.StatusArchived {
		WriteErrC(w, 409, "intake_record_archived", "这条记录已过 30 天保留期，已归档，不能再确认或取消确认", nil)
		return
	}
	hit, serr := led.MarkReview(id, review)
	if !hit {
		// 检查之后记录也可能被并发归档；再读一次状态，避免把 archived 说成已撤销/已忽略。
		if e, ok := led.FindByID(id); ok && e.Status == intake.StatusArchived {
			WriteErrC(w, 409, "intake_record_archived", "这条记录已过 30 天保留期，已归档，不能再确认或取消确认", nil)
			return
		}
		WriteErrC(w, 409, "intake_record_revoked", "这条记录已撤销或已忽略，不能再确认", nil)
		return
	}
	if serr != nil {
		WriteErrC(w, 500, "intake_confirm_save_failed", "确认标记保存失败："+serr.Error(), causeDetail(serr))
		return
	}
	WriteJSON(w, 200, core.Obj{"ok": true, "review": review})
}

// handleIntakeMove 在「最近入库」里把一首已经进库的曲目挪到新路径。
//
// 存在意义：自动整理算出来的路径不对（缺标签、地区判错）时，删掉路径体检之后
// 用户唯一的补救手段是「撤销—改标签—重新整理」，整条重来代价太大。这里允许
// 就地改一次目标路径：音频与同名歌词一起移动，账本跟着改，源位置不动（撤销仍然有效）。
// 只接受账本里记录过的、还没结案的曲目，目标是音乐库内且不覆盖任何已有文件。
func handleIntakeMove(w http.ResponseWriter, r *http.Request) {
	if !RequireWrite(w, r) {
		return
	}
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(core.Str(body["id"]))
	dst := strings.TrimSpace(core.Str(body["dst"]))
	if id == "" || dst == "" {
		WriteErrC(w, 400, "intake_move_fields_missing", "缺少记录 id 或新路径", nil)
		return
	}
	led, err := intake.Default()
	if err != nil {
		WriteErrC(w, 500, "intake_ledger_unavailable", "入库账本不可用："+err.Error(), causeDetail(err))
		return
	}
	e, ok := led.FindByID(id)
	if !ok {
		WriteErrC(w, 404, "intake_record_not_found", "找不到这条入库记录", nil)
		return
	}
	if e.Status == intake.StatusArchived {
		WriteErrC(w, 409, "intake_record_archived", "这条记录已过 30 天保留期，已归档，不能再改路径", nil)
		return
	}
	if e.Status != intake.StatusPlaced && e.Status != intake.StatusScanned {
		WriteErrC(w, 409, "intake_record_revoked", "这条记录已撤销或已忽略，不能再改路径", nil)
		return
	}
	cfg := store.LoadConfig()
	org, _ := cfg["organize"].(core.Obj)
	root := strings.TrimSpace(core.Str(org["root"]))
	if root == "" || !store.ValidMusicDir(root) {
		WriteErrC(w, 400, "intake_target_root_unset", "目标音乐库目录未设置，无法改路径", nil)
		return
	}

	dst = filepath.Clean(dst)
	if !pathWithin(root, dst) {
		WriteErrC(w, 400, "intake_path_outside_root", "新路径必须落在「目标音乐库」目录里", nil)
		return
	}
	if strings.EqualFold(dst, filepath.Clean(e.Dst)) {
		WriteErrC(w, 400, "intake_path_unchanged", "新路径和当前位置相同", nil)
		return
	}
	ext := strings.ToLower(filepath.Ext(dst))
	if !store.IsAudioExt(ext) {
		WriteErrC(w, 400, "intake_path_not_audio", "新路径必须是支持的音频格式", nil)
		return
	}
	if !strings.EqualFold(ext, filepath.Ext(e.Dst)) {
		WriteErrC(w, 400, "intake_ext_mismatch", "扩展名必须和原文件一致", nil)
		return
	}
	if _, serr := os.Stat(dst); serr == nil {
		WriteErrC(w, 409, "intake_target_exists", "新位置已经有同名文件，这里绝不覆盖；换个目录名再试", nil)
		return
	} else if !errors.Is(serr, os.ErrNotExist) {
		WriteErrC(w, 500, "target_check_failed", "无法确认新位置是否为空："+serr.Error(), causeDetail(serr))
		return
	}
	if fi, serr := os.Stat(e.Dst); serr != nil || fi.IsDir() {
		WriteErrC(w, 409, "intake_source_file_missing", "库里已经找不到这个文件（可能被手动挪走或删掉），先扫描一次再回来改路径", nil)
		return
	}

	// 歌词跟音频走；封面是整张专辑共用的，留在原专辑目录，别跟着单曲搬空。
	lyric, _ := organize.SidecarsFor(e.Dst)
	out := organize.ExecuteItem(organize.Item{
		Src: e.Dst, Dst: dst, DstDir: filepath.Dir(dst), DstName: filepath.Base(dst),
		Lyric: lyric,
	}, organize.ExecOptions{DeleteSource: true, Root: root})
	if out.Status != organize.ExecPlaced {
		// 没搬成：可能校验失败、也可能中途被别的进程动了；如实回报，不谎报成功。
		resp := outcomeResponse(out)
		resp["dst"] = viewerPath(r, e.Dst)
		WriteJSON(w, 200, resp)
		return
	}

	sidecars := repathedSidecars(e.Sidecars, e.Dst, out.Sidecars)
	organize.PruneEmptyDirs(filepath.Dir(e.Dst), root)
	// 保留原来的备注（可能是「落位时缺标签」之类的原因），再接上这次改路径。
	moveNote := "路径已改：" + filepath.Base(dst)
	note := moveNote
	parts := append([]intake.NotePart{}, e.NoteParts...)
	if len(parts) == 0 && e.Note != "" {
		// 旧账本只有中文原文，保留为无 code 片段，前端按原文显示。
		parts = append(parts, intake.NotePart{Text: e.Note})
	}
	if e.Note != "" {
		note = e.Note + "；" + moveNote
	}
	parts = append(parts, intake.NotePart{Text: moveNote, Code: "intake_note_repathed", Params: core.Obj{"name": filepath.Base(dst)}})
	if out.Note != "" {
		note += "；" + out.Note
	}
	for _, p := range out.Notes {
		parts = append(parts, intake.NotePart{Text: p.Text, Code: p.Code, Params: p.Params})
	}
	hit, serr := led.RepathedParts(id, dst, sidecars, note, parts)
	if serr != nil {
		// 文件已经在新位置了，账本没跟上：撤销会去找旧路径。必须报错，不能装作成功。
		WriteErrC(w, 500, "intake_move_ledger_failed", "文件已移动，但入库账本保存失败："+serr.Error()+"；请刷新列表后核对", causeDetail(serr))
		return
	}
	if !hit {
		// 移动前后记录可能被并发撤销/忽略，Repathed 会返回未命中。
		// 文件确实已经搬走，但账本状态已经变化，不能回「成功」让前端以为旧路径还可用。
		WriteErrC(w, 409, "intake_ledger_changed", "文件已移动到新路径，但账本状态已变化（可能被并发撤销或忽略）；请刷新列表核对", nil)
		return
	}
	resp := outcomeResponse(out)
	resp["ok"] = true
	resp["dst"] = viewerPath(r, dst)
	resp["sidecars"] = len(sidecars)
	resp["need_scan"] = true
	WriteJSON(w, 200, resp)
}

// repathedSidecars 给出改路径后的随行文件清单：同名歌词跟着改名换成新路径，
// 别的（专辑封面等）保持原地不动，再把这次真正落位的新文件并进来。
func repathedSidecars(old []string, oldDst string, placed []string) []string {
	base := strings.TrimSuffix(filepath.Base(oldDst), filepath.Ext(oldDst))
	out := make([]string, 0, len(old)+len(placed))
	for _, sc := range old {
		if strings.EqualFold(filepath.Base(sc), base+".lrc") {
			continue
		}
		out = append(out, sc)
	}
	return append(out, placed...)
}

// registerOrganizeRoutes routes: 自动整理预览/执行与整理相关标签。
func registerOrganizeRoutes(mux *http.ServeMux) {
	// 自动整理预览：只算路径，不碰文件（P1）。
	// 放在 /api/tracks 之前注册，和曲库读接口归在一起。
	mux.HandleFunc("/api/organize/preview", RequireAuth(handleOrganizePreview))
	// 执行整理与入库账本。执行是任务化的，前端拿 job_id 看进度；
	// 账本只读，撤销是唯一的写操作。
	mux.HandleFunc("/api/organize/run", RequireAuth(handleOrganizeRun))
	mux.HandleFunc("/api/organize/one", RequireAuth(handleOrganizeOne))
	mux.HandleFunc("/api/organize/tags", RequireAuth(handleOrganizeTags))
	mux.HandleFunc("/api/organize/tags/batch", RequireAuth(handleOrganizeTagsBatch))
	mux.HandleFunc("/api/organize/style", RequireAuth(handleOrganizeStyle))
}

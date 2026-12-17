package httpapi

// 入库账本：最近入库的分页读取、撤销、忽略、标记与移动。
// 整理动作本身在 server_organize.go。

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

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
func (s *Server) handleIntakeRecent(w http.ResponseWriter, r *http.Request) {
	led, err := intake.Default()
	if err != nil {
		WriteErrC(w, 500, "intake_ledger_unavailable", "入库账本不可用："+err.Error(), causeDetail(err))
		return
	}
	q := parseIntakeQuery(r)
	entries, total, albumCounts, hasMore := intakeSelect(led, q)
	tracks := intakeTracksByPath()
	items := make([]core.Obj, 0, len(entries))
	for _, e := range entries {
		items = append(items, intakeItem(r, e, albumCounts, tracks))
	}
	WriteJSON(w, 200, core.Obj{
		"items": items, "queue": len(led.Queue(0)),
		"confirmed": len(led.Confirmed(0)), "total": total, "truncated": hasMore,
		"offset": q.offset, "has_more": hasMore,
	})
}

// handleIntakeRevert 撤销一条入库：文件从库里搬回原处，并清理空的专辑目录。
func (s *Server) handleIntakeRevert(w http.ResponseWriter, r *http.Request) {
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
	led, e, ok := intakeRevertEntry(w, id)
	if !ok {
		return
	}
	root, allowed, ok := intakeRevertRoots(w, e)
	if !ok {
		return
	}
	organizeRevert(w, led, e, root, allowed)
}

// intakeRevertEntry 取账本与记录，并确认这条还能撤销（没归档、没处理完、有源）。
func intakeRevertEntry(w http.ResponseWriter, id string) (*intake.Ledger, intake.Entry, bool) {
	led, err := intake.Default()
	if err != nil {
		WriteErrC(w, 500, "intake_ledger_unavailable", "入库账本不可用："+err.Error(), causeDetail(err))
		return nil, intake.Entry{}, false
	}
	e, ok := led.FindByID(id)
	if !ok {
		WriteErrC(w, 404, "intake_record_not_found", "找不到这条入库记录", nil)
		return nil, intake.Entry{}, false
	}
	if e.Status == intake.StatusArchived {
		WriteErrC(w, 409, "intake_record_archived", "这条记录已过 30 天保留期，已归档，不能再撤销入库", nil)
		return nil, intake.Entry{}, false
	}
	if e.Status != intake.StatusPlaced && e.Status != intake.StatusScanned {
		WriteErrC(w, 409, "intake_record_handled", "这条记录已经处理过，不能撤销", nil)
		return nil, intake.Entry{}, false
	}
	// 扫描补记的记录 Src==Dst：文件本来就在库里，没有「退回」这回事。
	// 直接说清楚并提示忽略，别让用户反复点撤销每次都 500。
	if sameCleanPath(e.Src, e.Dst) {
		WriteErrC(w, 409, "intake_record_no_source", "这条记录是扫描补记的（源与目标相同），没有可退回的位置；如不再需要跟踪，请点「忽略」结案", nil)
		return nil, intake.Entry{}, false
	}
	return led, e, true
}

// intakeRevertRoots 取库根与允许的源路径白名单。
//
// 撤销是「把库里的文件搬回 e.Src」，随行文件也退回 e.Src 的同级目录。
// 账本正常由服务端生成、可信；但一旦被污染（旧版本迁移、手工改 intake.json），
// 这里就是任意路径写入。源路径必须落在「待整理目录或任一音乐目录」内。
func intakeRevertRoots(w http.ResponseWriter, e intake.Entry) (string, []string, bool) {
	cfg := store.LoadConfig()
	org, _ := cfg["organize"].(core.Obj)
	root := strings.TrimSpace(core.Str(org["root"]))
	if root == "" || !store.ValidMusicDir(root) {
		WriteErrC(w, 400, "intake_target_root_unset", "目标音乐库目录未设置，无法撤销", nil)
		return "", nil, false
	}
	allowed := append([]string{root}, store.MusicDirs(cfg)...)
	inbox := strings.TrimSpace(core.Str(org["inbox"]))
	if inbox != "" {
		allowed = append(allowed, inbox)
	}
	if !store.SafeInside(e.Src, allowed) {
		WriteErrC(w, 400, "intake_source_outside_roots", "这条记录的源路径不在待整理目录或音乐目录内，已拒绝撤销", nil)
		return "", nil, false
	}
	return root, allowed, true
}

// organizeRevert 搬回音频与随行文件，再清空目录并改账本。
func organizeRevert(w http.ResponseWriter, led *intake.Ledger, e intake.Entry, root string, allowed []string) {
	if err := organize.RevertItem(e.Src, e.Dst, root, allowed, e.Size); err != nil {
		WriteErrC(w, 500, "intake_undo_failed", "撤销失败："+err.Error(), causeDetail(err))
		return
	}
	// 随行文件一起退回原目录；退不回去的（目标已有同名）就留在库里，
	// 如实报给用户看，不悄悄删掉别人的文件。
	moved, kept, shared := organize.RevertSidecars(e.Sidecars, filepath.Dir(e.Src))
	note, parts := intakeRevertNotes(e.Src, moved, kept, shared)
	// 随行文件退完之后再清空目录：先清会把仍装着侧车的目录留下来。
	organize.PruneEmptyDirs(filepath.Dir(e.Dst), root)
	if _, serr := led.UpdateCheckedParts(e.ID, intake.StatusReverted, note, parts); serr != nil {
		// 文件已经退回原处，但账本没写进去：重启后这条记录会「复活」成已入库。
		// 不能报成功让用户以为一切都对上了。
		WriteErrC(w, 500, "intake_undo_ledger_failed", "文件已退回原目录，但入库账本保存失败："+serr.Error()+"；重启后记录可能仍显示为已入库，请重试撤销或手改 data/intake.json", causeDetail(serr))
		return
	}
	// 文件已经退回原位：先把指向旧路径的曲目记录删掉（否则列表仍显示已入库、
	// 点播放 404），再登记目录让常驻循环补一次扫描，重算专辑/歌手骨架。
	jobs.ForgetTrackByPath(e.Dst)
	jobs.RequestRescan(filepath.Dir(e.Dst))
	WriteJSON(w, 200, core.Obj{
		"ok": true, "sidecars_moved": len(moved), "sidecars_kept": len(kept),
	})
}

// intakeRevertNotes 拼撤销备注与逐段摘要：主文件、随行文件、没退回的、共用封面。
func intakeRevertNotes(src string, moved, kept, shared []string) (string, []intake.NotePart) {
	note := "已撤销，文件退回 " + filepath.Base(src)
	parts := []intake.NotePart{{
		Text: note, Code: "intake_undo_returned", Params: core.Obj{"name": filepath.Base(src)},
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
	return note, parts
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
func (s *Server) handleIntakeForget(w http.ResponseWriter, r *http.Request) {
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
func (s *Server) handleIntakeMark(w http.ResponseWriter, r *http.Request) {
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
func (s *Server) handleIntakeMove(w http.ResponseWriter, r *http.Request) {
	if !RequireWrite(w, r) {
		return
	}
	id, dst, ok := intakeMoveArgs(w, r)
	if !ok {
		return
	}
	led, err := intake.Default()
	if err != nil {
		WriteErrC(w, 500, "intake_ledger_unavailable", "入库账本不可用："+err.Error(), causeDetail(err))
		return
	}
	e, ok := intakeMoveEntry(w, led, id)
	if !ok {
		return
	}
	root, ok := intakeMoveRoot(w)
	if !ok {
		return
	}
	dst, ok = intakeMoveDst(w, e, root, dst)
	if !ok {
		return
	}
	intakeMoveApply(w, r, led, id, e, root, dst)
}

// intakeMoveArgs 读请求体里的记录 id 与新路径。
func intakeMoveArgs(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return "", "", false
	}
	id := strings.TrimSpace(core.Str(body["id"]))
	dst := strings.TrimSpace(core.Str(body["dst"]))
	if id == "" || dst == "" {
		WriteErrC(w, 400, "intake_move_fields_missing", "缺少记录 id 或新路径", nil)
		return "", "", false
	}
	return id, dst, true
}

// intakeMoveApply 落位、改账本并回响应。
func intakeMoveApply(w http.ResponseWriter, r *http.Request, led *intake.Ledger, id string, e intake.Entry, root, dst string) {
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
	note, parts := intakeMoveNotes(e, out, dst)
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
	// 文件已从旧目录搬到新目录：登记旧/新目录补扫，让曲库索引跟上，
	// 否则播放/详情仍指向旧路径，直到下次全量扫描。
	jobs.RequestRescan(filepath.Dir(e.Dst), filepath.Dir(dst))
	resp := outcomeResponse(out)
	resp["ok"] = true
	resp["dst"] = viewerPath(r, dst)
	resp["sidecars"] = len(sidecars)
	resp["need_scan"] = true
	WriteJSON(w, 200, resp)
}

// intakeMoveEntry 取记录并确认它仍在可以改路径的状态。
func intakeMoveEntry(w http.ResponseWriter, led *intake.Ledger, id string) (intake.Entry, bool) {
	e, ok := led.FindByID(id)
	if !ok {
		WriteErrC(w, 404, "intake_record_not_found", "找不到这条入库记录", nil)
		return intake.Entry{}, false
	}
	if e.Status == intake.StatusArchived {
		WriteErrC(w, 409, "intake_record_archived", "这条记录已过 30 天保留期，已归档，不能再改路径", nil)
		return intake.Entry{}, false
	}
	if e.Status != intake.StatusPlaced && e.Status != intake.StatusScanned {
		WriteErrC(w, 409, "intake_record_revoked", "这条记录已撤销或已忽略，不能再改路径", nil)
		return intake.Entry{}, false
	}
	return e, true
}

// intakeMoveRoot 取并校验目标音乐库根。
func intakeMoveRoot(w http.ResponseWriter) (string, bool) {
	cfg := store.LoadConfig()
	org, _ := cfg["organize"].(core.Obj)
	root := strings.TrimSpace(core.Str(org["root"]))
	if root == "" || !store.ValidMusicDir(root) {
		WriteErrC(w, 400, "intake_target_root_unset", "目标音乐库目录未设置，无法改路径", nil)
		return "", false
	}
	return root, true
}

// intakeMoveDst 校验新路径：库内、变过、同类音频、目标不占、源文件还在。
func intakeMoveDst(w http.ResponseWriter, e intake.Entry, root, dst string) (string, bool) {
	dst = filepath.Clean(dst)
	if !pathWithin(root, dst) {
		WriteErrC(w, 400, "intake_path_outside_root", "新路径必须落在「目标音乐库」目录里", nil)
		return "", false
	}
	if strings.EqualFold(dst, filepath.Clean(e.Dst)) {
		WriteErrC(w, 400, "intake_path_unchanged", "新路径和当前位置相同", nil)
		return "", false
	}
	ext := strings.ToLower(filepath.Ext(dst))
	if !store.IsAudioExt(ext) {
		WriteErrC(w, 400, "intake_path_not_audio", "新路径必须是支持的音频格式", nil)
		return "", false
	}
	if !strings.EqualFold(ext, filepath.Ext(e.Dst)) {
		WriteErrC(w, 400, "intake_ext_mismatch", "扩展名必须和原文件一致", nil)
		return "", false
	}
	if _, serr := os.Stat(dst); serr == nil {
		WriteErrC(w, 409, "intake_target_exists", "新位置已经有同名文件，这里绝不覆盖；换个目录名再试", nil)
		return "", false
	} else if !errors.Is(serr, os.ErrNotExist) {
		WriteErrC(w, 500, "target_check_failed", "无法确认新位置是否为空："+serr.Error(), causeDetail(serr))
		return "", false
	}
	if fi, serr := os.Stat(e.Dst); serr != nil || fi.IsDir() {
		WriteErrC(w, 409, "intake_source_file_missing", "库里已经找不到这个文件（可能被手动挪走或删掉），先扫描一次再回来改路径", nil)
		return "", false
	}
	return dst, true
}

// intakeMoveNotes 把旧备注保留下来，再接上这次改路径与落位过程的备注。
func intakeMoveNotes(e intake.Entry, out organize.Outcome, dst string) (string, []intake.NotePart) {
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
	return note, parts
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

// registerIntakeRoutes routes: 入库账本的读取、撤销与更正。
func (s *Server) registerIntakeRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/intake/recent", RequireAuth(s.handleIntakeRecent))
	mux.HandleFunc("/api/intake/revert", RequireAuth(s.handleIntakeRevert))
	mux.HandleFunc("/api/intake/forget", RequireAuth(s.handleIntakeForget))
	mux.HandleFunc("/api/intake/mark", RequireAuth(s.handleIntakeMark))
	mux.HandleFunc("/api/intake/move", RequireAuth(s.handleIntakeMove))
}

package httpapi

// 入库账本：最近入库的分页读取、撤销、忽略、标记与移动。
// 整理动作本身在 server_organize.go。

import (
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// IntakeSourceAllowed 判断手动入库的源路径是否在允许范围内：
// 待整理目录、目标音乐库、以及配置的所有音乐目录。
//
// 源路径不设边界时，已认证调用者能让进程读取并复制库外任意音频，
// 开启删源后还会连带删除原文件及其同名歌词。
func IntakeSourceAllowed(cfg store.Obj, root, src string) bool {
	cmdCfg, _ := organizeOneConfigFromStore(cfg)
	cmdCfg.Root = strings.TrimSpace(root)
	return app.IntakeSourceAllowed(cmdCfg, src)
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
	store.DbRead(func(lib *model.Library) {
		for _, t := range lib.Tracks {
			if p := t.Path; p != "" {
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
		if GatewayViewer(r) {
			WriteErrC(w, 500, "intake_ledger_unavailable", "入库账本不可用", viewerDetailParams(nil))
			return
		}
		WriteErrC(w, 500, "intake_ledger_unavailable", "入库账本不可用："+err.Error(), causeDetail(err))
		return
	}
	q := parseIntakeQuery(r)
	entries, total, albumCounts, hasMore := intakeSelect(led, q)
	tracks := intakeTracksByPath()
	items := make([]intakeItemView, 0, len(entries))
	for _, e := range entries {
		items = append(items, intakeItem(r, e, albumCounts, tracks))
	}
	WriteJSON(w, 200, intakeRecentResponse{
		Items: items, Queue: len(led.Queue(0)),
		Confirmed: len(led.Confirmed(0)), Total: total, Truncated: hasMore,
		Offset: q.offset, HasMore: hasMore,
	})
}

// intakeRevert 撤销一条入库：文件从库里搬回原处，并清理空的专辑目录。
func (s *Server) intakeRevert(r *http.Request) (httpkit.Response, error) {
	if err := requireWriteError(r); err != nil {
		return httpkit.Response{}, err
	}
	token, err := s.beginManualWriteError(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	defer jobs.ReleaseScanSlot("manual-write", token)
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	id := strings.TrimSpace(core.Str(body["id"]))
	confirm, _ := body["confirm"].(bool)
	if err := manualWriteLeaseError(token); err != nil {
		return httpkit.Response{}, err
	}
	res, fail := app.RevertIntakeWithLease(id, confirm, manualWriteAlive(false, token))
	if fail != nil {
		return httpkit.Response{}, intakeHandlerError(fail)
	}
	// 文件已经退回原位：先删旧路径曲目，再登记目录补扫。
	jobs.ForgetTrackByPath(res.OldDst)
	jobs.RequestRescan(filepath.Dir(res.OldDst))
	invalidateOrganizePreview()
	return httpkit.Response{Body: intakeRevertResponse{OK: true, SidecarsMoved: res.SidecarsMoved, SidecarsKept: res.SidecarsKept,
		Note: res.Note, NoteParts: maskViewerNoteParts(r, res.NoteParts)}}, nil
}

func intakeHandlerError(fail *app.IntakeError) *httpkit.HandlerError {
	status := fail.Status
	if status == 0 {
		status = 500
	}
	return httpkit.NewHandlerError(status, fail.Code, fail.Msg, fail.Params)
}

func writeIntakeError(w http.ResponseWriter, fail *app.IntakeError) {
	httpkit.WriteHandlerError(w, intakeHandlerError(fail))
}

// intakeForget 把一条永远撤销不了的入库记录结案（忽略）。
func (s *Server) intakeForget(r *http.Request) (httpkit.Response, error) {
	if err := requireWriteError(r); err != nil {
		return httpkit.Response{}, err
	}
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	if fail := app.ForgetIntake(strings.TrimSpace(core.Str(body["id"]))); fail != nil {
		return httpkit.Response{}, intakeHandlerError(fail)
	}
	return httpkit.Response{Body: intakeForgetResponse{OK: true, Status: intake.StatusIgnored}}, nil
}

// intakeMark 人工确认一条自动入库记录（或撤销确认）。
func (s *Server) intakeMark(r *http.Request) (httpkit.Response, error) {
	if err := requireWriteError(r); err != nil {
		return httpkit.Response{}, err
	}
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	review := strings.TrimSpace(core.Str(body["review"]))
	if fail := app.MarkIntake(strings.TrimSpace(core.Str(body["id"])), review); fail != nil {
		return httpkit.Response{}, intakeHandlerError(fail)
	}
	return httpkit.Response{Body: intakeMarkResponse{OK: true, Review: review}}, nil
}

// intakeMove 在「最近入库」里把一首已经进库的曲目挪到新路径。
//
// 存在意义：自动整理算出来的路径不对（缺标签、地区判错）时，删掉路径体检之后
// 用户唯一的补救手段是「撤销—改标签—重新整理」，整条重来代价太大。这里允许
// 就地改一次目标路径：音频与同名歌词一起移动，账本跟着改，源位置不动（撤销仍然有效）。
// 只接受账本里记录过的、还没结案的曲目，目标是音乐库内且不覆盖任何已有文件。
func (s *Server) intakeMove(r *http.Request) (httpkit.Response, error) {
	if err := requireWriteError(r); err != nil {
		return httpkit.Response{}, err
	}
	token, err := s.beginManualWriteError(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	defer jobs.ReleaseScanSlot("manual-write", token)
	id, dst, err := intakeMoveArgsError(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	if err := manualWriteLeaseError(token); err != nil {
		return httpkit.Response{}, err
	}
	res, fail := app.MoveIntake(id, dst, manualWriteAlive(false, token))
	if fail != nil {
		// 文件可能已落位但账本保存/状态核对失败：仍要忘掉旧路径并补扫新目录，
		// 避免曲库索引停留在已经不存在的旧路径上。
		if res.OldDst != "" && res.Dst != "" {
			syncIntakeMoveIndex(res)
		}
		return httpkit.Response{}, intakeHandlerError(fail)
	}
	if !res.Placed {
		return httpkit.Response{Body: intakeMovePendingResponse{OutcomeReply: res.Outcome, Dst: viewerPath(r, res.OldDst)}}, nil
	}
	// 账本已经指向新路径：先忘掉旧路径索引，再登记需要补扫的目录。
	// 旧文件被保留时不能再扫旧目录（否则会把残留旧文件重新登记成重复曲目）；
	// 同目录改名时新目录补扫仍会看到旧文件，只能靠前端警告提示手动删除。
	syncIntakeMoveIndex(res)
	return httpkit.Response{Body: intakeMovePlacedReply(res, viewerPath(r, res.Dst))}, nil
}

// syncIntakeMoveIndex 在音频已经落位后同步曲库索引：先删除旧路径的曲目记录，
// 再按旧文件是否保留决定补扫目录。
func syncIntakeMoveIndex(res app.IntakeMoveResult) {
	jobs.ForgetTrackByPath(res.OldDst)
	jobs.RequestRescan(intakeMoveRescanDirs(res)...)
}

// intakeMoveRescanDirs 决定改路径成功后要补扫的目录：旧文件已删除时新旧都要
// 扫（清旧条目/建新条目）；旧文件仍在时只扫新目录，避免把残留旧文件扫成重复。
func intakeMoveRescanDirs(res app.IntakeMoveResult) []string {
	if res.OldKept {
		return []string{filepath.Dir(res.Dst)}
	}
	return []string{filepath.Dir(res.OldDst), filepath.Dir(res.Dst)}
}

func intakeMovePlacedReply(res app.IntakeMoveResult, dstView string) intakeMovePlacedResponse {
	return intakeMovePlacedResponse{
		OutcomeReply: res.Outcome, OK: true, Dst: dstView,
		Sidecars: res.Sidecars, NeedScan: true, OldSourceKept: res.OldKept,
	}
}

type intakeRecentResponse struct {
	Items     []intakeItemView `json:"items"`
	Queue     int              `json:"queue"`
	Confirmed int              `json:"confirmed"`
	Total     int              `json:"total"`
	Truncated bool             `json:"truncated"`
	Offset    int              `json:"offset"`
	HasMore   bool             `json:"has_more"`
}

type intakeRevertResponse struct {
	OK            bool                 `json:"ok"`
	SidecarsMoved int                  `json:"sidecars_moved"`
	SidecarsKept  int                  `json:"sidecars_kept"`
	Note          string               `json:"note,omitempty"`
	NoteParts     []intakeNotePartView `json:"note_parts,omitempty"`
}

type intakeForgetResponse struct {
	OK     bool   `json:"ok"`
	Status string `json:"status"`
}

type intakeMarkResponse struct {
	OK     bool   `json:"ok"`
	Review string `json:"review"`
}

type intakeMovePendingResponse struct {
	app.OutcomeReply
	Dst string `json:"dst"`
}

type intakeMovePlacedResponse struct {
	app.OutcomeReply
	OK            bool   `json:"ok"`
	Dst           string `json:"dst"`
	Sidecars      int    `json:"sidecars"`
	NeedScan      bool   `json:"need_scan"`
	OldSourceKept bool   `json:"old_source_kept,omitempty"`
}

// intakeMoveArgsError 读请求体里的记录 id 与新路径，错误直接交给返回值式 handler。
func intakeMoveArgsError(r *http.Request) (string, string, error) {
	body, err := readBody(r)
	if err != nil {
		return "", "", err
	}
	id := strings.TrimSpace(core.Str(body["id"]))
	dst := strings.TrimSpace(core.Str(body["dst"]))
	if id == "" || dst == "" {
		return "", "", httpkit.NewHandlerError(400, "intake_move_fields_missing", "缺少记录 id 或新路径", nil)
	}
	return id, dst, nil
}

// repathedSidecars 保留给同包路径单测；实现已移到 app。
func repathedSidecars(old []string, oldDst string, placed []string) []string {
	return app.RepathedSidecars(old, oldDst, placed)
}

func (s *Server) registerIntakeRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/intake/recent", RequireAuth(s.handleIntakeRecent))
	mux.HandleFunc("/api/intake/revert", RequireAuth(httpkit.Handle(s.intakeRevert)))
	mux.HandleFunc("/api/intake/forget", RequireAuth(httpkit.Handle(s.intakeForget)))
	mux.HandleFunc("/api/intake/mark", RequireAuth(httpkit.Handle(s.intakeMark)))
	mux.HandleFunc("/api/intake/move", RequireAuth(httpkit.Handle(s.intakeMove)))
}

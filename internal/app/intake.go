package app

// 入库账本命令：撤销、忽略、确认、改路径。
// 这里不写 HTTP 响应，也不直接起任务；需要补扫/忘曲目的路径通过结果返回给调用方。

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/intent"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

type IntakeError struct {
	Status int
	Code   string
	Msg    string
	Params model.NoteParams
}

type IntakeRevertResult struct {
	OldDst        string
	SidecarsMoved int
	SidecarsKept  int
	Note          string
	NoteParts     []intake.NotePart
}

// OutcomeNotePart 是多段执行说明中的一段，note_params 保持原始 JSON 对象。
type OutcomeNotePart struct {
	NoteCode   string          `json:"note_code"`
	Text       string          `json:"text"`
	NoteParams json.RawMessage `json:"note_params,omitempty"`
}

// OutcomeReply 是单条/多条执行说明的响应体，字段名与旧 map 协议一致。
type OutcomeReply struct {
	Status     string            `json:"status"`
	Note       string            `json:"note"`
	NoteCode   *string           `json:"note_code,omitempty"`
	NoteParams json.RawMessage   `json:"note_params,omitempty"`
	NoteParts  []OutcomeNotePart `json:"note_parts,omitempty"`
}

type IntakeMoveResult struct {
	OldDst   string
	Dst      string
	Outcome  OutcomeReply
	Sidecars int
	Placed   bool
	NeedScan bool
	// OldKept 表示音频已落到新路径，但旧位置文件仍在（例如落位后租约超时、
	// 删除源失败或源文件被替换保留），调用方不能把旧目录重新补扫成重复曲目；
	// 同目录改名时新旧目录相同，补扫仍会看到旧文件，只能靠前端提示手动删除。
	OldKept bool
}

// IntakeRevertCommand 是撤销一条入库记录的命令；Alive 可选，失效时中止写操作。
type IntakeRevertCommand struct {
	ID            string
	ConfirmLegacy bool
	Alive         func() bool
}

// IntakeMarkCommand 是人工确认/取消确认一条入库记录的命令。
type IntakeMarkCommand struct {
	ID     string
	Review string
}

// IntakeMoveCommand 是最近入库里改目标路径的命令；Alive 可选，失效时中止。
type IntakeMoveCommand struct {
	ID    string
	Dst   string
	Alive func() bool
}

// Revert 撤销入库；ConfirmLegacy 为 true 时允许用户已二次确认的、缺少内容指纹的
// 旧账本或旧版刷新失败记录撤销，指纹不符的记录仍然拒绝。
func (s *IntakeService) Revert(cmd IntakeRevertCommand) (IntakeRevertResult, *IntakeError) {
	return revertIntake(cmd.ID, cmd.ConfirmLegacy, cmd.Alive)
}

func intakeLeaseExpiredError() *IntakeError {
	return &IntakeError{Status: 409, Code: "manual_write_lease_expired", Msg: core.ManualWriteLeaseMsg}
}

// intakeRevertPartialIOError 把部分撤销续作时的 I/O 失败映射成可恢复提示；
// 与内容冲突（ErrRevertConflict）不同，这里明确两份文件都未删除。
func intakeRevertPartialIOError(err error) *IntakeError {
	return &IntakeError{
		Status: 500,
		Code:   "intake_revert_partial_io",
		// err 自身已说明「撤销部分完成」，再加「撤销失败：」会自相矛盾。
		Msg:    err.Error() + "；未删除任何文件，排除读写问题后可重试撤销，或核对两份文件后忽略记录",
		Params: model.NoteParams{"detail": err.Error(), "retryable": true},
	}
}

func revertIntakeError(err error) *IntakeError {
	if errors.Is(err, organize.ErrLeaseExpired) {
		return intakeLeaseExpiredError()
	}
	if errors.Is(err, organize.ErrRevertLegacyNoFingerprint) {
		return &IntakeError{Status: 409, Code: "revert_needs_confirm", Msg: err.Error(),
			Params: model.NoteParams{"detail": err.Error(), "confirmable": true}}
	}
	if errors.Is(err, organize.ErrRevertNeedsConfirm) {
		return &IntakeError{Status: 409, Code: "revert_needs_confirm", Msg: err.Error(),
			Params: model.NoteParams{"detail": err.Error()}}
	}
	if errors.Is(err, organize.ErrRevertPartialIO) {
		return intakeRevertPartialIOError(err)
	}
	if errors.Is(err, organize.ErrRevertPartial) {
		msg := err.Error() + "；可重试撤销，或核对后忽略这条记录"
		params := model.NoteParams{"detail": err.Error()}
		if errors.Is(err, organize.ErrRevertConflict) {
			msg = err.Error() + "；请核对两份文件后手动处理或忽略这条记录"
			params["conflict"] = true
		}
		return &IntakeError{Status: 409, Code: "intake_revert_partial", Msg: msg, Params: params}
	}
	return &IntakeError{Status: 500, Code: "intake_undo_failed", Msg: "撤销失败：" + err.Error()}
}

func revertIntake(id string, confirm bool, alive func() bool) (IntakeRevertResult, *IntakeError) {
	if id == "" {
		return IntakeRevertResult{}, &IntakeError{Status: 400, Code: "intake_record_id_missing", Msg: "缺少记录 id"}
	}
	led, e, fail := intakeRevertEntry(id)
	if fail != nil {
		return IntakeRevertResult{}, fail
	}
	root, allowed, fail := intakeRevertRoots(e)
	if fail != nil {
		return IntakeRevertResult{}, fail
	}
	if alive != nil && !alive() {
		return IntakeRevertResult{}, intakeLeaseExpiredError()
	}
	// 撤销同样是「文件先退回、账本后写」，中途断了没人知道点了什么；先记意图。
	ticket := intentTicket(intent.KindIntakeRevert, e.Dst, e.Src)
	expectDstSize, expectDstMTime, expectDstHash := e.DestinationFingerprint()
	if err := organize.RevertItemFingerprint(e.Src, e.Dst, root, allowed, expectDstSize, expectDstMTime, expectDstHash, confirm, alive); err != nil {
		intentSettle(ticket, false, "撤销未完成")
		return IntakeRevertResult{}, revertIntakeError(err)
	}
	if alive != nil && !alive() {
		intentSettle(ticket, false, "撤销中写入租约失效")
		return IntakeRevertResult{}, intakeLeaseExpiredError()
	}
	moved, kept, shared, leftover := organize.RevertSidecarsWithLease(e.Sidecars, filepath.Dir(e.Src), allowed, alive)
	if alive != nil && !alive() {
		intentSettle(ticket, false, "随行文件退回中写入租约失效")
		return IntakeRevertResult{}, intakeLeaseExpiredError()
	}
	note, parts := intakeRevertNotes(e.Src, moved, kept, shared, leftover)
	organize.PruneEmptyDirs(filepath.Dir(e.Dst), root)
	revertedAt := time.Now().Unix()
	if st, statErr := os.Stat(e.Src); statErr == nil && st.ModTime().Unix() > revertedAt {
		revertedAt = st.ModTime().Unix()
	}
	if _, serr := led.MarkReverted(e.ID, revertedAt, note, parts); serr != nil {
		intentSettle(ticket, false, "文件已退回，账本保存失败："+serr.Error())
		return IntakeRevertResult{}, &IntakeError{Status: 500, Code: "intake_undo_ledger_failed",
			Msg: "文件已退回原目录，但入库账本保存失败：" + serr.Error() + "；重启后记录可能仍显示为已入库，请重试撤销或手改 data/intake.json"}
	}
	intentSettle(ticket, true, "")
	return IntakeRevertResult{OldDst: e.Dst, SidecarsMoved: len(moved), SidecarsKept: len(kept), Note: note, NoteParts: parts}, nil
}

func intakeRevertEntry(id string) (*intake.Ledger, intake.Entry, *IntakeError) {
	led, err := intake.Default()
	if err != nil {
		return nil, intake.Entry{}, &IntakeError{Status: 500, Code: "intake_ledger_unavailable", Msg: "入库账本不可用：" + err.Error()}
	}
	e, ok := led.FindByID(id)
	if !ok {
		return nil, intake.Entry{}, &IntakeError{Status: 404, Code: "intake_record_not_found", Msg: "找不到这条入库记录"}
	}
	if e.Status == intake.StatusArchived {
		return nil, intake.Entry{}, &IntakeError{Status: 409, Code: "intake_record_archived", Msg: "这条记录已过 30 天保留期，已归档，不能再撤销入库"}
	}
	if !intake.IsActionable(e) {
		return nil, intake.Entry{}, &IntakeError{Status: 409, Code: "intake_record_handled", Msg: "这条记录已经处理过，不能撤销"}
	}
	if !intake.IsPathActionable(e) {
		return nil, intake.Entry{}, intakePathLockedError()
	}
	if sameCleanPath(e.Src, e.Dst) {
		return nil, intake.Entry{}, &IntakeError{Status: 409, Code: "intake_record_no_source",
			Msg: "这条记录是扫描补记的（源与目标相同），没有可退回的位置；如不再需要跟踪，请点「忽略」结案"}
	}
	return led, e, nil
}

func intakeRevertRoots(e intake.Entry) (string, []string, *IntakeError) {
	cfg := store.LoadConfigSnapshot()
	root := ""
	inbox := ""
	if cfg != nil {
		root = strings.TrimSpace(cfg.Organize.Root)
		inbox = strings.TrimSpace(cfg.Organize.Inbox)
	}
	if root == "" || !store.ValidMusicDir(root) {
		return "", nil, &IntakeError{Status: 400, Code: "intake_target_root_unset", Msg: "目标音乐库目录未设置，无法撤销"}
	}
	libraryRoots := intakeLibraryRoots(cfg)
	allowed := append([]string{}, libraryRoots...)
	if inbox != "" {
		allowed = append(allowed, inbox)
	}
	if !cfg.RootPolicyForRoots(allowed).CheckStrict(e.Src).Allow {
		return "", nil, &IntakeError{Status: 400, Code: "intake_source_outside_roots",
			Msg: "这条记录的源路径不在待整理目录或音乐目录内，已拒绝撤销"}
	}
	if !cfg.RootPolicyForRoots(libraryRoots).CheckStrict(e.Dst).Allow {
		return "", nil, &IntakeError{Status: 400, Code: "intake_target_outside_roots",
			Msg: "这条记录的库内目标路径不在音乐目录内，已拒绝撤销"}
	}
	return root, allowed, nil
}

// intakePathLockedError 返回崩溃恢复待核对项禁止撤销/改路径的提示：
// 这类记录无法确认 Dst 是否本次写入，只能先核对后确认或忽略。
func intakePathLockedError() *IntakeError {
	return &IntakeError{
		Status: 409,
		Code:   "intake_path_locked",
		Msg:    "这条记录是崩溃恢复的待核对项，无法确认目标文件是本次落位的；请核对后确认或忽略，不能撤销或改路径",
	}
}

// intakeLibraryRoots 返回入库账本 Dst 允许落入的目录：目标音乐库根 + 所有音乐目录。
// 账本里的 Dst 会被撤销、改路径和改标签直接读写，不能只信账本里的字符串。
// 撤销是破坏性操作，仍按解析后的真实路径做严格 SafeInside 校验；改路径/改标签
// 走 intakeLooseLibraryPath，允许受支持的库内软链专辑布局。
func intakeLibraryRoots(cfg *store.Config) []string {
	if cfg == nil {
		return nil
	}
	music := make([]string, 0, len(cfg.MusicDirs))
	for _, d := range cfg.MusicDirs {
		// 与 store.MusicDirs 对旧配置的容错保持一致：空白项不参与根集合。
		if strings.TrimSpace(d) != "" {
			music = append(music, d)
		}
	}
	dirs := make([]string, 0, 1+len(music))
	if root := strings.TrimSpace(cfg.Organize.Root); root != "" {
		dirs = append(dirs, root)
	}
	return append(dirs, music...)
}

// intakeLooseLibraryPath 判断非破坏性操作（改路径、改标签）的库内路径。
// 库内专辑目录软链到其他卷时，真实路径可能在 music_dirs 之外，但逻辑路径仍在
// 音乐目录内，属于受支持布局；此时放行，但文件本身不能是软链，避免把库外文件
// 伪装成库内音频。库外脏账本路径仍会被拒绝。
func intakeLooseLibraryPath(path string, policy *store.RootPolicy) bool {
	clean := filepath.Clean(strings.TrimSpace(path))
	if clean == "" || clean == "." || policy == nil || !policy.CheckLoose(clean).Allow {
		return false
	}
	if policy.CheckStrict(clean).Allow {
		return true
	}
	fi, err := os.Lstat(clean)
	if err != nil {
		return false
	}
	return fi.Mode().IsRegular()
}

func (s *IntakeService) Forget(id string) *IntakeError {
	return forgetIntake(id)
}

func forgetIntake(id string) *IntakeError {
	if id == "" {
		return &IntakeError{Status: 400, Code: "intake_record_id_missing", Msg: "缺少记录 id"}
	}
	led, err := intake.Default()
	if err != nil {
		return &IntakeError{Status: 500, Code: "intake_ledger_unavailable", Msg: "入库账本不可用：" + err.Error()}
	}
	e, ok := led.FindByID(id)
	if !ok {
		return &IntakeError{Status: 404, Code: "intake_record_not_found", Msg: "找不到这条入库记录"}
	}
	if e.Status == intake.StatusArchived {
		return &IntakeError{Status: 409, Code: "intake_record_archived", Msg: "这条记录已过 30 天保留期，已归档，无需忽略"}
	}
	if !intake.IsActionable(e) {
		return &IntakeError{Status: 409, Code: "intake_record_handled", Msg: "这条记录已经处理过，无需忽略"}
	}
	msg := "用户手动忽略：不再跟踪这条记录"
	if _, serr := led.UpdateCheckedParts(id, intake.StatusIgnored, msg,
		[]intake.NotePart{{Text: msg, Code: "intake_note_ignored"}}); serr != nil {
		return &IntakeError{Status: 500, Code: "intake_ledger_update_failed", Msg: "修改账本失败：" + serr.Error()}
	}
	return nil
}

func (s *IntakeService) Mark(cmd IntakeMarkCommand) *IntakeError {
	return markIntake(cmd.ID, cmd.Review)
}

func markIntake(id, review string) *IntakeError {
	if id == "" {
		return &IntakeError{Status: 400, Code: "intake_record_id_missing", Msg: "缺少记录 id"}
	}
	if review != "" && review != intake.ReviewOK {
		return &IntakeError{Status: 400, Code: "intake_review_invalid", Msg: "review 只能是空串（取消确认）或 ok（确认无误）"}
	}
	led, err := intake.Default()
	if err != nil {
		return &IntakeError{Status: 500, Code: "intake_ledger_unavailable", Msg: "入库账本不可用：" + err.Error()}
	}
	entry, ok := led.FindByID(id)
	if !ok {
		return &IntakeError{Status: 404, Code: "intake_record_not_found", Msg: "找不到这条入库记录"}
	}
	if entry.Status == intake.StatusArchived {
		return &IntakeError{Status: 409, Code: "intake_record_archived", Msg: "这条记录已过 30 天保留期，已归档，不能再确认或取消确认"}
	}
	hit, serr := led.MarkReview(id, review)
	if !hit {
		if e, ok := led.FindByID(id); ok && e.Status == intake.StatusArchived {
			return &IntakeError{Status: 409, Code: "intake_record_archived", Msg: "这条记录已过 30 天保留期，已归档，不能再确认或取消确认"}
		}
		return &IntakeError{Status: 409, Code: "intake_record_revoked", Msg: "这条记录已撤销或已忽略，不能再确认"}
	}
	if serr != nil {
		return &IntakeError{Status: 500, Code: "intake_confirm_save_failed", Msg: "确认标记保存失败：" + serr.Error()}
	}
	return nil
}

func firstLeaseAlive(alive []func() bool) func() bool {
	if len(alive) > 0 {
		return alive[0]
	}
	return nil
}

func (s *IntakeService) Move(cmd IntakeMoveCommand) (IntakeMoveResult, *IntakeError) {
	return moveIntake(cmd.ID, cmd.Dst, cmd.Alive)
}

func moveIntake(id, dst string, alive func() bool) (IntakeMoveResult, *IntakeError) {
	aliveFn := alive
	if id == "" || dst == "" {
		return IntakeMoveResult{}, &IntakeError{Status: 400, Code: "intake_move_fields_missing", Msg: "缺少记录 id 或新路径"}
	}
	led, err := intake.Default()
	if err != nil {
		return IntakeMoveResult{}, &IntakeError{Status: 500, Code: "intake_ledger_unavailable", Msg: "入库账本不可用：" + err.Error()}
	}
	e, ok := led.FindByID(id)
	if !ok {
		return IntakeMoveResult{}, &IntakeError{Status: 404, Code: "intake_record_not_found", Msg: "找不到这条入库记录"}
	}
	if e.Status == intake.StatusArchived {
		return IntakeMoveResult{}, &IntakeError{Status: 409, Code: "intake_record_archived", Msg: "这条记录已过 30 天保留期，已归档，不能再改路径"}
	}
	if !intake.IsActionable(e) {
		return IntakeMoveResult{}, &IntakeError{Status: 409, Code: "intake_record_revoked", Msg: "这条记录已撤销或已忽略，不能再改路径"}
	}
	if !intake.IsPathActionable(e) {
		return IntakeMoveResult{}, intakePathLockedError()
	}
	root, policy, fail := intakeMoveRoots()
	if fail != nil {
		return IntakeMoveResult{}, fail
	}
	if !intakeLooseLibraryPath(e.Dst, policy) {
		return IntakeMoveResult{}, &IntakeError{Status: 400, Code: "intake_target_outside_roots",
			Msg: "这条记录的库内路径不在音乐目录内，已拒绝改路径"}
	}
	dst, fail = intakeMoveDst(e, root, dst)
	if fail != nil {
		return IntakeMoveResult{}, fail
	}
	lyric, _ := organize.SidecarsFor(e.Dst)
	// 改路径同样是「文件先搬、账本后写」，中间断了没人知道点了什么；先记意图。
	ticket := intentTicket(intent.KindIntakeMove, e.Dst, dst)
	out := organize.ExecuteItem(organize.Item{
		Src: e.Dst, Dst: dst, DstDir: filepath.Dir(dst), DstName: filepath.Base(dst),
		Lyric: lyric,
	}, organize.ExecOptions{DeleteSource: true, Root: root, Alive: aliveFn})
	if out.Status != organize.ExecPlaced {
		intentSettle(ticket, false, "未落位")
		if outcomeHasNoteCode(out, "manual_write_lease_expired") {
			return IntakeMoveResult{}, intakeLeaseExpiredError()
		}
		return IntakeMoveResult{OldDst: e.Dst, Dst: dst, Outcome: outcomeResponse(out)}, nil
	}
	return finishIntakeMove(led, id, e, dst, root, out, ticket)
}

// finishIntakeMove 处理「文件已经落到新路径」之后的一步：清理空目录、写账本、
// 给意图收尾。账本没写成或状态已变都要如实返回错误，让用户刷新核对。
func finishIntakeMove(led *intake.Ledger, id string, e intake.Entry, dst, root string, out organize.Outcome, ticket *intent.Entry) (IntakeMoveResult, *IntakeError) {
	sidecars := repathedSidecars(e.Sidecars, e.Dst, out.Sidecars)
	organize.PruneEmptyDirs(filepath.Dir(e.Dst), root)
	oldKept := intakeSourceStillExists(e.Dst)
	note, parts := intakeMoveNotes(e, out, dst)
	hit, serr := led.RepathedParts(id, dst, sidecars, note, parts)
	if serr != nil {
		intentSettle(ticket, false, "文件已移动，账本保存失败："+serr.Error())
		return IntakeMoveResult{OldDst: e.Dst, Dst: dst, OldKept: oldKept}, &IntakeError{Status: 500, Code: "intake_move_ledger_failed",
			Msg: "文件已移动，但入库账本保存失败：" + serr.Error() + "；请刷新列表后核对"}
	}
	if !hit {
		intentSettle(ticket, false, "文件已移动，但账本状态已变化")
		return IntakeMoveResult{OldDst: e.Dst, Dst: dst, OldKept: oldKept}, &IntakeError{Status: 409, Code: "intake_ledger_changed",
			Msg: "文件已移动到新路径，但账本状态已变化（可能被并发撤销或忽略）；请刷新列表核对"}
	}
	intentSettle(ticket, true, "")
	return IntakeMoveResult{OldDst: e.Dst, Dst: dst, Outcome: outcomeResponse(out), Sidecars: len(sidecars), Placed: true, NeedScan: true, OldKept: oldKept}, nil
}

// intakeSourceStillExists 判断改路径落位后旧位置是否仍留有文件。
// stat 除“不存在”外的错误也保守按仍存在处理，避免把可能残留的旧路径重新
// 扫成重复曲目；租约超时、删源失败、源文件被替换都会走到这里。
func intakeSourceStillExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil || !errors.Is(err, os.ErrNotExist)
}

func intakeMoveRoots() (string, *store.RootPolicy, *IntakeError) {
	cfg := store.LoadConfigSnapshot()
	root := ""
	if cfg != nil {
		root = strings.TrimSpace(cfg.Organize.Root)
	}
	if root == "" || !store.ValidMusicDir(root) {
		return "", nil, &IntakeError{Status: 400, Code: "intake_target_root_unset", Msg: "目标音乐库目录未设置，无法改路径"}
	}
	roots := intakeLibraryRoots(cfg)
	return root, cfg.RootPolicyForRoots(roots), nil
}

// intakeMoveDstStatError 区分目标已存在、父路径被普通文件占住和无法确认三种情况：
// ENOTDIR 要给出可操作提示，不能笼统报 500，也不能当目标不存在继续搬。
// Windows 上祖先被普通文件占住时 stat 返回 ErrNotExist，同样要向上查祖先确认。
func intakeMoveDstStatError(serr error, dst string) *IntakeError {
	if serr == nil {
		return &IntakeError{Status: 409, Code: "intake_target_exists", Msg: "新位置已经有同名文件，这里绝不覆盖；换个目录名再试"}
	}
	if errors.Is(serr, syscall.ENOTDIR) || (errors.Is(serr, os.ErrNotExist) && organize.PathBlockedByFile(dst)) {
		return &IntakeError{Status: 409, Code: "intake_target_parent_not_dir", Msg: "目标目录位置已有同名文件占住，无法在新位置建目录"}
	}
	if errors.Is(serr, os.ErrNotExist) {
		return nil
	}
	return &IntakeError{Status: 500, Code: "target_check_failed", Msg: "无法确认新位置是否为空：" + serr.Error()}
}

func intakeMoveDst(e intake.Entry, root, dst string) (string, *IntakeError) {
	dst = filepath.Clean(dst)
	if !pathWithin(root, dst) {
		return "", &IntakeError{Status: 400, Code: "intake_path_outside_root", Msg: "新路径必须落在「目标音乐库」目录里"}
	}
	if strings.EqualFold(dst, filepath.Clean(e.Dst)) {
		return "", &IntakeError{Status: 400, Code: "intake_path_unchanged", Msg: "新路径和当前位置相同"}
	}
	ext := strings.ToLower(filepath.Ext(dst))
	if !store.IsAudioExt(ext) {
		return "", &IntakeError{Status: 400, Code: "intake_path_not_audio", Msg: "新路径必须是支持的音频格式"}
	}
	if !strings.EqualFold(ext, filepath.Ext(e.Dst)) {
		return "", &IntakeError{Status: 400, Code: "intake_ext_mismatch", Msg: "扩展名必须和原文件一致"}
	}
	_, serr := os.Stat(dst)
	if fail := intakeMoveDstStatError(serr, dst); fail != nil {
		return "", fail
	}
	if fi, serr := os.Stat(e.Dst); serr != nil || fi.IsDir() {
		return "", &IntakeError{Status: 409, Code: "intake_source_file_missing", Msg: "库里已经找不到这个文件（可能被手动挪走或删掉），先扫描一次再回来改路径"}
	}
	return dst, nil
}

func intakeRevertNotes(src string, moved, kept, shared, leftover []string) (string, []intake.NotePart) {
	note := "已撤销，文件退回 " + filepath.Base(src)
	parts := []intake.NotePart{{Text: note, Code: "intake_undo_returned", Params: model.NoteParams{"name": filepath.Base(src)}}}
	if len(moved) > 0 {
		t := "随行文件退回 " + strconv.Itoa(len(moved)) + " 个"
		note += "；" + t
		parts = append(parts, intake.NotePart{Text: t, Code: "intake_undo_sidecars_moved", Params: model.NoteParams{"n": len(moved)}})
	}
	if len(kept) > 0 {
		t := "未能退回 " + strconv.Itoa(len(kept)) + " 个（源目录已有同名文件，例如源歌词还在，库内歌词未退回；或移动失败）"
		note += "；" + t
		parts = append(parts, intake.NotePart{Text: t, Code: "intake_undo_sidecars_kept", Params: model.NoteParams{"n": len(kept)}})
	}
	if len(leftover) > 0 {
		t := "已复制回原目录但库里源文件未能删除 " + strconv.Itoa(len(leftover)) + " 个（请手动清理）"
		note += "；" + t
		parts = append(parts, intake.NotePart{Text: t, Code: "intake_undo_sidecars_leftover", Params: model.NoteParams{"n": len(leftover)}})
	}
	if len(shared) > 0 {
		t := "专辑共用封面保留在库里 " + strconv.Itoa(len(shared)) + " 个"
		note += "；" + t
		parts = append(parts, intake.NotePart{Text: t, Code: "intake_undo_cover_shared", Params: model.NoteParams{"n": len(shared)}})
	}
	return note, parts
}

func sameCleanPath(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	return a != "" && b != "" && strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func intakeMoveNotes(e intake.Entry, out organize.Outcome, dst string) (string, []intake.NotePart) {
	moveNote := "路径已改：" + filepath.Base(dst)
	note := moveNote
	parts := append([]intake.NotePart{}, e.NoteParts...)
	if len(parts) == 0 && e.Note != "" {
		parts = append(parts, intake.NotePart{Text: e.Note})
	}
	if e.Note != "" {
		note = e.Note + "；" + moveNote
	}
	parts = append(parts, intake.NotePart{Text: moveNote, Code: "intake_note_repathed", Params: model.NoteParams{"name": filepath.Base(dst)}})
	if out.Note != "" {
		note += "；" + out.Note
	}
	for _, p := range out.Notes {
		parts = append(parts, intake.NotePart{Text: p.Text, Code: p.Code, Params: p.Params})
	}
	return note, parts
}

func (s *IntakeService) RepathedSidecars(old []string, oldDst string, placed []string) []string {
	return repathedSidecars(old, oldDst, placed)
}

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

// PathWithin 判断 p 是否落在 root 内（含 root 自身），保持字面路径语义、不解析软链。
// 交给 store.RelateLexical 统一处理 CIFS/Unicode 归一化挂载上的同目录别名。
func (s *IntakeService) PathWithin(root, p string) bool {
	return pathWithin(root, p)
}

func pathWithin(root, p string) bool {
	switch store.RelateLexical(p, root) {
	case store.PathInside, store.PathSame:
		return true
	}
	return false
}

func outcomeHasNoteCode(out organize.Outcome, code string) bool {
	for _, n := range out.Notes {
		if n.Code == code {
			return true
		}
	}
	return false
}

func (s *IntakeService) OutcomeResponse(out organize.Outcome) OutcomeReply {
	return outcomeResponse(out)
}

func outcomeResponse(out organize.Outcome) OutcomeReply {
	resp := OutcomeReply{Status: out.Status, Note: out.Note}
	switch len(out.Notes) {
	case 0:
	case 1:
		code := out.Notes[0].Code
		resp.NoteCode = &code
		resp.NoteParams = outcomeParamsJSON(out.Notes[0].Params)
	default:
		resp.NoteParts = make([]OutcomeNotePart, 0, len(out.Notes))
		for _, p := range out.Notes {
			resp.NoteParts = append(resp.NoteParts, OutcomeNotePart{
				NoteCode: p.Code, Text: p.Text, NoteParams: outcomeParamsJSON(p.Params),
			})
		}
	}
	return resp
}

func outcomeParamsJSON(params model.NoteParams) json.RawMessage {
	if len(params) == 0 {
		return nil
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil
	}
	return raw
}

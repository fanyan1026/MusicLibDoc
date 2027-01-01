package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestIntakePathHelpers(t *testing.T) {
	root := filepath.Join("vol", "music")
	if !New().Intake.PathWithin(root, filepath.Join(root, "a", "b.flac")) {
		t.Fatal("库内路径应通过")
	}
	if New().Intake.PathWithin(root, filepath.Join("vol", "other", "a.flac")) {
		t.Fatal("库外路径不应通过")
	}
	if !sameCleanPath(" /vol/a ", "/vol/a") {
		t.Fatal("等价路径应相同")
	}
	if sameCleanPath("", "/vol/a") {
		t.Fatal("空路径不应相同")
	}
	old := []string{"/old/a.lrc", "/old/cover.jpg"}
	got := New().Intake.RepathedSidecars(old, "/old/a.flac", []string{"/new/a.lrc"})
	if len(got) != 2 || got[0] != "/old/cover.jpg" || got[1] != "/new/a.lrc" {
		t.Fatalf("sidecar 重排不对：%v", got)
	}
}

func TestIntakeNotesAndOutcome(t *testing.T) {
	note, parts := intakeRevertNotes("/inbox/a.flac", []string{"lrc"}, []string{"cover"}, []string{"shared"}, nil)
	if note == "" || len(parts) != 4 {
		t.Fatalf("撤销备注不对：%q %v", note, parts)
	}
	// 已复制回原目录但库里源残留：单独出一段提示，不能并进「已有同名文件」。
	note, parts = intakeRevertNotes("/inbox/a.flac", []string{"lrc"}, nil, nil, []string{"lib/a.lrc"})
	if len(parts) != 3 || parts[2].Code != "intake_undo_sidecars_leftover" || note == "" {
		t.Fatalf("源残留备注不对：%q %v", note, parts)
	}
	e := intake.Entry{ID: "i1", Note: "旧备注", NoteParts: []intake.NotePart{{Text: "旧片段", Code: "old"}}}
	out := organize.Outcome{Status: organize.ExecPlaced, Note: "落位", Notes: []organize.NotePart{{Text: "细节", Code: "c"}}}
	note, parts = intakeMoveNotes(e, out, "/music/new.flac")
	if note == "" || len(parts) != 3 || parts[len(parts)-1].Code != "c" {
		t.Fatalf("移动备注不对：%q %v", note, parts)
	}
	resp := New().Intake.OutcomeResponse(out)
	if resp.Status != organize.ExecPlaced || resp.NoteCode == nil || *resp.NoteCode != "c" {
		t.Fatalf("outcome 响应不对：%+v", resp)
	}
	multi := New().Intake.OutcomeResponse(organize.Outcome{Status: organize.ExecPlaced,
		Notes: []organize.NotePart{{Text: "a", Code: "a"}, {Text: "b", Code: "b"}}})
	if len(multi.NoteParts) != 2 {
		t.Fatalf("多段备注应输出 note_parts：%+v", multi)
	}
}

func TestOutcomeReplyJSONContract(t *testing.T) {
	oneRaw, err := json.Marshal(New().Intake.OutcomeResponse(organize.Outcome{
		Status: "placed", Note: "完成",
		Notes: []organize.NotePart{{Text: "细节", Code: "", Params: map[string]any{"n": 1}}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	var one map[string]interface{}
	if err := json.Unmarshal(oneRaw, &one); err != nil {
		t.Fatal(err)
	}
	if code, ok := one["note_code"]; !ok || code != "" {
		t.Fatalf("单条说明应保留空 note_code 字段：%v", one)
	}
	params, _ := one["note_params"].(map[string]interface{})
	if params["n"] != float64(1) {
		t.Fatalf("单条说明参数协议变化：%v", one)
	}
	multiRaw, _ := json.Marshal(New().Intake.OutcomeResponse(organize.Outcome{
		Status: "placed", Note: "多段",
		Notes: []organize.NotePart{{Text: "a", Code: "a", Params: map[string]any{"n": 1}}, {Text: "b", Code: "b"}},
	}))
	var multi map[string]interface{}
	if err := json.Unmarshal(multiRaw, &multi); err != nil {
		t.Fatal(err)
	}
	if _, ok := multi["note_code"]; ok {
		t.Fatalf("多段说明不应带顶层 note_code：%v", multi)
	}
	parts, _ := multi["note_parts"].([]interface{})
	if len(parts) != 2 {
		t.Fatalf("多段说明应输出 note_parts：%v", multi)
	}
	second, _ := parts[1].(map[string]interface{})
	if _, ok := second["note_params"]; ok {
		t.Fatalf("无参数的备注段不应带 note_params：%v", second)
	}
}

func TestIntakeErrorDefaults(t *testing.T) {
	f := &IntakeError{Code: "x", Msg: "失败"}
	if f.Code != "x" || f.Msg != "失败" {
		t.Fatalf("IntakeError 字段不对：%#v", f)
	}
}

func TestIntakeRevertPartialIOErrorKeepsRetryGuidance(t *testing.T) {
	fail := intakeRevertPartialIOError(errors.New("read fail"))
	if fail.Status != 500 || fail.Code != "intake_revert_partial_io" {
		t.Fatalf("部分撤销 I/O 失败应保持 500 独立错误码：%#v", fail)
	}
	if !strings.Contains(fail.Msg, "未删除任何文件") || !strings.Contains(fail.Msg, "重试撤销") {
		t.Fatalf("提示应说明文件未删除且可重试：%q", fail.Msg)
	}
	// err 自身已说「撤销部分完成」，不能再补「撤销失败：」前缀，否则同一句话自相矛盾。
	if strings.Contains(fail.Msg, "撤销失败") {
		t.Fatalf("部分完成不应表述为撤销失败：%q", fail.Msg)
	}
	if fail.Params["detail"] != "read fail" || fail.Params["retryable"] != true {
		t.Fatalf("应保留原始细节和可重试标记：%#v", fail.Params)
	}
	// 分类入口保持区分：I/O 失败不冒充内容冲突，冲突仍带 conflict 标记。
	if got := revertIntakeError(errors.New("read fail")); got.Code != "intake_undo_failed" || got.Status != 500 {
		t.Fatalf("普通错误应保持原 500 映射：%#v", got)
	}
	conflict := revertIntakeError(fmt.Errorf("%w：内容不同", organize.ErrRevertConflict))
	if conflict.Status != 409 || conflict.Code != "intake_revert_partial" || conflict.Params["conflict"] != true {
		t.Fatalf("内容冲突分类不应改变：%#v", conflict)
	}
	if got := revertIntakeError(fmt.Errorf("wrap: %w", organize.ErrLeaseExpired)); got.Code != "manual_write_lease_expired" {
		t.Fatalf("租约失效仍应优先归类：%#v", got)
	}
}

// 改路径落位后若租约在提交后失效，音频已在新路径但旧文件仍在：结果必须标记
// OldKept，账本改为新路径，不能把它当完全干净的移动。
func TestMoveIntakeReportsOldSourceKeptWhenLeaseExpiresAfterCommit(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()
	root := filepath.Join(dir, "music")
	oldDir := filepath.Join(root, "旧专辑")
	newDir := filepath.Join(root, "新专辑")
	oldPath := filepath.Join(oldDir, "song.flac")
	newPath := filepath.Join(newDir, "song.flac")
	if err := os.MkdirAll(oldDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(newDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFLAC(t, oldPath)
	cfg := store.LoadConfig()
	cfg["music_dirs"] = []interface{}{root}
	org, ok := cfg["organize"].(map[string]any)
	if !ok {
		t.Fatalf("配置缺少 organize 段：%v", cfg["organize"])
	}
	org["root"] = root
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("保存测试配置失败：%v", err)
	}
	led, err := intake.Default()
	if err != nil {
		t.Fatal(err)
	}
	e, err := led.Add(intake.Entry{
		Source: "manual", Src: filepath.Join(dir, "inbox", "song.flac"), Dst: oldPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	// 提交前新路径不存在 -> 租约有效；提交后新路径出现 -> 模拟槽位被回收。
	alive := func() bool {
		_, err := os.Stat(newPath)
		return err != nil
	}
	res, fail := New().Intake.Move(IntakeMoveCommand{ID: e.ID, Dst: newPath, Alive: alive})
	if fail != nil {
		t.Fatalf("改路径落位后租约超时不应报失败：%+v", fail)
	}
	if !res.Placed || !res.OldKept {
		t.Fatalf("应返回已落位且旧文件仍在：%+v", res)
	}
	if res.Outcome.NoteCode == nil || *res.Outcome.NoteCode != "manual_write_lease_expired" {
		t.Fatalf("应带租约超时说明：%+v", res.Outcome)
	}
	if _, err := os.Stat(newPath); err != nil {
		t.Fatalf("新位置文件应已落位：%v", err)
	}
	if _, err := os.Stat(oldPath); err != nil {
		t.Fatalf("旧位置文件应仍保留：%v", err)
	}
	got, ok := led.FindByID(e.ID)
	if !ok || !strings.EqualFold(filepath.Clean(got.Dst), filepath.Clean(newPath)) {
		t.Fatalf("账本应指向新路径：ok=%v dst=%q", ok, got.Dst)
	}
}

// 账本保存失败或状态已变化时文件已经移动，失败结果仍要带回旧/新路径与
// OldKept，供 HTTP 层同步曲库索引，不能留下指向旧路径的失效曲目。
func TestMoveIntakeLedgerFailureStillReturnsMovedPaths(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()
	root := filepath.Join(dir, "music")
	oldDir := filepath.Join(root, "旧专辑")
	newDir := filepath.Join(root, "新专辑")
	oldPath := filepath.Join(oldDir, "song.flac")
	newPath := filepath.Join(newDir, "song.flac")
	if err := os.MkdirAll(oldDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(newDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFLAC(t, oldPath)
	cfg := store.LoadConfig()
	cfg["music_dirs"] = []interface{}{root}
	org, ok := cfg["organize"].(map[string]any)
	if !ok {
		t.Fatalf("配置缺少 organize 段：%v", cfg["organize"])
	}
	org["root"] = root
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("保存测试配置失败：%v", err)
	}
	led, err := intake.Default()
	if err != nil {
		t.Fatal(err)
	}
	e, err := led.Add(intake.Entry{
		Source: "manual", Src: filepath.Join(dir, "inbox", "song.flac"), Dst: oldPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	// 把账本文件换成同名目录，让移动落位后的 RepathedParts 写盘失败。
	blocker := filepath.Join(dir, "intake.json")
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(blocker, "held"), 0o755); err != nil {
		t.Fatal(err)
	}
	res, fail := New().Intake.Move(IntakeMoveCommand{ID: e.ID, Dst: newPath})
	if fail == nil || fail.Code != "intake_move_ledger_failed" {
		t.Fatalf("应返回账本保存失败：res=%+v fail=%+v", res, fail)
	}
	if res.OldDst != oldPath || res.Dst != newPath || res.OldKept {
		t.Fatalf("失败结果应带回已落位路径且旧文件已删除：%+v", res)
	}
	if _, err := os.Stat(newPath); err != nil {
		t.Fatalf("新位置文件应已落位：%v", err)
	}
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatalf("旧位置文件应已删除：%v", err)
	}
	if got, ok := led.FindByID(e.ID); !ok || got.Dst != oldPath {
		t.Fatalf("写盘失败后账本应回滚为旧路径：ok=%v dst=%q", ok, got.Dst)
	}
}

func TestIntakeCommandValidation(t *testing.T) {
	if _, fail := New().Intake.Revert(IntakeRevertCommand{ID: ""}); fail == nil || fail.Code != "intake_record_id_missing" {
		t.Fatalf("撤销缺 id 应失败：%#v", fail)
	}
	if fail := New().Intake.Forget(""); fail == nil || fail.Code != "intake_record_id_missing" {
		t.Fatalf("忽略缺 id 应失败：%#v", fail)
	}
	if fail := New().Intake.Mark(IntakeMarkCommand{ID: "x", Review: "bad"}); fail == nil || fail.Code != "intake_review_invalid" {
		t.Fatalf("非法 review 应失败：%#v", fail)
	}
	if _, fail := New().Intake.Move(IntakeMoveCommand{ID: "", Dst: ""}); fail == nil || fail.Code != "intake_move_fields_missing" {
		t.Fatalf("移动缺字段应失败：%#v", fail)
	}
}

func TestOrganizeHelpers(t *testing.T) {
	if New().Intake.TagTarget("") || New().Intake.TagTarget(".") {
		t.Fatal("空路径不应命中入库账本")
	}
	_ = New().Intake.TagTarget("/vol/music/a.flac")
}

// 改路径的目标检查要和整理阶段一样区分 ENOTDIR：父路径被普通文件占住是
// 409 可操作冲突，不是无法确认目标的 500。
func TestIntakeMoveDstStatError(t *testing.T) {
	if fail := intakeMoveDstStatError(os.ErrNotExist, filepath.Join(t.TempDir(), "x.flac")); fail != nil {
		t.Fatalf("目标不存在不应报错：%+v", fail)
	}
	cases := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"exists", nil, 409, "intake_target_exists"},
		{"parent not dir", &os.PathError{Op: "stat", Path: "x", Err: syscall.ENOTDIR}, 409, "intake_target_parent_not_dir"},
		{"permission", &os.PathError{Op: "stat", Path: "x", Err: os.ErrPermission}, 500, "target_check_failed"},
	}
	for _, c := range cases {
		fail := intakeMoveDstStatError(c.err, "x")
		if fail == nil || fail.Status != c.status || fail.Code != c.code {
			t.Errorf("%s: got %+v，应为 %d %s", c.name, fail, c.status, c.code)
		}
	}
}

// Windows 上祖先被普通文件占住时 os.Stat 只报 ErrNotExist（不报 ENOTDIR），
// 改路径和整理规划都要靠向上查祖先识别出来，不能当成目标不存在。
func TestAncestorBlockedByFileReportedAsParentNotDir(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "block")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(blocker, "sub", "a.flac")
	_, err := os.Stat(dst)
	if err == nil {
		t.Fatal("文件下子路径不应能 stat 成功")
	}
	if fail := intakeMoveDstStatError(err, dst); fail == nil || fail.Status != 409 || fail.Code != "intake_target_parent_not_dir" {
		t.Fatalf("父路径被文件占住应报 409 parent_not_dir，实际 %+v", fail)
	}
	if !organize.PathBlockedByFile(dst) {
		t.Fatal("PathBlockedByFile 应识别祖先被普通文件占住")
	}
}

// 覆盖入库结果不明后，新待核对记录已作废旧账本记录；撤销旧记录必须被拒绝，
// 不能把目标位置可能已经覆盖进去的新文件搬走。
func TestRevertIntakeRejectsSupersededOldRecordAfterUnresolvedOverwrite(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()
	oldSrc := filepath.Join(dir, "inbox", "old.flac")
	newSrc := filepath.Join(dir, "inbox", "new.flac")
	dst := filepath.Join(dir, "music", "album", "song.flac")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(oldSrc), 0o755); err != nil {
		t.Fatal(err)
	}
	const newContent = "new-file-content"
	if err := os.WriteFile(dst, []byte(newContent), 0o644); err != nil {
		t.Fatal(err)
	}
	led, err := intake.Default()
	if err != nil {
		t.Fatal(err)
	}
	old, err := led.Add(intake.Entry{
		Source: intake.SourceInbox, Src: oldSrc, Dst: dst,
		Size: int64(len(newContent)), Status: intake.StatusPlaced,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := led.RecordUnresolved(intake.Entry{
		Source: intake.SourceInbox, Src: newSrc, Dst: dst, Size: int64(len(newContent)),
	}, true); err != nil {
		t.Fatal(err)
	}
	if _, fail := New().Intake.Revert(IntakeRevertCommand{ID: old.ID}); fail == nil || fail.Code != "intake_record_handled" {
		t.Fatalf("旧记录已作废，撤销应被拒绝：%+v", fail)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != newContent {
		t.Fatalf("新文件不应被搬走：%q err=%v", got, err)
	}
	if _, err := os.Stat(oldSrc); !os.IsNotExist(err) {
		t.Fatalf("旧源路径不应出现文件：%v", err)
	}
}

// 撤销入库后文件应保留原 mtime，账本时间推进到撤销时刻，
// 自动入库才不会把退回的文件当成新文件下一轮又搬走。
func TestRevertIntakeKeepsMtimeAndAdvancesLedgerAt(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()
	root := filepath.Join(dir, "music")
	inbox := filepath.Join(dir, "inbox")
	album := filepath.Join(root, "album")
	src := filepath.Join(inbox, "song.flac")
	dst := filepath.Join(album, "song.flac")
	if err := os.MkdirAll(album, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFLAC(t, dst)
	fi, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Unix(1_600_000_000, 0)
	if err := os.Chtimes(dst, old, old); err != nil {
		t.Fatal(err)
	}
	cfg := store.LoadConfig()
	cfg["music_dirs"] = []interface{}{root}
	org, ok := cfg["organize"].(map[string]any)
	if !ok {
		t.Fatalf("配置缺少 organize 段：%v", cfg["organize"])
	}
	org["root"] = root
	org["inbox"] = inbox
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("保存测试配置失败：%v", err)
	}
	led, err := intake.Default()
	if err != nil {
		t.Fatal(err)
	}
	contentHash, hashErr := intake.HashFile(dst)
	if hashErr != nil {
		t.Fatal(hashErr)
	}
	e, err := led.Add(intake.Entry{Source: intake.SourceInbox, Src: src, Dst: dst, Size: fi.Size(), Hash: contentHash, DstHash: contentHash})
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now().Unix()
	if _, fail := New().Intake.Revert(IntakeRevertCommand{ID: e.ID}); fail != nil {
		t.Fatalf("撤销入库失败：%+v", fail)
	}
	got, ok := led.FindByID(e.ID)
	if !ok || got.Status != intake.StatusReverted {
		t.Fatalf("撤销后账本状态不对：%+v", got)
	}
	if got.At < before {
		t.Fatalf("账本时间应推进到撤销时刻：at=%d before=%d", got.At, before)
	}
	st, err := os.Stat(src)
	if err != nil {
		t.Fatalf("撤销后源文件不存在：%v", err)
	}
	if st.ModTime().Unix() != old.Unix() {
		t.Fatalf("撤销后退回文件应保留原 mtime：got=%d want=%d", st.ModTime().Unix(), old.Unix())
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("撤销后库内目标应已移除：%v", err)
	}
}

// 旧账本（无 size/mtime）首次撤销返回可确认的 revert_needs_confirm；
// 用户 confirm 后允许搬回，但备注要能说明随行文件未退回等情况。
func TestRevertIntakeLegacyNeedsConfirmThenSucceeds(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()
	root := filepath.Join(dir, "music")
	inbox := filepath.Join(dir, "inbox")
	src := filepath.Join(inbox, "song.flac")
	dst := filepath.Join(root, "album", "song.flac")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFLAC(t, dst)
	cfg := store.LoadConfig()
	cfg["music_dirs"] = []interface{}{root}
	org, ok := cfg["organize"].(map[string]any)
	if !ok {
		t.Fatalf("配置缺少 organize 段：%v", cfg["organize"])
	}
	org["root"] = root
	org["inbox"] = inbox
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("保存测试配置失败：%v", err)
	}
	led, err := intake.Default()
	if err != nil {
		t.Fatal(err)
	}
	e, err := led.Add(intake.Entry{Source: intake.SourceInbox, Src: src, Dst: dst})
	if err != nil {
		t.Fatal(err)
	}
	if _, fail := New().Intake.Revert(IntakeRevertCommand{ID: e.ID}); fail == nil || fail.Status != 409 || fail.Code != "revert_needs_confirm" ||
		fail.Params["confirmable"] != true {
		t.Fatalf("旧账本首次撤销应返回可确认的 409，实际 %+v", fail)
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatalf("首次撤销被拒后文件不应移动：%v", err)
	}
	if _, fail := New().Intake.Revert(IntakeRevertCommand{ID: e.ID, ConfirmLegacy: true}); fail != nil {
		t.Fatalf("旧账本确认后撤销应成功：%+v", fail)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("确认撤销后文件应退回源目录：%v", err)
	}
}

// 入库后在应用内改标签/内嵌封面，账本目标指纹应随写盘更新，
// 不能把正常改过的歌误判成“已被替换”而卡在 409 无法撤销。
func TestRevertIntakeAfterTagEditRefreshesDestinationStamp(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()
	root := filepath.Join(dir, "music")
	inbox := filepath.Join(dir, "inbox")
	src := filepath.Join(inbox, "song.flac")
	dst := filepath.Join(root, "album", "song.flac")
	writeTestFLAC(t, dst)
	oldfi, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	cfg := store.LoadConfig()
	cfg["music_dirs"] = []interface{}{root}
	org, ok := cfg["organize"].(map[string]any)
	if !ok {
		t.Fatalf("配置缺少 organize 段：%v", cfg["organize"])
	}
	org["root"] = root
	org["inbox"] = inbox
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("保存测试配置失败：%v", err)
	}
	led, err := intake.Default()
	if err != nil {
		t.Fatal(err)
	}
	e, err := led.Add(intake.Entry{
		Source: intake.SourceInbox, Src: src, Dst: dst,
		Size: oldfi.Size(), MTime: oldfi.ModTime().UnixNano(),
		DstSize: oldfi.Size(), DstMTime: oldfi.ModTime().UnixNano(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if fail := tagWriteTags(dst, map[string]string{"title": "改后的标题"}, nil); fail != nil {
		t.Fatalf("写入标签失败：%+v", fail)
	}
	after, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := led.FindByID(e.ID)
	if !ok || got.DstSize != after.Size() || got.DstMTime != after.ModTime().UnixNano() {
		t.Fatalf("改标签后账本目标指纹未刷新：entry=%+v stat=%d/%d", got, after.Size(), after.ModTime().UnixNano())
	}
	if _, fail := New().Intake.Revert(IntakeRevertCommand{ID: e.ID}); fail != nil {
		t.Fatalf("改标签后撤销不应要求额外确认：%+v", fail)
	}
	if st, err := os.Stat(src); err != nil || st.Size() != after.Size() {
		t.Fatalf("撤销后退回文件应保持改标签后的内容大小：err=%v st=%v", err, st)
	}
}

package httpapi

// 单张专辑整理：把一个专辑目录按模板搬到位，并返回逐曲目的处理结果。

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// organizeOne 是一次手动入库的入参与校验结果。
type organizeOne struct {
	src, dst string
	root     string
	cfg      core.Obj
	org      core.Obj
	fi       os.FileInfo
	lyric    string
	cover    string

	deleteSource, overwrite bool

	integrityWarning  string
	integrityWarnCode string
	integrityWarnArgs core.Obj
}

// ledgerWarn 是账本写入失败的告警内容。
type ledgerWarn struct {
	note, code string
	args       core.Obj
}

// handleOrganizeOne 手动入库：人确认过的单条落位。
//
// 和自动整理的区别只有两点，其余校验完全共用：
//   - 目标路径由人给（预览算出来的，或者人改过的），不信规划；
//   - 允许显式覆盖已存在的同名文件（自动流程永远不给这个开关）。
//
// 目标在库内、扩展名不变、源存在且可读这些硬约束仍然由服务端再审一遍，
// 前端改路径不能绕过。
func (s *Server) handleOrganizeOne(w http.ResponseWriter, r *http.Request) {
	if !RequireWrite(w, r) {
		return
	}
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	a := &organizeOne{src: strings.TrimSpace(core.Str(body["src"]))}
	a.dst = strings.TrimSpace(core.Str(body["dst"]))
	if a.src == "" || a.dst == "" {
		WriteErrC(w, 400, "organize_src_dst_missing", "缺少源文件或目标路径", nil)
		return
	}
	if !a.checkTarget(w) || !a.checkSource(w) || !a.checkRoots(w) {
		return
	}
	a.readSwitches(body)
	out := a.place()
	resp := outcomeResponse(out)
	resp["dst"] = a.dst
	resp["sidecars"] = len(out.Sidecars)
	if out.Status == organize.ExecPlaced {
		ld := a.recordLedger(out)
		resp["ledger_warning"] = ld.note
		resp["ledger_warning_code"] = ld.code
		if len(ld.args) > 0 {
			resp["ledger_warning_params"] = ld.args
		}
		resp["integrity_warning"] = a.integrityWarning
		resp["integrity_warning_code"] = a.integrityWarnCode
		if len(a.integrityWarnArgs) > 0 {
			resp["integrity_warning_params"] = a.integrityWarnArgs
		}
		// 实时监控管不到远程挂载、也可能被用户关掉：入库成功后登记该目录，
		// 由常驻循环补一次增量扫描，避免接口回“成功”而曲库里看不到新歌。
		jobs.RequestRescan(filepath.Dir(a.dst))
	}
	WriteJSON(w, 200, resp)
}

// checkTarget 校验目标音乐库目录与目标路径边界。
func (a *organizeOne) checkTarget(w http.ResponseWriter) bool {
	a.cfg = store.LoadConfig()
	a.org, _ = a.cfg["organize"].(core.Obj)
	a.root = strings.TrimSpace(core.Str(a.org["root"]))
	if a.root == "" || !store.ValidMusicDir(a.root) {
		WriteErrC(w, 400, "organize_target_root_unset", "目标音乐库目录未设置，无法入库", nil)
		return false
	}
	a.dst = filepath.Clean(a.dst)
	if !pathWithin(a.root, a.dst) {
		WriteErrC(w, 400, "organize_target_outside_root", "目标路径必须落在「目标音乐库」目录里", nil)
		return false
	}
	return true
}

// checkSource 校验源文件存在、是音频、扩展名一致，且不与目标指向同一份数据。
func (a *organizeOne) checkSource(w http.ResponseWriter) bool {
	fi, err := os.Stat(a.src)
	if err != nil {
		WriteErrC(w, 400, "source_file_missing", "源文件不存在："+err.Error(), core.Obj{"path": a.src})
		return false
	}
	if fi.IsDir() {
		WriteErrC(w, 400, "organize_source_is_dir", "源路径是目录", nil)
		return false
	}
	a.fi = fi
	ext := strings.ToLower(filepath.Ext(a.src))
	if !store.IsAudioExt(ext) {
		WriteErrC(w, 400, "organize_source_not_audio", "源文件不是支持的音频格式", nil)
		return false
	}
	if !strings.EqualFold(filepath.Ext(a.dst), ext) {
		WriteErrC(w, 400, "organize_target_ext_mismatch", "目标文件扩展名必须和源文件一致", nil)
		return false
	}
	if a.dst == filepath.Clean(a.src) {
		WriteErrC(w, 400, "organize_same_path", "目标路径和源路径相同", nil)
		return false
	}
	if dfi, statErr := os.Stat(a.dst); statErr == nil {
		if dfi.IsDir() {
			WriteErrC(w, 400, "organize_target_is_dir", "目标路径是一个目录", nil)
			return false
		}
		// 路径字符串不同不代表是两个文件：软链/硬链可以指向同一份数据。
		// 覆盖+删源时 os.Remove(src) 会把刚落位的目标删掉，这里直接拒绝。
		if os.SameFile(fi, dfi) {
			WriteErrC(w, 400, "organize_same_file", "源文件与目标路径指向同一个文件（软链/硬链），不能互相覆盖", nil)
			return false
		}
	}
	return true
}

// checkRoots 校验源路径边界并做完整性校验（手动入库允许降级为警告）。
func (a *organizeOne) checkRoots(w http.ResponseWriter) bool {
	// 源路径边界：只允许「待整理目录 / 音乐目录」里的文件入库。
	// 否则已认证调用者可以让进程把库外任意可读音频复制进来，再删掉原文件
	// 及其同名歌词——这是删除白名单外文件的能力，必须挡住。
	if !IntakeSourceAllowed(a.cfg, a.root, a.src) {
		WriteErrC(w, 400, "organize_source_outside_roots", "源文件必须位于待整理目录或音乐目录内", nil)
		return false
	}
	// 手动/整张入库和自动入库共用同一套完整性校验；设置开启但机器上找不到
	// ffmpeg 时，手动操作只降级为警告（人已经明确确认过入库），自动入库仍严格暂停。
	ok, issue, warning := jobs.CheckIntegrityForIngestDetail(a.org, a.src)
	if !ok {
		msg := issue.Text
		if msg == "" {
			msg = "文件未通过完整性校验"
		}
		WriteErrC(w, 400, issue.API, msg, issue.Payload())
		return false
	}
	if warning != nil {
		a.integrityWarning = warning.Text
		a.integrityWarnCode = warning.Code
		a.integrityWarnArgs = warning.Params
	}
	return true
}

// readSwitches 读取删除源/允许覆盖两个开关，并取出随行文件。
// 未显式传 delete_source 时沿用已保存设置，不能擅自删源文件。
func (a *organizeOne) readSwitches(body core.Obj) {
	a.deleteSource = storedOrganizeDeleteSource()
	if v, ok := body["delete_source"].(bool); ok {
		a.deleteSource = v
	}
	a.overwrite, _ = body["overwrite"].(bool)
	// 随行文件（同名 .lrc、专辑封面）跟着一起入库：手动入库也享受，不另外要开关。
	a.lyric, a.cover = organize.SidecarsFor(a.src)
}

// place 按给定目标路径落位。
func (a *organizeOne) place() organize.Outcome {
	return organize.ExecuteItem(organize.Item{
		Src: a.src, Dst: a.dst, DstDir: filepath.Dir(a.dst), DstName: filepath.Base(a.dst),
		Lyric: a.lyric, Cover: a.cover,
	}, organize.ExecOptions{DeleteSource: a.deleteSource, Root: a.root, Overwrite: a.overwrite})
}

// recordLedger 写进入库账本；覆盖入库时作废旧记录，避免撤销搬错文件。
func (a *organizeOne) recordLedger(out organize.Outcome) ledgerWarn {
	var lw ledgerWarn
	led, err := intake.Default()
	if err != nil {
		lw.note = "入库账本不可用（撤销记录可能丢失）：" + err.Error()
		lw.code = "intake_ledger_unavailable"
		lw.args = core.Obj{"detail": err.Error()}
		return lw
	}
	newEntry, aerr := led.Add(intake.Entry{
		Source: intake.SourceInbox, Src: a.src, Dst: a.dst, Size: a.fi.Size(),
		Status: intake.StatusPlaced, Note: "手动入库",
		NoteParts: []intake.NotePart{{Text: "手动入库", Code: "intake_note_manual"}},
		// 手动/整张入库也必须有任务号：否则不进「最近入库」待确认队列，
		// 用户点完整张入库就找不到撤销入口。
		JobID:    "manual",
		Sidecars: out.Sidecars,
	})
	if aerr != nil {
		lw.note = "入库账本保存失败（撤销记录可能丢失）：" + aerr.Error()
		lw.code = "intake_ledger_save_failed"
		lw.args = core.Obj{"detail": aerr.Error()}
		return lw
	}
	if a.overwrite {
		a.voidOldDst(led, newEntry.ID, &lw)
	}
	return lw
}

// voidOldDst 覆盖入库后作废仍指着同一目标路径的旧记录。
func (a *organizeOne) voidOldDst(led *intake.Ledger, newID string, lw *ledgerWarn) {
	// 新记录插在账本最前，不能只查 FindByDst 的第一条：那一条恰好是新记录，
	// 会让旧记录留成 placed，撤销时把当前文件搬回旧歌的待整理目录。
	// 这里遍历全部记录，把所有同目标、仍活动的旧记录一并作废。
	for _, old := range led.List(0, "", "") {
		if old.ID == newID || filepath.Clean(old.Dst) != filepath.Clean(a.dst) {
			continue
		}
		if old.Status != intake.StatusPlaced && old.Status != intake.StatusScanned {
			continue
		}
		msg := "目标路径被手动入库覆盖，原记录作废（避免撤销搬错文件）"
		if _, uerr := led.UpdateCheckedParts(old.ID, intake.StatusReverted, msg,
			[]intake.NotePart{{Text: msg, Code: "intake_note_void_overwritten"}}); uerr != nil {
			lw.note = "旧记录作废失败：" + uerr.Error()
			lw.code = "intake_ledger_void_failed"
			lw.args = core.Obj{"detail": uerr.Error()}
			return
		}
	}
}

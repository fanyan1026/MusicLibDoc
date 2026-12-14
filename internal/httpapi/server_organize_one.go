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

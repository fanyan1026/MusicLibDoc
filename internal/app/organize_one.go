package app

// 手动入库命令：单人确认过的源文件落到指定目标路径，并写进入库账本。
// 校验、落位、账本与旧记录作废都在这里；HTTP 只解析参数和映射响应。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// OrganizeOneConfig 是手动入库需要的目录配置。
type OrganizeOneConfig struct {
	Root      string
	Inbox     string
	MusicDirs []string
}

// IntakeSourceAllowed 判断手动入库的源路径是否在允许范围内：
// 待整理目录、目标音乐库、以及配置的所有音乐目录。
func IntakeSourceAllowed(cfg OrganizeOneConfig, src string) bool {
	allowed := append([]string{}, cfg.MusicDirs...)
	if root := strings.TrimSpace(cfg.Root); root != "" {
		allowed = append(allowed, root)
	}
	if inbox := strings.TrimSpace(cfg.Inbox); inbox != "" {
		allowed = append(allowed, inbox)
	}
	return store.SafeInside(src, allowed)
}

// IngestIntegrityWarning 是完整性校验的降级提示。
type IngestIntegrityWarning struct {
	Text   string
	Code   string
	Params intake.IntegrityParams
}

// IngestIntegrityResult 是调用方注入的完整性校验结果，避免 app 反向依赖 jobs。
type IngestIntegrityResult struct {
	OK      bool
	Code    string
	Msg     string
	Params  intake.IntegrityPayload
	Warning *IngestIntegrityWarning
}

// OrganizeOneCommand 是一次手动入库的全部输入。
type OrganizeOneCommand struct {
	Src, Dst       string
	DeleteSource   bool
	Overwrite      bool
	Config         OrganizeOneConfig
	CheckIntegrity func(src string) IngestIntegrityResult
	RequestRescan  func(dir string)
}

// OrganizeOneResult 是成功落位后的账本/完整性告警。
type OrganizeOneResult struct {
	Outcome              organize.Outcome
	Dst                  string
	LedgerWarning        string
	LedgerWarningCode    string
	LedgerWarningParams  intake.IntegrityParams
	IntegrityWarning     string
	IntegrityWarningCode string
	IntegrityWarnParams  intake.IntegrityParams
}

// OrganizeOneFail 是可直接映射成 HTTP 错误的校验失败；Params 是错误体附加的
// 显式 JSON（不同失败码对应不同字段集合，例如 path 或完整性明细）。
type OrganizeOneFail struct {
	Status int
	Code   string
	Msg    string
	Params json.RawMessage
}

// ApplyOrganizeOne 执行一次手动入库；校验失败时不会碰文件。
func ApplyOrganizeOne(cmd OrganizeOneCommand) (*OrganizeOneResult, *OrganizeOneFail) {
	src := strings.TrimSpace(cmd.Src)
	dst := strings.TrimSpace(cmd.Dst)
	if src == "" || dst == "" {
		return nil, &OrganizeOneFail{Status: 400, Code: "organize_src_dst_missing", Msg: "缺少源文件或目标路径"}
	}
	root := strings.TrimSpace(cmd.Config.Root)
	if root == "" || !store.ValidMusicDir(root) {
		return nil, &OrganizeOneFail{Status: 400, Code: "organize_target_root_unset", Msg: "目标音乐库目录未设置，无法入库"}
	}
	dst = filepath.Clean(dst)
	if !PathWithin(root, dst) {
		return nil, &OrganizeOneFail{Status: 400, Code: "organize_target_outside_root", Msg: "目标路径必须落在「目标音乐库」目录里"}
	}
	fi, fail := checkOrganizeOneSource(src, dst)
	if fail != nil {
		return nil, fail
	}
	if !IntakeSourceAllowed(cmd.Config, src) {
		return nil, &OrganizeOneFail{Status: 400, Code: "organize_source_outside_roots",
			Msg: "源文件必须位于待整理目录或音乐目录内"}
	}
	res := &OrganizeOneResult{Dst: dst}
	if cmd.CheckIntegrity != nil {
		check := cmd.CheckIntegrity(src)
		if !check.OK {
			msg := check.Msg
			if msg == "" {
				msg = "文件未通过完整性校验"
			}
			return nil, &OrganizeOneFail{Status: 400, Code: check.Code, Msg: msg, Params: marshalParams(check.Params)}
		}
		if check.Warning != nil {
			res.IntegrityWarning = check.Warning.Text
			res.IntegrityWarningCode = check.Warning.Code
			res.IntegrityWarnParams = check.Warning.Params
		}
	}
	lyric, cover := organize.SidecarsFor(src)
	res.Outcome = organize.ExecuteItem(organize.Item{
		Src: src, Dst: dst, DstDir: filepath.Dir(dst), DstName: filepath.Base(dst),
		Lyric: lyric, Cover: cover,
	}, organize.ExecOptions{DeleteSource: cmd.DeleteSource, Root: root, Overwrite: cmd.Overwrite})
	if res.Outcome.Status == organize.ExecPlaced {
		res.LedgerWarning, res.LedgerWarningCode, res.LedgerWarningParams = recordOrganizeOneLedger(cmd, src, dst, fi.Size(), res.Outcome)
		if cmd.RequestRescan != nil {
			cmd.RequestRescan(filepath.Dir(dst))
		}
	}
	return res, nil
}

// marshalParams 把可选错误参数编码成 JSON；空值/空结构体返回 nil 以便上层省略字段。
func marshalParams(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil || len(raw) == 0 || string(raw) == "{}" || string(raw) == "null" {
		return nil
	}
	return raw
}

// checkOrganizeOneSource 校验源文件、扩展名、同文件与目标类型。
func checkOrganizeOneSource(src, dst string) (os.FileInfo, *OrganizeOneFail) {
	fi, err := os.Stat(src)
	if err != nil {
		return nil, &OrganizeOneFail{Status: 400, Code: "source_file_missing",
			Msg: "源文件不存在：" + err.Error(), Params: marshalParams(map[string]string{"path": src})}
	}
	if fi.IsDir() {
		return nil, &OrganizeOneFail{Status: 400, Code: "organize_source_is_dir", Msg: "源路径是目录"}
	}
	ext := strings.ToLower(filepath.Ext(src))
	if !store.IsAudioExt(ext) {
		return nil, &OrganizeOneFail{Status: 400, Code: "organize_source_not_audio", Msg: "源文件不是支持的音频格式"}
	}
	if !strings.EqualFold(filepath.Ext(dst), ext) {
		return nil, &OrganizeOneFail{Status: 400, Code: "organize_target_ext_mismatch", Msg: "目标文件扩展名必须和源文件一致"}
	}
	if dst == filepath.Clean(src) {
		return nil, &OrganizeOneFail{Status: 400, Code: "organize_same_path", Msg: "目标路径和源路径相同"}
	}
	if dfi, statErr := os.Stat(dst); statErr == nil {
		if dfi.IsDir() {
			return nil, &OrganizeOneFail{Status: 400, Code: "organize_target_is_dir", Msg: "目标路径是一个目录"}
		}
		if os.SameFile(fi, dfi) {
			return nil, &OrganizeOneFail{Status: 400, Code: "organize_same_file",
				Msg: "源文件与目标路径指向同一个文件（软链/硬链），不能互相覆盖"}
		}
	}
	return fi, nil
}

// recordOrganizeOneLedger 写进入库账本；覆盖入库时作废旧记录。
func recordOrganizeOneLedger(cmd OrganizeOneCommand, src, dst string, size int64, out organize.Outcome) (string, string, intake.IntegrityParams) {
	led, err := intake.Default()
	if err != nil {
		return "入库账本不可用（撤销记录可能丢失）：" + err.Error(), "intake_ledger_unavailable",
			intake.IntegrityParams{Detail: err.Error()}
	}
	newEntry, aerr := led.Add(intake.Entry{
		Source: intake.SourceInbox, Src: src, Dst: dst, Size: size,
		Status: intake.StatusPlaced, Note: "手动入库",
		NoteParts: []intake.NotePart{{Text: "手动入库", Code: "intake_note_manual"}},
		JobID:     "manual", Sidecars: out.Sidecars,
	})
	if aerr != nil {
		return "入库账本保存失败（撤销记录可能丢失）：" + aerr.Error(), "intake_ledger_save_failed",
			intake.IntegrityParams{Detail: aerr.Error()}
	}
	if !cmd.Overwrite {
		return "", "", intake.IntegrityParams{}
	}
	return voidOrganizeOneOldDst(led, dst, newEntry.ID)
}

// voidOrganizeOneOldDst 覆盖入库后作废仍指着同一目标路径的旧记录。
func voidOrganizeOneOldDst(led *intake.Ledger, dst, newID string) (string, string, intake.IntegrityParams) {
	for _, old := range led.List(0, "", "") {
		if old.ID == newID || filepath.Clean(old.Dst) != filepath.Clean(dst) {
			continue
		}
		if old.Status != intake.StatusPlaced && old.Status != intake.StatusScanned {
			continue
		}
		msg := "目标路径被手动入库覆盖，原记录作废（避免撤销搬错文件）"
		if _, uerr := led.UpdateCheckedParts(old.ID, intake.StatusReverted, msg,
			[]intake.NotePart{{Text: msg, Code: "intake_note_void_overwritten"}}); uerr != nil {
			return "旧记录作废失败：" + uerr.Error(), "intake_ledger_void_failed", intake.IntegrityParams{Detail: uerr.Error()}
		}
	}
	return "", "", intake.IntegrityParams{}
}

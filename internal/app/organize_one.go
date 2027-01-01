package app

// 手动入库命令：单人确认过的源文件落到指定目标路径，并写进入库账本。
// 校验、落位、账本与旧记录作废都在这里；HTTP 只解析参数和映射响应。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/intent"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// organizeOneExecute 保留为可替换入口，测试可注入结果不明等执行结果。
var organizeOneExecute = organize.ExecuteItem

// OrganizeOneConfig 是手动入库需要的目录配置。
type OrganizeOneConfig struct {
	Root      string
	Inbox     string
	MusicDirs []string
}

// SourceAllowed 判断手动入库的源路径是否在允许范围内：
// 待整理目录、目标音乐库、以及配置的所有音乐目录。
// 与试听/标签等入口统一走 loose：库内专辑目录软链到另一卷时源文件仍允许，
// 但末级文件软链会被 RootPolicy 拒绝，避免沿软链读写库外文件。
func (s *OrganizeService) SourceAllowed(cfg OrganizeOneConfig, src string) bool {
	return intakeSourceAllowed(cfg, src)
}

func intakeSourceAllowed(cfg OrganizeOneConfig, src string) bool {
	allowed := append([]string{}, cfg.MusicDirs...)
	if root := strings.TrimSpace(cfg.Root); root != "" {
		allowed = append(allowed, root)
	}
	if inbox := strings.TrimSpace(cfg.Inbox); inbox != "" {
		allowed = append(allowed, inbox)
	}
	return store.NewRootPolicy(allowed).CheckLoose(src).Allow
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
	Alive          func() bool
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

func organizeOneLeaseFail() *OrganizeOneFail {
	return &OrganizeOneFail{Status: 409, Code: "manual_write_lease_expired", Msg: core.ManualWriteLeaseMsg}
}

// ApplyOne 执行一次手动入库；校验失败时不会碰文件。
func (s *OrganizeService) ApplyOne(cmd OrganizeOneCommand) (*OrganizeOneResult, *OrganizeOneFail) {
	return applyOrganizeOne(cmd)
}

func applyOrganizeOne(cmd OrganizeOneCommand) (*OrganizeOneResult, *OrganizeOneFail) {
	if cmd.Alive != nil && !cmd.Alive() {
		return nil, organizeOneLeaseFail()
	}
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
	if !pathWithin(root, dst) {
		return nil, &OrganizeOneFail{Status: 400, Code: "organize_target_outside_root", Msg: "目标路径必须落在「目标音乐库」目录里"}
	}
	fi, fail := checkOrganizeOneSource(src, dst)
	if fail != nil {
		return nil, fail
	}
	if !intakeSourceAllowed(cmd.Config, src) {
		return nil, &OrganizeOneFail{Status: 400, Code: "organize_source_outside_roots",
			Msg: "源文件必须位于待整理目录或音乐目录内"}
	}
	res := &OrganizeOneResult{Dst: dst}
	if fail := applyOrganizeOneIntegrity(cmd, src, res); fail != nil {
		return nil, fail
	}
	lyric, cover := organize.SidecarsFor(src)
	// 动文件之前记一条意图：文件、账本、索引三处写入之间没有事务，中断后这条
	// 日志就是“当时要做哪一次落位”的唯一线索。只记录，不自动补写。
	ticket := intentTicket(intent.KindOrganize, src, dst)
	res.Outcome = organizeOneExecute(organize.Item{
		Src: src, Dst: dst, DstDir: filepath.Dir(dst), DstName: filepath.Base(dst),
		Lyric: lyric, Cover: cover,
	}, organize.ExecOptions{DeleteSource: cmd.DeleteSource, Root: root, Overwrite: cmd.Overwrite, Alive: cmd.Alive, ComputeHash: true})
	if outcomeHasNoteCode(res.Outcome, "manual_write_lease_expired") {
		intentSettle(ticket, false, "手动写入租约失效，未落位")
		return nil, organizeOneLeaseFail()
	}
	settleOrganizeOne(cmd, res, ticket, src, dst, fi)
	return res, nil
}

// settleOrganizeOne 处理执行之后的两件事：落位成功就写账本并请求补扫，其余情况
// 只给意图收尾——失败的响应会把原因直接带给用户，日志里留一条说明卡在哪一步。
func settleOrganizeOne(cmd OrganizeOneCommand, res *OrganizeOneResult, ticket *intent.Entry, src, dst string, fi os.FileInfo) {
	switch res.Outcome.Status {
	case organize.ExecPlaced:
		res.LedgerWarning, res.LedgerWarningCode, res.LedgerWarningParams = recordOrganizeOneLedger(cmd, src, dst, fi.Size(), fi.ModTime().UnixNano(), res.Outcome)
		if res.LedgerWarning != "" {
			intentSettle(ticket, false, res.LedgerWarningCode+": "+res.LedgerWarning)
		} else {
			intentSettle(ticket, true, "")
		}
		if cmd.RequestRescan != nil {
			cmd.RequestRescan(filepath.Dir(dst))
		}
	case organize.ExecUnknown:
		if res.Outcome.TargetMayBeNew {
			res.LedgerWarning, res.LedgerWarningCode, res.LedgerWarningParams = recordOrganizeOneUnresolved(src, dst, fi.Size(), fi.ModTime().UnixNano(), res.Outcome)
		}
		intentSettle(ticket, false, "落位结果不明")
	default:
		intentSettle(ticket, false, "未落位")
	}
}

// applyOrganizeOneIntegrity 在调用方提供完整性校验时执行校验；失败返回 400，
// 降级告警写入 res。
func applyOrganizeOneIntegrity(cmd OrganizeOneCommand, src string, res *OrganizeOneResult) *OrganizeOneFail {
	if cmd.CheckIntegrity == nil {
		return nil
	}
	check := cmd.CheckIntegrity(src)
	if !check.OK {
		msg := check.Msg
		if msg == "" {
			msg = "文件未通过完整性校验"
		}
		return &OrganizeOneFail{Status: 400, Code: check.Code, Msg: msg, Params: marshalParams(check.Params)}
	}
	if check.Warning != nil {
		res.IntegrityWarning = check.Warning.Text
		res.IntegrityWarningCode = check.Warning.Code
		res.IntegrityWarnParams = check.Warning.Params
	}
	return nil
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

// recordOrganizeOneLedger 写进入库账本；覆盖入库时新记录写入与旧同目标记录作废
// 在同一次落盘里完成（AddManyWithSupersede），不存在只写一半的中间窗口。
func recordOrganizeOneLedger(cmd OrganizeOneCommand, src, dst string, size, mtime int64, out organize.Outcome) (string, string, intake.IntegrityParams) {
	led, err := intake.Default()
	if err != nil {
		return "入库账本不可用（撤销记录可能丢失）：" + err.Error(), "intake_ledger_unavailable",
			intake.IntegrityParams{Detail: err.Error()}
	}
	entry := intake.Entry{
		Source: intake.SourceInbox, Src: src, Dst: dst, Size: size, MTime: mtime,
		DstSize: size, DstMTime: mtime,
		Status: intake.StatusPlaced, Note: "手动入库",
		NoteParts: []intake.NotePart{{Text: "手动入库", Code: "intake_note_manual"}},
		JobID:     "manual", Sidecars: out.Sidecars,
	}
	hash := resolveOrganizeOneHash(dst, out.Hash)
	if hash == "" {
		// 文件已实际落位，但不能落一条没有内容哈希的 placed 记录（同大小替换会
		// 绕过撤销校验）；登记为待人工核对并显式告知未生成可直接撤销的记录。
		entry.Status = intake.StatusUnknown
		entry.Note += "；文件已落位，但无法读取内容指纹，待人工核对"
		entry.NoteParts = append(entry.NoteParts, intake.NotePart{
			Text: "文件已落位，但无法读取内容指纹，待人工核对", Code: "intake_note_organize_unknown",
		})
		if _, uerr := led.RecordUnresolved(entry, cmd.Overwrite); uerr != nil {
			return "入库账本保存失败（无法读取内容指纹且待核对记录保存失败）：" + uerr.Error(), "intake_ledger_save_failed",
				intake.IntegrityParams{Detail: uerr.Error()}
		}
		return "文件已落位，但无法读取内容指纹，已转入待核对；未生成可直接撤销的入库记录",
			"organize_hash_failed", intake.IntegrityParams{Detail: "无法读取目标文件内容指纹"}
	}
	entry.Hash, entry.DstHash = hash, hash
	if _, aerr := led.AddManyWithSupersede([]intake.Entry{entry}, []bool{cmd.Overwrite}); aerr != nil {
		return "入库账本保存失败（撤销记录可能丢失）：" + aerr.Error(), "intake_ledger_save_failed",
			intake.IntegrityParams{Detail: aerr.Error()}
	}
	return "", "", intake.IntegrityParams{}
}

// resolveOrganizeOneHash 优先复用整理执行器流式计算的内容指纹；测试/兼容注入
// 的执行器或异常分支没带哈希时，目标文件存在则回退读一次目标文件。
func resolveOrganizeOneHash(dst, outHash string) string {
	if outHash != "" {
		return outHash
	}
	if h, err := intake.HashFile(dst); err == nil {
		return h
	}
	return ""
}

// recordOrganizeOneUnresolved 把手动入库「结果不明且目标可能已是新文件」登记为
// 待核对记录，并原子作废旧同目标记录，避免旧记录还能撤销误搬新文件。
func recordOrganizeOneUnresolved(src, dst string, size, mtime int64, out organize.Outcome) (string, string, intake.IntegrityParams) {
	led, err := intake.Default()
	if err != nil {
		return "入库结果不明，且待核对记录无法保存（撤销记录可能丢失）：" + err.Error(), "intake_ledger_unavailable",
			intake.IntegrityParams{Detail: err.Error()}
	}
	entry := intake.Entry{
		Source: intake.SourceInbox, Src: src, Dst: dst, Size: size, MTime: mtime,
		DstSize: size, DstMTime: mtime,
		Note: out.Note, JobID: "manual", Sidecars: out.Sidecars,
	}
	if hash := resolveOrganizeOneHash(dst, out.Hash); hash != "" {
		entry.Hash, entry.DstHash = hash, hash
	}
	if len(out.Notes) > 0 {
		for _, n := range out.Notes {
			entry.NoteParts = append(entry.NoteParts, intake.NotePart{Text: n.Text, Code: n.Code, Params: n.Params})
		}
	} else if out.Note != "" {
		entry.NoteParts = []intake.NotePart{{Text: out.Note, Code: "intake_note_organize_unknown"}}
	}
	if _, uerr := led.RecordUnresolved(entry, true); uerr != nil {
		return "入库结果不明，且待核对记录保存失败：" + uerr.Error(), "intake_ledger_save_failed",
			intake.IntegrityParams{Detail: uerr.Error()}
	}
	return "", "", intake.IntegrityParams{}
}

package fix

// 人工标记（纯音乐 / 非双语 / 已处理）与「复核结论重新挂回问题」。
// 标记存在曲目记录的 manual 字段里，规则与 Python 版一致：
// 歌词文件指纹变了，标记自动失效。

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func ManualOf(rec map[string]any) map[string]any {
	if rec == nil {
		return nil
	}
	if m, ok := rec["manual"].(map[string]any); ok {
		return m
	}
	return nil
}

// LyricLocked 表示歌词已人工确认/手动标记，默认不允许下载任务覆盖。
func LyricLocked(rec map[string]any) bool {
	if rec == nil {
		return false
	}
	if b, _ := rec["perfect"].(bool); b {
		return true
	}
	manual := ManualOf(rec)
	for _, name := range []string{"instrumental", "notbilingual", "perfect"} {
		if b, _ := manual[name].(bool); b {
			return true
		}
	}
	return false
}

// Logf 由装配层注入，fix 包不直接依赖 main 的日志实现。
var Logf = func(level, msg string) {}

// LogFunc 是可选的任务日志回调：任务执行器注入带任务 ID 的日志，
// 未注入时统一回退包级 Logf。
type LogFunc func(level, msg string)

func pickLogf(hooks []LogFunc) LogFunc {
	if len(hooks) > 0 && hooks[0] != nil {
		return hooks[0]
	}
	return Logf
}

// maxLyricReadBytes 是歌词读取的统一上限。超过上限的文件不整份读入内存：
// 返回 nil（沿用原有「读取失败即空」语义）并记一条日志，避免异常大文件拖垮进程。
const maxLyricReadBytes = 8 << 20

var errLyricTooLarge = errors.New("歌词文件超过读取上限")

// readLyricFileData 读取歌词文件并返回失败原因；读取上限与权限错误都保留给调用方。
func readLyricFileData(path string) ([]byte, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("读取歌词文件失败：%w", err)
	}
	if st.IsDir() {
		return nil, errors.New("歌词路径不是文件")
	}
	if st.Size() > maxLyricReadBytes {
		return nil, fmt.Errorf("%w（上限 %d MiB）", errLyricTooLarge, maxLyricReadBytes>>20)
	}
	b, err := os.ReadFile(path) // #nosec G304 -- path 为已入库歌词文件，修复流程入口已校验音乐目录
	if err != nil {
		return nil, fmt.Errorf("读取歌词文件失败：%w", err)
	}
	return b, nil
}

func logLyricTooLarge(path string, logf ...LogFunc) {
	pickLogf(logf)("WARN", fmt.Sprintf("Lyrics file exceeds %d MiB read limit; skipped: %s", maxLyricReadBytes>>20, path))
}

// readLyricFile 读取歌词文件内容；不存在、不可读或超过上限时返回 false。
func readLyricFile(path string, logf ...LogFunc) ([]byte, bool) {
	b, err := readLyricFileData(path)
	if err != nil {
		if errors.Is(err, errLyricTooLarge) {
			logLyricTooLarge(path, logf...)
		}
		return nil, false
	}
	return b, true
}

// fileSig 返回歌词文件 MD5，并保留“路径为空 / 不存在 / 不可读 / 超限跳过”的原因。
// 超限与 readLyricFile 一样只记一条告警；其余错误由需要诊断的调用方决定是否记日志。
func fileSig(path string, logf ...LogFunc) (string, error) {
	if path == "" {
		return "", errors.New("歌词路径为空")
	}
	b, err := readLyricFileData(path)
	if err != nil {
		if errors.Is(err, errLyricTooLarge) {
			logLyricTooLarge(path, logf...)
		}
		return "", err
	}
	return core.Md5Hex(b), nil
}

func logFileSigError(path string, err error, logf ...LogFunc) {
	if errors.Is(err, errLyricTooLarge) {
		return
	}
	pickLogf(logf)("WARN", "读取歌词文件失败，无法写入标记："+err.Error()+"："+path)
}

func FileSig(path string, logf ...LogFunc) string {
	if path == "" {
		return ""
	}
	sig, err := fileSig(path, logf...)
	if err != nil {
		return ""
	}
	return sig
}

var lyricCodes = map[string]bool{
	"lyric_missing": true, "lrc_orphan": true, "lrc_wrong": true, "lrc_axis_doubt": true,
	"encoding_bad": true, "no_timeline": true, "timeline_invalid": true, "tag_mismatch": true,
	"lrc_no_title": true, "traditional_text": true,
}

func dropLyricIssues(rec map[string]any, keepInstrumental bool) {
	// 必须初始化为空切片而非 nil：nil slice 经 JSON 序列化成 null，
	// 前端 patchLocalTrack 用 Object.assign 覆盖后 t.issues 变 null，
	// renderDetail 里 t.issues.length 会抛「Cannot read properties of null」。
	keep := []map[string]any{}
	for _, i := range scan.IssueList(rec) {
		code := core.Str(i["code"])
		if lyricCodes[code] {
			continue
		}
		if code == "instrumental" && !keepInstrumental {
			continue
		}
		keep = append(keep, i)
	}
	scan.SetIssues(rec, keep)
	scan.RecomputeStatus(rec)
}

// IsPlaceholderLrc 判断一份 .lrc 是否已经是「纯音乐，请欣赏」占位歌词。
// 用两个特征串一起判断，降低误把真实歌词当占位的概率。
func IsPlaceholderLrc(path string, logf ...LogFunc) bool {
	b, ok := readLyricFile(path, logf...)
	if !ok {
		return false
	}
	s := string(b)
	return strings.Contains(s, "纯音乐，请欣赏") && strings.Contains(s, "[by:乐库医生]")
}

// writePlaceholderEx 确保纯音乐有一份占位歌词。
//   - overwrite=true：目标 .lrc 已存在且不是占位歌词时，带校验覆盖为占位歌词
//     （用于人工标记纯音乐：纯音乐被错配挂上带歌词的 .lrc 时要纠偏）。
//   - overwrite=false：目标已存在就跳过（用于扫描恢复标记、批量自动写占位，
//     这两处绝不能覆盖用户后来放进来的歌词）。
//
// 返回 (path, replaced, ok)：replaced 表示本次是否覆盖/新建了文件；ok 表示写盘成功
// （dryRun 下不写盘但按成功处理，供前端预检提示）。
// 与候选保存/自动任务共享同一路径锁，并用临时文件原子替换，避免 0 字节
// 半截占位歌词被识别，也避免两处并发写同一 .lrc 时 last-wins。
// placeholderTarget 计算占位歌词路径：曲目已登记了另一份歌词（如改用同名规范
// 歌词）时，覆盖模式原地改写该路径；非覆盖模式只在旧路径已有普通文件时沿用。
func placeholderTarget(rec map[string]any, path string, overwrite bool) string {
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	target := filepath.Join(filepath.Dir(path), core.SafeFilename(base)+".lrc")
	lp := strings.TrimSpace(core.Str(rec["lrc_path"]))
	if lp == "" || requireMusicPath(path, lp) != nil {
		return target
	}
	use := overwrite
	if !use {
		if st, err := os.Lstat(lp); err == nil && st.Mode().IsRegular() {
			use = true
		}
	}
	if use {
		if st, err := os.Lstat(lp); err == nil && !st.Mode().IsRegular() {
			use = false
		}
	}
	if use {
		return lp
	}
	return target
}

func writePlaceholderEx(rec map[string]any, overwrite, dryRun bool, logf ...LogFunc) (string, bool, bool) {
	path := core.Str(rec["path"])
	if path == "" {
		return "", false, false
	}
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	target := placeholderTarget(rec, path, overwrite)
	// 正式写入必须确认目标仍在音乐目录内，预检不写盘保留旧语义。
	if !dryRun {
		if err := requireMusicPath(path, target); err != nil {
			return "", false, false
		}
	}
	unlock := store.LockPath(target)
	defer unlock()

	title := core.OrDefault(core.Str(rec["title"]), base)
	text := fmt.Sprintf(scan.InstrumentalLrc, title, core.Str(rec["artist"]), core.Str(rec["album"]))

	if _, err := os.Stat(target); err == nil {
		// 目标已存在：已是占位歌词则幂等跳过；不允许覆盖则跳过。
		if !overwrite || IsPlaceholderLrc(target, logf...) {
			return target, false, true
		}
		// 已有非占位歌词，本次要纠偏：预检不写盘，正式执行先留底再校验覆盖。
		if dryRun {
			return target, true, true
		}
		if err := WriteTextWithBackupLocked(target, text, logf...); err != nil {
			return "", false, false
		}
		return target, true, true
	}

	// 目标不存在：新建占位歌词。
	if dryRun {
		return target, false, true
	}
	if err := WriteTextVerified(target, text); err != nil {
		return "", false, false
	}
	return target, false, true
}

// WritePlaceholder 仅在没有占位歌词时新建，不覆盖已有歌词。
// 保留给「扫描恢复标记 / 批量自动写占位」调用，避免它们误覆盖用户歌词。
func WritePlaceholder(rec map[string]any, logf ...LogFunc) string {
	p, _, _ := writePlaceholderEx(rec, false, false, logf...)
	return p
}

// FlagParams 是标记命令的错误本地化参数；目前只有未知标记需要回传标记名。
type FlagParams struct {
	Name string `json:"name,omitempty"`
}

// Empty 表示没有额外参数，HTTP 层据此省略错误体的 params 字段。
func (p FlagParams) Empty() bool { return p.Name == "" }

// SetFlag 返回 (是否成功, 消息码, 中文消息, 消息参数)。
// 参数由本函数按 code 提供，调用点不要自己猜占位符：以后新增 {path}
// 这类占位符时改这里就能同步，不会在别的 handler 里漏传。
func SetFlag(rec map[string]any, name string, on bool, dryRun bool, logf ...LogFunc) (bool, string, string, FlagParams) {
	// 先判标记名再用 rec：flags_at 一旦写进去，调用方拿到 false 时内存里的
	// 记录已经被改脏（落盘被跳过），后续读到的 flags_at 会和磁盘不一致。
	switch name {
	case "instrumental", "notbilingual", "perfect":
	default:
		return false, "flag_unknown", "未知标记：" + name, FlagParams{Name: name}
	}
	if dryRun {
		// 预检只改副本：三个分支都会写 flags_at / manual / issues / status，
		// 只在副本上改，前端拿到的预览值才不会污染内存里的曲目记录（否则要等
		// 下次扫描/刷新才回退，接口回显「已处理」而磁盘上没有）。
		rec = core.CloneObj(rec)
	}
	// 手工标记先拷一份，各分支改完写回 rec["manual"]，避免漏写或多写。
	manual := map[string]any{}
	for k, v := range ManualOf(rec) {
		manual[k] = v
	}
	switch name {
	case "instrumental":
		// 只有纯音乐分支要动磁盘（把误挂的歌词改成占位），所以 dryRun 还得往下传；
		// 另外两个分支只改 rec/manual/issues，已经被上面的副本兜住，不必再传。
		return setInstrumentalFlag(rec, manual, on, dryRun, logf...)
	case "notbilingual":
		return setNotBilingualFlag(rec, manual, on, logf...)
	case "perfect":
		return setPerfectFlag(rec, manual, on, logf...)
	}
	// 上面的 switch 已经确认过 name，这里只是让编译器看到所有路径都有返回。
	return false, "flag_unknown", "未知标记：" + name, FlagParams{Name: name}
}

// setInstrumentalFlag 处理纯音乐标记。人工标记纯音乐时即使已有歌词也要确保是
// 占位歌词：纯音乐常被错误刮削挂上一份带歌词的 .lrc，这里纠偏成占位歌词。
// dryRun 只预检，不能改 rec 的歌词字段，否则前端会把没真正落盘的路径显示成已替换。
func setInstrumentalFlag(rec map[string]any, manual map[string]any, on bool, dryRun bool, logf ...LogFunc) (bool, string, string, FlagParams) {
	if on {
		p, replaced, ok := writePlaceholderEx(rec, true, dryRun, logf...)
		if !ok || p == "" {
			// 占位歌词写不进去就整条拒绝，不能先把 flags_at/manual/instrumental
			// 写进 rec：调用方收到 false 不会落盘，但内存里的记录已经改脏，后续
			// 读到的「已标记纯音乐」会和磁盘上缺占位歌词的现状不一致。
			return false, "flag_instrumental_placeholder_failed", "标记纯音乐失败：占位歌词写入失败（目录可能没有写权限）", FlagParams{}
		}
		rec["flags_at"] = time.Now().Unix()
		manual["instrumental"] = true
		manual["instrumental_at"] = time.Now().Unix()
		rec["manual"] = manual
		rec["instrumental"] = true
		rec["instrumental_by"] = "手动标记"
		if !dryRun {
			rec["lrc_path"] = p
			rec["lrc_name"] = core.LrcNameOf(p)
			if replaced {
				rec["edited_at"] = time.Now().Unix()
			}
		}
		dropLyricIssues(rec, true)
		if dryRun {
			if replaced {
				return true, "flag_instrumental_dry_replace", "预检：将把现有歌词替换为纯音乐占位歌词", FlagParams{}
			}
			return true, "flag_instrumental_dry_create", "预检：将为纯音乐生成占位歌词", FlagParams{}
		}
		if replaced {
			return true, "flag_instrumental_set_replaced", "已标记纯音乐，错配歌词已替换为占位歌词", FlagParams{}
		}
		return true, "flag_instrumental_set", "已标记纯音乐，并已确保有占位歌词", FlagParams{}
	}
	rec["flags_at"] = time.Now().Unix()
	delete(manual, "instrumental")
	delete(manual, "instrumental_at")
	rec["manual"] = manual
	rec["instrumental"] = false
	rec["instrumental_by"] = ""
	return true, "flag_instrumental_cleared", "已取消纯音乐标记", FlagParams{}
}

// setNotBilingualFlag 处理「非双语」标记：记下歌词文件指纹，文件变了下次扫描重新判定。
func setNotBilingualFlag(rec map[string]any, manual map[string]any, on bool, logf ...LogFunc) (bool, string, string, FlagParams) {
	if on {
		p := core.Str(rec["lrc_path"])
		if p == "" {
			return false, "flag_lyrics_missing", "这首歌还没有歌词文件，不能标记非双语", FlagParams{}
		}
		sig, err := fileSig(p, logf...)
		if err != nil {
			logFileSigError(p, err, logf...)
			return false, "flag_lyrics_unreadable", "歌词文件无法读取，不能标记非双语", FlagParams{}
		}
		rec["flags_at"] = time.Now().Unix()
		manual["notbilingual"] = true
		manual["notbilingual_sig"] = sig
		manual["notbilingual_at"] = time.Now().Unix()
		rec["manual"] = manual
		rec["notbilingual"] = true
		delete(rec, "notbilingual_note")
		scan.DropIssue(rec, "bilingual_unmerged")
		scan.DropIssue(rec, "bilingual_suspect")
		scan.RecomputeStatus(rec)
		return true, "flag_notbilingual_set", "已标记「非双语」，这首歌不再报双语未整理", FlagParams{}
	}
	rec["flags_at"] = time.Now().Unix()
	delete(manual, "notbilingual")
	delete(manual, "notbilingual_sig")
	delete(manual, "notbilingual_at")
	rec["manual"] = manual
	rec["notbilingual"] = false
	delete(rec, "notbilingual_note")
	return true, "flag_notbilingual_cleared", "已取消「非双语」标记，下次扫描会重新判定", FlagParams{}
}

// setPerfectFlag 处理「已处理」标记：清空问题列表，库没变化时后续跳过处理。
func setPerfectFlag(rec map[string]any, manual map[string]any, on bool, logf ...LogFunc) (bool, string, string, FlagParams) {
	if on {
		p := core.Str(rec["lrc_path"])
		if p == "" {
			return false, "flag_lyrics_missing", "这首歌还没有歌词文件，不能标记为已处理", FlagParams{}
		}
		sig, err := fileSig(p, logf...)
		if err != nil {
			logFileSigError(p, err, logf...)
			return false, "flag_lyrics_unreadable", "歌词文件无法读取，不能标记为已处理", FlagParams{}
		}
		rec["flags_at"] = time.Now().Unix()
		manual["perfect"] = true
		manual["perfect_sig"] = sig
		manual["perfect_at"] = time.Now().Unix()
		rec["manual"] = manual
		rec["perfect"] = true
		delete(rec, "perfect_note")
		scan.SetIssues(rec, []map[string]any{})
		scan.RecomputeStatus(rec)
		return true, "flag_perfect_set", "已标记为已处理，后续库没变化时跳过处理", FlagParams{}
	}
	rec["flags_at"] = time.Now().Unix()
	delete(manual, "perfect")
	delete(manual, "perfect_sig")
	delete(manual, "perfect_at")
	rec["manual"] = manual
	rec["perfect"] = false
	delete(rec, "perfect_note")
	return true, "flag_perfect_cleared", "已取消「已处理」标记", FlagParams{}
}

func ApplyManual(rec map[string]any, manual, recManual map[string]any) map[string]any {
	if manual == nil {
		manual = recManual
	}
	if len(manual) == 0 {
		return rec
	}
	m := map[string]any{}
	for k, v := range manual {
		m[k] = v
	}
	rec["manual"] = m
	if b, _ := m["instrumental"].(bool); b {
		rec["instrumental"] = true
		rec["instrumental_by"] = "手动标记"
		dropLyricIssues(rec, true)
		if core.Str(rec["lrc_path"]) == "" {
			if p := WritePlaceholder(rec); p != "" {
				rec["lrc_path"] = p
			}
		}
	}
	if b, _ := m["notbilingual"].(bool); b {
		cur := FileSig(core.Str(rec["lrc_path"]))
		if cur != "" && cur == core.Str(m["notbilingual_sig"]) {
			rec["notbilingual"] = true
			delete(rec, "notbilingual_note")
			scan.DropIssue(rec, "bilingual_unmerged")
			scan.DropIssue(rec, "bilingual_suspect")
			scan.RecomputeStatus(rec)
		} else {
			rec["notbilingual"] = false
			rec["notbilingual_note"] = "歌词文件已变更，「非双语」标记自动失效"
			delete(m, "notbilingual")
			delete(m, "notbilingual_sig")
			delete(m, "notbilingual_at")
		}
	}
	if b, _ := m["perfect"].(bool); b {
		cur := FileSig(core.Str(rec["lrc_path"]))
		if cur != "" && cur == core.Str(m["perfect_sig"]) {
			rec["perfect"] = true
			delete(rec, "perfect_note")
			scan.SetIssues(rec, []map[string]any{})
			scan.RecomputeStatus(rec)
		} else {
			rec["perfect"] = false
			rec["perfect_note"] = "歌词文件已变更，已处理标记自动失效"
			delete(m, "perfect")
			delete(m, "perfect_sig")
			delete(m, "perfect_at")
		}
	}
	return rec
}

// ApplyVerdict 把库里存的联网核对结论重新挂回 issues（歌词改过/规则变了就作废）。
func ApplyVerdict(rec map[string]any, rules string) bool {
	v, _ := rec["verify"].(map[string]any)
	if v == nil || core.Str(v["status"]) == "" {
		return false
	}
	if rules != "" && core.Str(v["rules"]) != rules {
		return false
	}
	cur := FileSig(core.Str(rec["lrc_path"]))
	if cur == "" || !scan.SameSig(v["sig"], cur) {
		return false
	}
	scan.DropIssue(rec, "lrc_wrong")
	status := core.Str(v["status"])
	if status != "wrong" && status != "warn" {
		return false
	}
	level := "medium"
	if status == "wrong" {
		level = "high"
	}
	detail := core.OrDefault(core.Str(v["detail"]), "与平台歌词内容对不上")
	scan.AddIssue(rec, "lrc_wrong", level, detail, "replace_lyric",
		map[string]any{"reason": "content", "sim": core.NumOr(v["sim"], 0), "source": core.Str(v["source"])})
	return true
}

// ApplyCompare 把「已有歌词比对」的存疑结论重新挂回。
func ApplyCompare(rec map[string]any, rules string) bool {
	c, _ := rec["compare"].(map[string]any)
	if c == nil || core.Str(c["verdict"]) == "" {
		return false
	}
	cur := FileSig(core.Str(rec["lrc_path"]))
	if cur == "" || !scan.SameSig(c["sig"], cur) {
		return false
	}
	scan.DropIssue(rec, "lrc_axis_doubt")
	if core.Str(c["verdict"]) != "doubt" {
		return false
	}
	detail := core.OrDefault(core.Str(c["detail"]), "本地与平台时间轴不一致，需试听确认")
	scan.AddIssue(rec, "lrc_axis_doubt", "medium", detail, "replace_lyric",
		map[string]any{"reason": "axis_doubt", "cov": core.NumOr(c["cov"], 0), "source": core.Str(c["source"]), "at": core.NumOr(c["at"], 0)})
	return true
}

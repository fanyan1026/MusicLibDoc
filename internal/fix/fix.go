package fix

// 修复动作定义。
// 写文件统一走 store.TxWrite：同目录留底 → 写入 → 读回校验 → 失败自动还原；
// 写音频标签时「只留一份 LYRICS」的规则在这里落地。

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/storage"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// ErrNoChange 表示动作检查后确认「本来就是目标状态」，没有任何写入。
// 调用方必须把它计入 skipped 而不是 applied，否则用户会看到
// 「已处理 N 首」但文件一个字节都没动（预检/抬头已一致等场景）。
var ErrNoChange = errors.New("无需修改")

var (
	errLyricNotRegular = errors.New("拒绝读取非普通歌词文件（疑似符号链接）")
	errLyricReplaced   = errors.New("歌词文件在读取期间被替换")
)

// WriteTextVerified 写回歌词文本，并做一次「写完读回来比对」的校验：
// 不一致就自动还原成写入前的内容。校验通过后临时留底立即删除，不产生备份。
// （音频标签写入本身已经是 staging + verify + rename，见 media.write_tags.go，
// 不需要再包一层。）
func WriteTextVerified(path, text string) error {
	// 修歌词时保留原文件的换行风格。以前所有输出统一 LF，Windows/老工具
	// 生成的 CRLF 歌词会被整份改掉，diff 看起来像全文件重写。
	final := text
	raw, rerr := readRegularRaw(path)
	switch {
	case rerr == nil:
		final = applyLRCNewline(text, lrcNewline(raw))
	case errors.Is(rerr, fs.ErrNotExist):
		// 新文件没有旧内容可参考换行风格，按传入文本写入。
	default:
		werr := fmt.Errorf("未做任何修改：无法读取原歌词（%s）：%w", filepath.Base(path), rerr)
		return core.NewDetailError("lrc_write_io", werr, model.NoteParams{"path": filepath.Base(path), "detail": werr.Error()})
	}
	err := store.TxWriteAtomic(path, final, func(p string) error {
		got, err := core.ReadRaw(p)
		if err != nil {
			return core.NewDetailError("lrc_readback_io", err, model.NoteParams{"path": filepath.Base(p), "detail": err.Error()})
		}
		if string(got) != final {
			msg := fmt.Sprintf("读回内容与写入不一致（写入 %d 字节，读回 %d 字节）", len(final), len(got))
			return core.NewDetailError("lrc_write_verify_failed", errors.New(msg), model.NoteParams{"written": len(final), "read": len(got)})
		}
		return nil
	})
	if err != nil {
		if _, ok := core.DetailErrorOf(err); ok {
			return err
		}
		return core.NewDetailError("lrc_write_io", err, model.NoteParams{"path": filepath.Base(path), "detail": err.Error()})
	}
	return nil
}

// readRegularRaw 只读取普通文件，显式拒绝符号链接并用 SameFile 复核打开前后
// 是同一个 inode，避免歌词备份先跟随软链读出库外敏感文件再落到 .bak。
func readRegularRaw(path string) ([]byte, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, fmt.Errorf("%w：%s", errLyricNotRegular, filepath.Base(path))
	}
	f, err := os.Open(path) // #nosec G304 -- 路径由调用方歌词路径锁定，且已校验 Lstat/Stat SameFile 为普通文件
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !opened.Mode().IsRegular() {
		return nil, fmt.Errorf("%w：%s", errLyricNotRegular, filepath.Base(path))
	}
	if !os.SameFile(before, opened) {
		return nil, fmt.Errorf("%w：%s", errLyricReplaced, filepath.Base(path))
	}
	if opened.Size() > core.MaxLyricFileBytes {
		return nil, fmt.Errorf("%w（上限 %d 字节）：%s", core.ErrFileTooLarge, core.MaxLyricFileBytes, filepath.Base(path))
	}
	raw, err := io.ReadAll(io.LimitReader(f, core.MaxLyricFileBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > core.MaxLyricFileBytes {
		return nil, fmt.Errorf("%w（上限 %d 字节）：%s", core.ErrFileTooLarge, core.MaxLyricFileBytes, filepath.Base(path))
	}
	return raw, nil
}

// readLyricRaw 读取原歌词并保留错误类型；测试可注入读失败，验证不会在无备份时覆盖。
var readLyricRaw = readRegularRaw

// WriteTextWithBackupLocked 在调用方已持有 store.LockPath(path) 时覆盖已有歌词：
// 先留一份 .bak，再做带校验的写入。调用前必须持有该目标路径锁；未持锁请用
// WriteTextLocked，避免新增调用方漏锁。
// 机器输出（补抬头/繁简/双语合并/补轴/内嵌导出）覆盖用户校对过的歌词后
// 必须留一份可恢复副本，UI 文案承诺的「覆盖前会留底」才算兑现。
// 内容相同不留；新文件（无旧内容）也不留；旧文件存在但读不出则中止覆盖。
func WriteTextWithBackupLocked(path, text string, logf ...LogFunc) error {
	old, rerr := readLyricRaw(path)
	if rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
		// 只有「文件不存在」才算新文件；存在但读不出（权限/IO）时若当作无旧文件
		// 继续写，会在没有备份的情况下覆盖用户歌词，必须原样中止、不碰目标文件。
		pickLogf(logf)("WARN", "Failed to read lyrics before backup: "+path+"："+rerr.Error())
		werr := fmt.Errorf("未做任何修改：无法读取原歌词（%s）：%w", filepath.Base(path), rerr)
		return core.NewDetailError("lrc_write_io", werr, model.NoteParams{"path": filepath.Base(path), "detail": werr.Error()})
	}
	needBackup := rerr == nil && len(old) > 0 && strings.TrimSpace(string(old)) != strings.TrimSpace(text)
	if needBackup {
		// 必须先落盘旧正文再覆盖目标：两步之间崩溃/被杀时 .bak 已是覆盖前的旧内容，
		// 否则会出现「正文已是新内容、.bak 还是上一代」的丢底窗口。备份失败则中止
		// 覆盖，不在没有留底的情况下改写用户歌词。
		if berr := store.AtomicWrite(path+".bak", string(old)); berr != nil { // #nosec G703 -- 备份路径由已校验目标派生
			pickLogf(logf)("WARN", "Failed to write lyrics backup: "+path+".bak："+berr.Error())
			werr := fmt.Errorf("未做任何修改：无法创建歌词备份 %s（%w）", filepath.Base(path)+".bak", berr)
			return core.NewDetailError("lrc_write_io", werr, model.NoteParams{"path": filepath.Base(path) + ".bak", "detail": werr.Error()})
		}
	}
	return WriteTextVerified(path, text)
}

// WriteTextLocked 在路径锁内做一次带校验的文本写入。曲库扫描/批量任务会并发
// 处理不同曲目，但同一个 .lrc 可能被候选保存与自动任务同时写，统一在这里串行化。
func WriteTextLocked(path, text string, logf ...LogFunc) error {
	unlock := store.LockPath(path)
	defer unlock()
	return WriteTextWithBackupLocked(path, text, logf...)
}

func lrcNewline(raw []byte) string {
	if bytes.Contains(raw, []byte("\r\n")) {
		return "\r\n"
	}
	if bytes.Contains(raw, []byte("\r")) && !bytes.Contains(raw, []byte("\n")) {
		return "\r"
	}
	return "\n"
}

func applyLRCNewline(text, eol string) string {
	if eol == "" || eol == "\n" {
		return text
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	return strings.ReplaceAll(text, "\n", eol)
}

func ReadLrcText(path string) (string, string, error) {
	raw, err := core.ReadRaw(path)
	if err != nil {
		return "", "", err
	}
	info := core.DetectEncoding(raw)
	return info.Text, info.Encoding, nil
}

// ---------------- 各动作 ----------------

func requireMusicPath(paths ...string) error {
	policy := store.LoadRootPolicy()
	for _, p := range paths {
		if p == "" {
			continue
		}
		if !policy.CheckLoose(p).Allow {
			return errors.New("路径不在音乐目录内，已拒绝操作")
		}
	}
	return nil
}

// moveFileVerified 把歌词移到目标路径：同盘 no-replace 改名；跨盘退化为
// 复制、SHA-256 校验后删除源文件。目标已存在时绝不覆盖。
// wrapSourceKeptError 把「目标已发布但源没删掉」保留哨兵包装后返回给用户。
func wrapSourceKeptError(err error) error {
	return fmt.Errorf("%w：歌词已复制到目标位置，但删除原歌词文件失败（%v）；请手动删除原歌词文件后重试", storage.ErrSourceKept, err)
}

func moveFileVerified(src, dst string) error {
	err := storage.MoveNoReplace(src, dst)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, storage.ErrSourceKept):
		return wrapSourceKeptError(err)
	case errors.Is(err, fs.ErrExist):
		// 上次跨设备移动可能已把同一份内容发布到目标、只是没删掉源：重试时
		// 确认目标与源逐字节一致后删掉源即算完成，不再误报「目标已存在」。
		if sameFileContent(src, dst) {
			if rmErr := os.Remove(src); rmErr == nil {
				return nil
			}
		}
		return errors.New("目标歌词文件已存在，未覆盖")
	default:
		return err
	}
}

func sameFileContent(a, b string) bool {
	ab, errA := core.ReadRaw(a)
	bb, errB := core.ReadRaw(b)
	return errA == nil && errB == nil && bytes.Equal(ab, bb)
}

// PathMoved 在音频文件真的被改名之后调用，让上层把账本等「按路径索引」的记录跟着改。
// fix 包不直接依赖入库账本，避免把整理这一层的概念塞进修复逻辑。
var PathMoved func(oldPath, newPath string)

// SidecarMoved 在歌词等随行文件真的被改名之后调用，让上层同步账本里的
// Sidecars 路径；与 PathMoved 分开是因为侧车改名可能独立发生或需要回滚。
var SidecarMoved func(oldPath, newPath string)

func RunActionWithOptions(ctx context.Context, track *model.Track, action string, issue model.Issue, dryRun bool, opt core.LyricWriteOptions, logf ...LogFunc) (string, error) {
	msg, err := runAction(ctx, track, action, issue, dryRun, opt, logf...)
	// 预检模式下，动作返回的文案可能仍写成"已同步/已改名"，让用户误以为文件已改动。
	// 统一标注未写入；已经自带"预检"字样的动作不重复加。ErrNoChange 原样透传，
	// 由调用方计入 skipped。
	if dryRun && err == nil && msg != "" && !strings.Contains(msg, "预检") {
		msg = "预检（未写入）：" + msg
	}
	return msg, err
}

func runAction(ctx context.Context, track *model.Track, action string, issue model.Issue, dryRun bool, opt core.LyricWriteOptions, logf ...LogFunc) (string, error) {
	switch action {
	case "convert_encoding":
		return ActConvertEncoding(track, issue, dryRun, logf...)
	case "repair_timeline":
		return ActRepairTimeline(track, issue, dryRun, logf...)
	case "merge_bilingual":
		return ActMergeBilingual(track, issue, dryRun, opt.Bi, logf...)
	case "to_simplified":
		return ActZhConvert(track, dryRun, false, logf...)
	case "to_traditional":
		return ActZhConvert(track, dryRun, true, logf...)
	case "adopt_lrc":
		return ActAdoptLrc(track, issue, dryRun, logf...)
	case "rename_lrc":
		return ActRenameLrc(track, issue, dryRun)
	case "adopt_named_lrc":
		return ActAdoptNamedLrc(track, issue, dryRun)
	case "fix_lrc_meta":
		return ActFixLrcMeta(track, issue, dryRun, logf...)
	case "replace_lyric":
		return ActReplaceLyric(ctx, track, issue, dryRun, opt, logf...)
	case "rename_audio":
		return ActRenameAudio(track, issue, dryRun)
	case "fix_tags":
		return ActFixTags(track, issue, dryRun)
	case "write_inline_lyrics":
		return ActWriteInline(track, issue, dryRun)
	case "export_inline_lyrics":
		return ActExportInline(track, issue, dryRun, logf...)
	}
	return "", errors.New("未知动作：" + action)
}

var CodeActions = map[string]string{
	"encoding_bad":       "convert_encoding",
	"timeline_invalid":   "repair_timeline",
	"filename_mismatch":  "rename_lrc",
	"tag_mismatch":       "fix_lrc_meta",
	"lrc_orphan":         "adopt_lrc",
	"lrc_no_title":       "fix_lrc_meta",
	"lrc_meta_missing":   "fix_lrc_meta",
	"bilingual_unmerged": "merge_bilingual",
	"bilingual_suspect":  "merge_bilingual",
	"lyric_duplicated":   "merge_bilingual",
	"traditional_text":   "to_simplified",
	"lrc_wrong":          "replace_lyric",
}

var ActionLabels = map[string]string{
	"convert_encoding":     "编码转 UTF-8",
	"repair_timeline":      "修复时间轴",
	"rename_lrc":           "重命名歌词",
	"adopt_named_lrc":      "改用同名歌词",
	"adopt_lrc":            "歌词改名配对",
	"fix_lrc_meta":         "补歌名/同步抬头",
	"merge_bilingual":      "双语整理（英文上/中文下）",
	"to_simplified":        "繁体转简体",
	"to_traditional":       "简体转繁体",
	"rename_audio":         "重命名音频",
	"fix_tags":             "修正音频标签",
	"download_lyric":       "下载歌词",
	"replace_lyric":        "重下歌词",
	"write_inline_lyrics":  "写回音频内嵌",
	"export_inline_lyrics": "内嵌导出同名 lrc",
}

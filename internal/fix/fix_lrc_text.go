package fix

// 歌词文本类动作：编码转换、时间轴修复、双语合并、简繁转换。
import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// lrcPathOK 校验音频与歌词都落在当前 music_dirs 内。
// 其它歌词接口都先过 TrackLrcPathOK，只有这几个「改整份歌词文本」的动作原先没有：
// 用户改了音乐目录但还没重扫时，会把已经不属于本应用管理的目录整份改写。
func lrcPathOK(track map[string]any) bool {
	policy := store.LoadRootPolicy()
	// 音频路径为空时只校验歌词（单测与「只补歌词」的调用方可能只带 lrc_path）。
	if ap := core.Str(track["path"]); ap != "" && !policy.CheckLoose(ap).Allow {
		return false
	}
	if lp := core.Str(track["lrc_path"]); lp != "" && !policy.CheckLoose(lp).Allow {
		return false
	}
	return true
}

func ActConvertEncoding(track map[string]any, issue map[string]any, dryRun bool, logf ...LogFunc) (string, error) {
	if !lrcPathOK(track) {
		return "", errors.New("歌词路径不在当前音乐目录内，已拒绝改写")
	}
	p := core.Str(track["lrc_path"])
	if !dryRun {
		// 读-改-写全程持有同一路径锁；只在写回瞬间加锁会让两个并发修复
		// 各读旧内容后后写覆盖先写。
		unlock := store.LockPath(p)
		defer unlock()
	}
	if _, err := os.Stat(p); err != nil {
		return "", errors.New("歌词文件不存在")
	}
	text, enc, err := ReadLrcText(p)
	if err != nil {
		return "", err
	}
	// 编码识别错误时解码结果常带 NUL、替换符或私用区字符；NormalizeText 会
	// 静默删掉 NUL，若直接写回会把一份乱码当「已转为 UTF-8」落盘，必须拒绝。
	if strings.ContainsRune(text, '\x00') || strings.ContainsRune(text, '\ufffd') {
		return "", errors.New("解码结果包含空字符或替换字符，编码可能识别错误，已拒绝写回")
	}
	text = core.NormalizeText(text)
	// DetectEncoding 返回的名字是小写的 "utf-8"，这里必须大小写无关地比：
	// 以前写成 "UTF-8" 让这个短路永远不成立，本来不用转码的歌词每点一次都会被
	// 原地重写一遍、还报一句「编码 utf-8 → UTF-8」，把「已修复」变成噪音。
	if strings.EqualFold(enc, "utf-8") {
		if raw, rerr := os.ReadFile(p); rerr == nil && string(raw) == text { // #nosec G304 -- 已入库歌词文件
			return "", ErrNoChange
		}
	}
	if !dryRun {
		if err := WriteTextWithBackupLocked(p, text, logf...); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("编码 %s → UTF-8，%d 行", enc, len(strings.Split(strings.TrimSpace(text), "\n"))), nil
}
func ActRepairTimeline(track map[string]any, issue map[string]any, dryRun bool, logf ...LogFunc) (string, error) {
	if !lrcPathOK(track) {
		return "", errors.New("歌词路径不在当前音乐目录内，已拒绝改写")
	}
	p := core.Str(track["lrc_path"])
	if !dryRun {
		unlock := store.LockPath(p)
		defer unlock()
	}
	text, _, err := ReadLrcText(p)
	if err != nil {
		return "", err
	}
	parsed := core.ParseText(text)
	if !parsed.HasTimeline {
		return "", errors.New("没有时间轴，无法清理，建议重新下载")
	}
	before := len(parsed.Entries) + len(parsed.Untimed)
	out := core.CleanTimeline(parsed, core.NumOr(track["duration"], 0))
	afterParsed := core.ParseText(out)
	after := len(afterParsed.Entries) + len(afterParsed.Untimed)
	// 清理必须防止「一清到底」：duration 偏小（旧库记录或其它格式时长异常）
	// 会把整份歌词当越界删到只剩抬头，而写入前的校验备份随即被丢弃，无法恢复。
	if after == 0 {
		return "", errors.New("清理后没有剩下任何歌词行，已拒绝写回，请核对时长")
	}
	if before >= 10 && after*2 < before {
		return "", fmt.Errorf("清理后行数从 %d 降到 %d（不足一半），疑似时长异常，已拒绝写回；如确认要清理请先核对曲目时长", before, after)
	}
	if after == before && out == text {
		return "", ErrNoChange
	}
	if !dryRun {
		if err := WriteTextWithBackupLocked(p, out, logf...); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("时间轴清理：%d → %d 行", before, after), nil
}
func ActMergeBilingual(track map[string]any, issue map[string]any, dryRun bool, mode string, logf ...LogFunc) (string, error) {
	if !lrcPathOK(track) {
		return "", errors.New("歌词路径不在当前音乐目录内，已拒绝改写")
	}
	p := core.Str(track["lrc_path"])
	if !dryRun {
		unlock := store.LockPath(p)
		defer unlock()
	}
	if st, err := os.Stat(p); err != nil || st.IsDir() {
		return "", errors.New("没有可整理的歌词文件")
	}
	text, _, err := ReadLrcText(p)
	if err != nil {
		return "", err
	}
	parsed := core.ParseText(core.NormalizeText(text))
	out, changed := core.StandardizeBilingualMode(parsed, core.BilingualGap, mode)
	if changed == 0 {
		return "", ErrNoChange
	}
	if !dryRun {
		if err := WriteTextWithBackupLocked(p, out, logf...); err != nil {
			return "", err
		}
	}
	dups := len(core.DuplicateLines(parsed.Entries, core.DupTsTol))
	var bits []string
	if changed-dups > 0 {
		bits = append(bits, fmt.Sprintf("%d 处中英对已整理为「%s」", changed-dups, core.BilingualModeLabel(mode)))
	}
	if dups > 0 {
		bits = append(bits, fmt.Sprintf("清掉 %d 处重复行", dups))
	}
	msg := "双语整理：" + strings.Join(bits, "，")
	if dryRun {
		msg += "（预检，未写入）"
	}
	return msg, nil
}
func ActZhConvert(track map[string]any, dryRun bool, toTrad bool, logf ...LogFunc) (string, error) {
	if !lrcPathOK(track) {
		return "", errors.New("歌词路径不在当前音乐目录内，已拒绝改写")
	}
	p := core.Str(track["lrc_path"])
	if !dryRun {
		unlock := store.LockPath(p)
		defer unlock()
	}
	if st, err := os.Stat(p); err != nil || st.IsDir() {
		return "", errors.New("没有可转换的歌词文件")
	}
	text, _, err := ReadLrcText(p)
	if err != nil {
		return "", err
	}
	text = core.NormalizeText(text)
	var conv string
	if toTrad {
		conv = core.ToTraditional(text)
	} else {
		conv = core.ToSimplified(text)
	}
	// 简繁替换会改变文本长度，按 rune 下标逐位比对会数错；改为按行比对，
	// 统计真正被改写的行数（同一行内多处替换只算一行，宁可少说不多说）。
	n := 0
	la := strings.Split(text, "\n")
	lb := strings.Split(conv, "\n")
	for i := 0; i < len(la) && i < len(lb); i++ {
		if la[i] != lb[i] {
			n++
		}
	}
	if n == 0 {
		return "", ErrNoChange
	}
	if !dryRun {
		if err := WriteTextWithBackupLocked(p, conv, logf...); err != nil {
			return "", err
		}
	}
	name := "繁转简"
	if toTrad {
		name = "简转繁"
	}
	msg := fmt.Sprintf("%s：%d 行有改动", name, n)
	if dryRun {
		msg += "（预检，未写入）"
	} else {
		msg += "，已写回 UTF-8"
	}
	return msg, nil
}

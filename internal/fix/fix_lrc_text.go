package fix

// 歌词文本类动作：编码转换、时间轴修复、双语合并、简繁转换。
import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func ActConvertEncoding(track Obj, issue Obj, dryRun bool) (string, error) {
	p := core.Str(track["lrc_path"])
	if _, err := os.Stat(p); err != nil {
		return "", errors.New("歌词文件不存在")
	}
	text, enc, err := ReadLrcText(p)
	if err != nil {
		return "", err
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
		if err := WriteTextLocked(p, text); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("编码 %s → UTF-8，%d 行", enc, len(strings.Split(strings.TrimSpace(text), "\n"))), nil
}
func ActRepairTimeline(track Obj, issue Obj, dryRun bool) (string, error) {
	p := core.Str(track["lrc_path"])
	text, _, err := ReadLrcText(p)
	if err != nil {
		return "", err
	}
	parsed := core.ParseText(text)
	if !parsed.HasTimeline {
		return "", errors.New("没有时间轴，无法清理，建议重新下载")
	}
	before := len(parsed.Entries)
	out := core.CleanTimeline(parsed, core.NumOr(track["duration"], 0))
	after := len(core.ParseText(out).Entries)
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
		if err := WriteTextLocked(p, out); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("时间轴清理：%d → %d 行", before, after), nil
}
func ActMergeBilingual(track Obj, issue Obj, dryRun bool, mode string) (string, error) {
	p := core.Str(track["lrc_path"])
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
		if err := WriteTextLocked(p, out); err != nil {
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
func ActZhConvert(track Obj, dryRun bool, toTrad bool) (string, error) {
	p := core.Str(track["lrc_path"])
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
		if err := WriteTextLocked(p, conv); err != nil {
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

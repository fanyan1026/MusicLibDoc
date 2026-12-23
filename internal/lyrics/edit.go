package lyrics

// 歌词编辑的纯规则：目标 .lrc 路径、保存文本归一、整体偏移可行性与折算。
// 文件锁、写盘、曲库落库仍由调用方负责。

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// TargetPath 返回保存时应写入的 .lrc 路径：已有 lrc_path 就用它，
// 否则按音频同目录同主文件名推导。
func TargetPath(rec model.Track) string {
	if rec.LrcPath != "" {
		return rec.LrcPath
	}
	audio := rec.Path
	stem := strings.TrimSuffix(filepath.Base(audio), filepath.Ext(audio))
	return filepath.Join(filepath.Dir(audio), stem+".lrc")
}

// NormalizeSaveText 归一换行/空白并拒绝空文本；空文件会让扫描误判为“无时间轴”。
func NormalizeSaveText(text string) (string, bool) {
	text = core.NormalizeText(text)
	if strings.TrimSpace(text) == "" {
		return "", false
	}
	return text, true
}

// OffsetCheck 是整体偏移的校验结果。Reason 为空表示通过；否则是
// "no_timeline"（没有时间轴）或 "infeasible"（超出可调区间）。
type OffsetCheck struct {
	MinMS      int
	MaxMS      int
	UpperKnown bool
	Feasible   bool
	Reason     string
}

// CheckOffset 按当前生效时间（已折算文件现有 [offset]）和时长判断整体偏移是否可行。
func CheckOffset(text string, duration float64, offsetMS int) OffsetCheck {
	if offsetMS == 0 {
		return OffsetCheck{UpperKnown: true, Feasible: true}
	}
	first, last, has := core.EffectiveTimeRange(text)
	if !has {
		return OffsetCheck{UpperKnown: true, Feasible: false, Reason: "no_timeline"}
	}
	lo, hi, known, feasible := core.OffsetFeasible(first, last, duration, offsetMS)
	reason := ""
	if !feasible {
		reason = "infeasible"
	}
	return OffsetCheck{MinMS: lo, MaxMS: hi, UpperKnown: known, Feasible: feasible, Reason: reason}
}

// FoldOffset 把「文件现有 [offset] + 本次增量」折进每一行时间戳，并移除标签。
func FoldOffset(text string, offsetMS int) string {
	return core.FoldLRCOffset(text, offsetMS)
}

// OffsetLabel 把毫秒格式化成带符号的秒，用于回执与越界提示。
// 最多保留 3 位小数并去掉尾零，避免 50ms 步进的偏移被四舍五入后与实际不符。
func OffsetLabel(ms int) string {
	sign := ""
	if ms > 0 {
		sign = "+"
	} else if ms < 0 {
		sign = "-"
		ms = -ms
	}
	whole, frac := ms/1000, ms%1000
	if frac == 0 {
		return fmt.Sprintf("%s%d", sign, whole)
	}
	digits := strings.TrimRight(fmt.Sprintf("%03d", frac), "0")
	return fmt.Sprintf("%s%d.%s", sign, whole, digits)
}

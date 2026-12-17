package organize

// 音质打分：用于「目标已有同名文件时该不该覆盖」的判断。
//
// 参照 MoviePilot 的 __music_quality_overwrite_decision：它给源和目标的
// audio_quality_score 各算一个分，只有源更高才覆盖；缺分或同分就回落到
// 原覆盖策略。这样同一专辑里 FLAC 和 MP3 撞名时，会自动让 FLAC 赢。
//
// 返回 0 表示「信息不足，无法判断」——调用方必须把它当"不确定"处理，
// 不能当成"音质最差"。

import (
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/media"
)

type qualityProfile struct {
	lossless bool
	base     int
}

// 按容器/编码给一个基础分。分档只是相对关系，绝对值不重要：
// 判定永远只做「谁分高」的比较，不拿分去和别的库比。
var qualityProfiles = map[string]qualityProfile{
	"flac": {true, 60},
	"ape":  {true, 60},
	"wav":  {true, 58},
	"aiff": {true, 58},
	"aif":  {true, 58},
	"alac": {true, 58},
	"dsf":  {true, 75},
	"dff":  {true, 75},
	"m4a":  {false, 34},
	"mp4":  {false, 34},
	"aac":  {false, 32},
	"mp3":  {false, 30},
	"wma":  {false, 28},
	"ogg":  {false, 32},
	"opus": {false, 36},
	// 不常见但确定是无损的容器：不列出来旧逻辑会按「有损 base 20」计，
	// 比 MP3 还低，覆盖判定方向会反过来。
	"wv":  {true, 60},
	"tta": {true, 60},
	"tak": {true, 60},
	"shn": {true, 58},
	"ofr": {true, 60},
}

// QualityScore 综合格式、位深、采样率给一个可比的分。
func QualityScore(info *media.AudioInfo) int {
	if info == nil {
		return 0
	}
	key := strings.ToLower(strings.TrimSpace(info.Codec))
	if key == "" {
		key = strings.ToLower(strings.TrimPrefix(info.Format, "."))
	}
	// DSD 的编码名不统一（dsd_lsbf / dsd_msbf / dsd_lsb / dst），按前缀认。
	if strings.HasPrefix(key, "dsd") || key == "dst" {
		return dsdScore(info)
	}
	prof, ok := qualityProfiles[key]
	if !ok {
		// 容器名和编码名可能互换：flac 容器的 codec 常是 flac，m4a 容器是 alac/aac。
		for _, cand := range []string{
			strings.ToLower(strings.TrimSpace(info.Format)),
			strings.ToLower(strings.TrimSpace(info.Codec)),
		} {
			if p, ok := qualityProfiles[cand]; ok {
				prof, ok = p, true
				break
			}
		}
	}
	if !ok {
		// 完全不认识的格式一律返回 0（信息不足），不能猜成「有损 base 20」：
		// 未知无损源会被判得比 MP3 低，导致 skip_lower 不覆盖、MP3 反而
		// 顶掉无损目标。调用方对 0 按「不确定」回落到不覆盖。
		return 0
	}

	score := prof.base
	if prof.lossless {
		switch {
		case info.Bits >= 32:
			score += 18
		case info.Bits >= 24:
			score += 15
		case info.Bits >= 16:
			score += 8
		}
	}
	switch {
	case info.Rate >= 192000:
		score += 12
	case info.Rate >= 96000:
		score += 9
	case info.Rate >= 48000:
		score += 5
	case info.Rate >= 44100:
		score += 3
	}
	// 多声道不额外加分：整理场景比的是同一首歌的不同版本，声道不是质量证据。
	return score
}

// dsdScore 给 DSD 一个固定高位分：1-bit 的 DSD 不能按 bits 计分，
// 只能按格式本身区分，DSD64 及以上都高于任何 PCM FLAC。
func dsdScore(info *media.AudioInfo) int {
	score := 75
	switch {
	case info.Rate >= 5644800: // DSD128 以上
		score += 12
	case info.Rate >= 2822400: // DSD64
		score += 8
	}
	return score
}

// BetterThan 判断源是否值得覆盖目标。任何一方分数缺失都返回 false，
// 交给调用方回落到「不覆盖」——不做无证据的猜测。
func BetterThan(src, dst int) bool {
	if src <= 0 || dst <= 0 {
		return false
	}
	return src > dst
}

package core

// 整体偏移：偏移只有一个自由度（整体平移），所以「能不能调」可以 O(1) 判出来。
// 可调区间 = [-firstEffective, duration-lastEffective]，其中首末时间按解析后的
// 生效时间（已折算现有 [offset:]）计算；再往前首句落到 0 之前，再往后末句落到
// 歌尾之后，两种情况都会有歌词永远显示不出来。
//
// 写入方式：把文件现有的 [offset:] 与本次增量一起折进每行时间戳，文件里不再
// 保留 [offset:]。原因是车机/简易播放器大多不认这个标签；保留标签等于让偏移
// 只在支持标签的播放器里生效，或让后续一次偏移被重复计算。

import (
	"math"
	"strconv"
	"strings"
)

// offsetSlackSec 是上界的容差：时长多为按码率估算出来的，可能少算一秒左右，
// 卡在歌尾的行不该因为估算误差被判越界。
const offsetSlackSec = 0.5

// maxOffsetMS 与 /api/lrc/offset 的入参上限一致，时长未知时用它当上界。
const maxOffsetMS = 3600000

// LrcOffsetMS 返回文本中 [offset:] 标签的毫秒值（无效或缺失视为 0）。
// 与 ParseText 保持一致：同名标签后出现的覆盖前面。
func LrcOffsetMS(text string) int {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	off := 0
	for _, ln := range strings.Split(text, "\n") {
		if m := MetaTagRe.FindStringSubmatch(strings.TrimSpace(ln)); len(m) > 0 && strings.EqualFold(m[1], "offset") {
			if v, err := strconv.Atoi(strings.TrimSpace(m[2])); err == nil {
				off = v
			} else {
				off = 0 // 与 ParseText 一致：后出现的非法 offset 覆盖前面的值
			}
		}
	}
	return off
}

// RawTimeRange 返回全部时间标签的原始（未折算 [offset:]）首末时间。
// 仅供测试/诊断对照；可调区间和越界判断请用 EffectiveTimeRange。
func RawTimeRange(text string) (first, last float64, ok bool) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	for _, ln := range strings.Split(text, "\n") {
		for _, loc := range timeTagRe.FindAllStringSubmatchIndex(ln, -1) {
			at, _, valid := parseTimeTagPrecision(ln, loc)
			if !valid {
				continue
			}
			if !ok || at < first {
				first = at
			}
			if !ok || at > last {
				last = at
			}
			ok = true
		}
	}
	return first, last, ok
}

// EffectiveTimeRange 返回播放器实际生效的首末时间（已折算 [offset:]），
// 与 ParseText 的 FirstStart/LastStart 一致。可调区间与越界判断必须用它，
// 否则文件带 [offset:500] 时按 raw 算区间会与用户看到的进度错位。
func EffectiveTimeRange(text string) (first, last float64, ok bool) {
	p := ParseText(text)
	if !p.HasTimeline {
		return 0, 0, false
	}
	return p.FirstStart, p.LastStart, true
}

// OffsetRange 返回整体偏移的可调区间（毫秒）。upperKnown=false 表示时长未知，
// 上界退化为接口入参上限，只能判断下界。
func OffsetRange(first, last, duration float64) (loMS, hiMS int, upperKnown bool) {
	loMS = int(math.Round(-first * 1000))
	if duration > 0 {
		// 与 OffsetFeasible 同一口径：上界包含时长估算容差，返回的可调区间
		// 必须真的覆盖所有判为可行的偏移值。
		hiMS = int(math.Round((duration - last + offsetSlackSec) * 1000))
		return loMS, hiMS, true
	}
	return loMS, maxOffsetMS, false
}

// OffsetFeasible 判断整体偏移 offsetMS 是否落在可调区间内，并回传区间本身。
func OffsetFeasible(first, last, duration float64, offsetMS int) (loMS, hiMS int, upperKnown, ok bool) {
	loMS, hiMS, upperKnown = OffsetRange(first, last, duration)
	off := float64(offsetMS) / 1000
	if first+off < -1e-6 {
		return loMS, hiMS, upperKnown, false
	}
	if duration > 0 && last+off > duration+offsetSlackSec {
		return loMS, hiMS, upperKnown, false
	}
	return loMS, hiMS, upperKnown, true
}

// FoldLRCOffset 把文件现有 [offset:] 加上本次增量一起折进每一行时间戳，
// 并删除 [offset:] 行。offsetMS 是「相对当前生效时间的增量」，不是绝对目标值。
func FoldLRCOffset(text string, offsetMS int) string {
	totalMS := LrcOffsetMS(text) + offsetMS
	// 折算后如果首句落到 0 之前，整体平移到首句为 0：绝不逐行钳零，否则多行
	// 会挤到同一时间点。正常接口会先经 OffsetFeasible 拦掉这种增量，这里兜底
	// 保护直接调用 FoldLRCOffset 的场景。
	if first, _, ok := RawTimeRange(text); ok && first+float64(totalMS)/1000.0 < 0 {
		totalMS = int(math.Round(-first * 1000))
	}
	eol := detectEOL(text)
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	for _, ln := range lines {
		if m := MetaTagRe.FindStringSubmatch(strings.TrimSpace(ln)); len(m) > 0 && strings.EqualFold(m[1], "offset") {
			continue
		}
		out = append(out, shiftTimeTags(ln, totalMS))
	}
	// 统一在 LF 上做控制符清理，最后还原源文件的换行风格。
	return strings.ReplaceAll(NormalizeText(strings.Join(out, "\n")), "\n", eol)
}

// offsetDigits 返回无损表示 offsetMS 所需的小数位数（0..3）。
// 源标签的小数位可能比偏移粒度的更少（如 [00:01] + 200ms），
// 直接按源精度输出会把偏移四舍五入掉，所以输出精度要取两者较大值。
func offsetDigits(offsetMS int) int {
	switch {
	case offsetMS%1000 == 0:
		return 0
	case offsetMS%100 == 0:
		return 1
	case offsetMS%10 == 0:
		return 2
	default:
		return 3
	}
}

// shiftTimeTags 只改时间标签，句尾标签、多标签行与正文原样保留。
func shiftTimeTags(ln string, offsetMS int) string {
	locs := timeTagRe.FindAllStringSubmatchIndex(ln, -1)
	if len(locs) == 0 {
		return ln
	}
	need := offsetDigits(offsetMS)
	var b strings.Builder
	prev := 0
	for _, loc := range locs {
		b.WriteString(ln[prev:loc[0]])
		at, precision, ok := parseTimeTagPrecision(ln, loc)
		if !ok {
			b.WriteString(ln[loc[0]:loc[1]])
		} else {
			digits := precision
			if need > digits {
				digits = need
			}
			v := math.Round((at+float64(offsetMS)/1000.0)*1000) / 1000
			if v < 0 {
				v = 0
			}
			b.WriteString("[" + fmtTimePrecision(v, digits) + "]")
		}
		prev = loc[1]
	}
	b.WriteString(ln[prev:])
	return b.String()
}

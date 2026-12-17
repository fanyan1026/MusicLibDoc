package core

// 整体偏移：偏移只有一个自由度（整体平移），所以「能不能调」可以 O(1) 判出来。
// 可调区间 = [-firstRaw, duration-lastRaw]：再往前首句落到 0 之前，再往后末句落到
// 歌尾之后，两种情况都会有歌词永远显示不出来。
//
// 写入方式：偏移直接折进每行时间戳，文件里不再保留 [offset:]。原因是车机/简易
// 播放器大多不认这个标签；保留标签等于让偏移只在支持标签的播放器里生效。

import (
	"math"
	"strings"
)

// offsetSlackSec 是上界的容差：时长多为按码率估算出来的，可能少算一秒左右，
// 卡在歌尾的行不该因为估算误差被判越界。
const offsetSlackSec = 0.5

// maxOffsetMS 与 /api/lrc/offset 的入参上限一致，时长未知时用它当上界。
const maxOffsetMS = 3600000

// RawTimeRange 返回全部时间标签的原始（未折算 [offset]）首末时间。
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

// OffsetRange 返回整体偏移的可调区间（毫秒）。upperKnown=false 表示时长未知，
// 上界退化为接口入参上限，只能判断下界。
func OffsetRange(first, last, duration float64) (loMS, hiMS int, upperKnown bool) {
	loMS = int(math.Round(-first * 1000))
	if duration > 0 {
		hiMS = int(math.Round((duration - last) * 1000))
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

// FoldLRCOffset 把整体偏移折进每一行时间戳，并删除 [offset:] 行。
func FoldLRCOffset(text string, offsetMS int) string {
	eol := detectEOL(text)
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	for _, ln := range lines {
		if m := metaTagRe.FindStringSubmatch(strings.TrimSpace(ln)); len(m) > 0 && strings.EqualFold(m[1], "offset") {
			continue
		}
		out = append(out, shiftTimeTags(ln, offsetMS))
	}
	// 统一在 LF 上做控制符清理，最后还原源文件的换行风格。
	return strings.ReplaceAll(NormalizeText(strings.Join(out, "\n")), "\n", eol)
}

// shiftTimeTags 只改时间标签，句尾标签、多标签行与正文原样保留。
func shiftTimeTags(ln string, offsetMS int) string {
	locs := timeTagRe.FindAllStringSubmatchIndex(ln, -1)
	if len(locs) == 0 {
		return ln
	}
	var b strings.Builder
	prev := 0
	for _, loc := range locs {
		b.WriteString(ln[prev:loc[0]])
		at, precision, ok := parseTimeTagPrecision(ln, loc)
		if !ok {
			b.WriteString(ln[loc[0]:loc[1]])
		} else {
			v := math.Round((at+float64(offsetMS)/1000.0)*1000) / 1000
			if v < 0 {
				v = 0
			}
			b.WriteString("[" + fmtTimePrecision(v, precision) + "]")
		}
		prev = loc[1]
	}
	b.WriteString(ln[prev:])
	return b.String()
}

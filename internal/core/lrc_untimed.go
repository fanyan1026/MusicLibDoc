package core

// LRC 解析里的无时间行与时间标签换算：平台官方双语译文、坏时间标签行
// 需要按所在位置保留下来，负 offset 则整体平移而不是逐行钳 0。

import (
	"math"
	"sort"
	"strconv"
	"strings"
)

// UntimedLine 保留没有时间标签的正文行（典型场景是平台官方双语里的译文行）。
// After 表示它跟在第几条 Entry 之后（0 表示在最前面），清理/重排时据此保持位置。
type UntimedLine struct {
	After int
	Text  string
}

type rawUntimedLine struct {
	after int
	text  string
}

// parseTextLines 逐行解析元信息与时间轴行，并把没有产出 Entry 的非空正文
// 记在它前面那条 Entry 后面（before 为当时已有 Entry 数）。
func parseTextLines(text string) (map[string]string, []string, []Entry, []rawUntimedLine, string) {
	meta := map[string]string{}
	metaOrder := []string{}
	entries := []Entry{}
	var rawUntimed []rawUntimedLine
	eol := detectEOL(text)
	// 先归一 CRLF/CR-only，再按 LF 切行；否则 CR-only 文件整份会被当成一行，
	// 同行的多个时间标签还会把全文重复挂到每条 Entry 上。
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	for _, ln := range strings.Split(text, "\n") {
		ln = strings.TrimSpace(ln)
		if m := MetaTagRe.FindStringSubmatch(ln); m != nil {
			key := strings.ToLower(m[1])
			if _, seen := meta[key]; !seen {
				metaOrder = append(metaOrder, key)
			}
			meta[key] = strings.TrimSpace(m[2])
			continue
		}
		before := len(entries)
		entries = parseTimedLine(entries, ln)
		// 没产出时间轴行的非空正文（官方译文行、或坏时间标签行）不能直接丢；
		// 但无时间轴的纯音乐占位、制作名单、广告/版权推广行应清理掉，
		// 否则「清理广告/整理制作名单」只扫 Entries，永远碰不到这些行。
		// 以「译文/譯文/translation:」开头的官方译文即使含广告词也保留。
		if len(entries) == before && ln != "" && keepUntimedLine(ln) {
			rawUntimed = append(rawUntimed, rawUntimedLine{after: before, text: ln})
		}
	}
	return meta, metaOrder, entries, rawUntimed, eol
}

// applyParsedOffset 把 [offset:] 折算进生效时间。
// 保留负的生效时间，不在这里逐行钳到 0：那会把多行歌词挤到同一时间点，
// 时间轴间距全部丢失；清理输出时再整体平移成非负时间。
func applyParsedOffset(entries []Entry, meta map[string]string) {
	off := 0
	if s := strings.TrimSpace(meta["offset"]); s != "" {
		if v, err := strconv.Atoi(s); err == nil {
			off = v
		}
	}
	if off == 0 {
		return
	}
	for i := range entries {
		entries[i].Start = math.Round((entries[i].Start+float64(off)/1000.0)*1000) / 1000
	}
}

// sortParsedEntries 稳定排序（同一时间戳的英中双语必须保持源文件顺序），
// 同时返回 oldIdx→newIdx 的位置映射，供无时间行跟随它前面的 Entry 移动。
func sortParsedEntries(entries []Entry) ([]Entry, []int) {
	order := make([]int, len(entries))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool { return entries[order[i]].Start < entries[order[j]].Start })
	sorted := make([]Entry, len(entries))
	newPos := make([]int, len(entries))
	for newIdx, oldIdx := range order {
		sorted[newIdx] = entries[oldIdx]
		newPos[oldIdx] = newIdx
	}
	return sorted, newPos
}

func mapUntimedLines(raw []rawUntimedLine, newPos []int) []UntimedLine {
	var untimed []UntimedLine
	for _, u := range raw {
		after := 0
		if u.after > 0 && len(newPos) > 0 {
			oldIdx := u.after - 1
			if oldIdx >= len(newPos) {
				oldIdx = len(newPos) - 1
			}
			after = newPos[oldIdx] + 1
		}
		untimed = append(untimed, UntimedLine{After: after, Text: u.text})
	}
	return untimed
}

// parseTimeTagPrecision 在解析时间的同时返回小数位数，供原样写回使用。
// 小数位为 0 时表示源标签没有小数部分（例如 [00:01]）。
func parseTimeTagPrecision(ln string, loc []int) (float64, int, bool) {
	mm, err := strconv.Atoi(ln[loc[2]:loc[3]])
	if err != nil || mm < 0 {
		return 0, 0, false
	}
	ss, err := strconv.Atoi(ln[loc[4]:loc[5]])
	if err != nil || ss < 0 || ss > 59 {
		return 0, 0, false
	}
	ms := 0
	precision := 0
	if loc[6] >= 0 {
		frac := ln[loc[6]:loc[7]]
		v, err := strconv.Atoi(frac)
		if err != nil {
			return 0, 0, false
		}
		precision = len(frac)
		switch len(frac) {
		case 1:
			ms = v * 100
		case 2:
			ms = v * 10
		default:
			ms = v
		}
	}
	return math.Round((float64(mm*60+ss)+float64(ms)/1000.0)*1000) / 1000, precision, true
}

// bucketUntimedByEntry 把无时间行按 After 分桶：After<=0 归 leading，
// After>0 挂到它前面那条 Entry 的尾部（越界时贴到最后一条，避免丢行）。
func bucketUntimedByEntry(untimed []UntimedLine, n int) (leading []string, trail map[int][]string) {
	trail = map[int][]string{}
	for _, u := range untimed {
		if u.Text == "" {
			continue
		}
		idx := u.After
		if idx <= 0 || n <= 0 {
			leading = append(leading, u.Text)
			continue
		}
		if idx > n {
			idx = n
		}
		trail[idx-1] = append(trail[idx-1], u.Text)
	}
	return leading, trail
}

// remapUntimed 在 Entry 被去重/过滤后，用 prefix[i]（原前 i 条里保留下来的数量）
// 重算无时间行的 After。
func remapUntimed(untimed []UntimedLine, prefix []int) []UntimedLine {
	if len(untimed) == 0 {
		return nil
	}
	n := len(prefix) - 1
	out := make([]UntimedLine, 0, len(untimed))
	for _, u := range untimed {
		idx := u.After
		if idx < 0 {
			idx = 0
		}
		if idx > n {
			idx = n
		}
		out = append(out, UntimedLine{After: prefix[idx], Text: u.Text})
	}
	return out
}

// shiftEntriesNonNegative 返回把整体平移量补齐后的副本：负 offset 折算后
// 首句落在 0 之前时，整体平移到 0 起算并提升小数位，避免逐行钳 0 把间距压没。
func shiftEntriesNonNegative(entries []Entry) []Entry {
	if len(entries) == 0 {
		return entries
	}
	minStart := entries[0].Start
	for _, e := range entries[1:] {
		if e.Start < minStart {
			minStart = e.Start
		}
	}
	if minStart >= 0 {
		return entries
	}
	shift := -minStart
	digits := offsetDigits(int(math.Round(shift * 1000)))
	out := make([]Entry, len(entries))
	copy(out, entries)
	for i := range out {
		out[i].Start = math.Round((out[i].Start+shift)*1000) / 1000
		if out[i].Precision < digits {
			out[i].Precision = digits
		}
	}
	return out
}

package media

import (
	"strconv"
	"strings"
)

// tagTrackDisc 表示标签里的“编号/总数”二元组；total=0 表示未写总数。
// 各音频格式对前导零、空格和总数 0 的处理不同，写入与回读校验统一按这个
// 领域结构比较，避免把格式自身的规范化误判成写失败。
type tagTrackDisc struct {
	number int
	total  int
}

func parseTagTrackDisc(raw string) (tagTrackDisc, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return tagTrackDisc{}, false
	}
	parts := strings.Split(s, "/")
	if len(parts) > 2 {
		return tagTrackDisc{}, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil || n <= 0 {
		return tagTrackDisc{}, false
	}
	out := tagTrackDisc{number: n}
	if len(parts) == 2 {
		ts := strings.TrimSpace(parts[1])
		if ts != "" {
			total, err := strconv.Atoi(ts)
			if err != nil || total < 0 {
				return tagTrackDisc{}, false
			}
			out.total = total
		}
	}
	return out, true
}

// canonicalTagTrackDisc 把可解析的编号规范成 "n" 或 "n/total"；带 "/0"、
// 前导零或斜杠两侧空格的值会被归一，无法解析的输入原样保留由现有写入校验处理。
func canonicalTagTrackDisc(raw string) string {
	td, ok := parseTagTrackDisc(raw)
	if !ok {
		return strings.TrimSpace(raw)
	}
	if td.total > 0 {
		return strconv.Itoa(td.number) + "/" + strconv.Itoa(td.total)
	}
	return strconv.Itoa(td.number)
}

// tagTrackDiscMatches 按“编号必须一致、写入带总数时回读总数必须一致”比较。
// 写入不带总数时允许回读保留文件原有总数（WAV/APE 的编号与总数分开存储），
// 避免只改编号被误判为写失败。
func tagTrackDiscMatches(want, got string) bool {
	w, wok := parseTagTrackDisc(want)
	g, gok := parseTagTrackDisc(got)
	if wok && gok {
		if w.number != g.number {
			return false
		}
		return w.total == 0 || w.total == g.total
	}
	return strings.TrimSpace(want) == strings.TrimSpace(got)
}

// combineVorbisNumber 把 VorbisComment 分开存储的编号与总数合并成 "编号/总数"。
// 编号本身已带 "/" 时不再追加；总数为空或非正数时只返回编号。
func combineVorbisNumber(number, total string) string {
	number = strings.TrimSpace(number)
	if number == "" || strings.Contains(number, "/") {
		return number
	}
	total = strings.TrimSpace(total)
	if total == "" {
		return number
	}
	td, ok := parseTagTrackDisc(number + "/" + total)
	if !ok || td.total <= 0 {
		return number
	}
	return strconv.Itoa(td.number) + "/" + strconv.Itoa(td.total)
}

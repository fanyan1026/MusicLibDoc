// Package cue 解析 CUE 分轨表、标签与分轨标记。
package cue

// CUE 表解析与整轨分割。
//
// 只做两件事：读 .cue 算出每轨的起止时间；用 ffmpeg 按时间切出独立文件。
// 不删源文件、不改源标签，切出来的文件落在「待整理」目录，
// 随后由「预览整理」按标签算目标路径入库——分割与入库是两件事。

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
)

// Track 是 cue 里的一轨。
type Track struct {
	No       int
	Title    string
	Artist   string
	Start    float64 // 秒
	End      float64 // 秒；最后一轨为 0（由整轨总时长补）
	Duration float64
	// indexed 记录这一轨是否真的读到 INDEX 01。缺 INDEX 的轨 Start 默认 0，
	// 直接拿去切会从文件开头重切一遍，和上一轨完全重叠。
	indexed bool
}

// Group 是一个 FILE 行及其后面挂的若干 TRACK。
//
// 大多数 cue 只有一个 FILE（整轨），但也有「一轨一个文件」的多 FILE 写法；
// 后者不需要分割，只需要按 cue 的元数据补标签、改名。
type Group struct {
	File  string
	Start int // 在 Sheet.Tracks 里的起始下标
	Count int
}

// Sheet 是一张 cue 表。
type Sheet struct {
	Album  string
	Artist string
	Genre  string
	Date   string
	File   string // 第一个 FILE 行写的文件名（单 FILE 时就是整轨名）
	Tracks []Track
	Groups []Group
}

// MultiFile 表示 cue 里有多个 FILE 行（典型是「一轨一个文件」）。
func (sh *Sheet) MultiFile() bool {
	return sh != nil && len(sh.Groups) > 1
}

// OneTrackPerFile 表示「一轨一个文件」：每组的轨数都是 1。
// 只有这种 cue 才适合「只补标签不改结构」；如果有 FILE 挂多轨，还得按组切。
// 单曲 cue（1 个 FILE + 1 个 TRACK）同样属于这一类：它不需要 ffmpeg 重切
// 一份副本，补完标签改名即可。
func (sh *Sheet) OneTrackPerFile() bool {
	if sh == nil || len(sh.Tracks) == 0 {
		return false
	}
	if len(sh.Groups) == 0 {
		return len(sh.Tracks) == 1
	}
	for _, g := range sh.Groups {
		if g.Count != 1 {
			return false
		}
	}
	return true
}

// GroupAudio 返回第 i 个组的音频文件名；没有分组信息时退回 Sheet.File。
func (sh *Sheet) GroupAudio(i int) string {
	if sh == nil {
		return ""
	}
	if i >= 0 && i < len(sh.Groups) && sh.Groups[i].File != "" {
		return sh.Groups[i].File
	}
	return sh.File
}

// maxCueFileBytes 是单个 CUE 表读取上限（2 MiB）。CUE 只是文本索引，
// 异常大文件通常意味着路径误指或文件损坏，不应整份读入内存。
const maxCueFileBytes int64 = 2 << 20

// ParseFile 读并解析一个 cue 文件。cue 常见 GBK 编码，先按 UTF-8 解，
// 解不动再按 GBK 解——中文歌的 cue 十有八九是 GBK。
func ParseFile(path string) (*Sheet, error) {
	b, err := core.ReadFileLimit(path, maxCueFileBytes)
	if err != nil {
		return nil, err
	}
	return Parse(decodeText(b))
}

func decodeText(b []byte) string {
	// UTF-8/UTF-16 BOM 与无 BOM 的 UTF-16 先处理：UTF-16 文本里大量 0 字节
	// 会被单字节中文解码器当成合法 UTF-8（纯 ASCII）或解出乱码。
	if bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}) {
		b = b[3:]
	} else if bytes.HasPrefix(b, []byte{0xFF, 0xFE}) {
		return core.DecodeUTF16(b[2:], true)
	} else if bytes.HasPrefix(b, []byte{0xFE, 0xFF}) {
		return core.DecodeUTF16(b[2:], false)
	} else if s, ok := decodeUTF16NoBOM(b); ok {
		return s
	}
	if utf8.Valid(b) {
		return string(b)
	}
	// 老中文 cue 常见 GB18030 或 Big5（港澳台唱片）。GB18030 几乎能“成功”
	// 解任何字节，先按固定顺序取第一个成功会让 Big5 永远不可达；这里用与
	// 歌词相同的质量评分二选一，避免繁体 cue 解成一屏生僻字。
	info := core.DetectEncoding(b)
	if info.Encoding == "gb18030" || info.Encoding == "big5" {
		return info.Text
	}
	// 兜底走原始顺序，至少能读出结构。
	for _, dec := range []*encoding.Decoder{
		simplifiedchinese.GB18030.NewDecoder(),
		traditionalchinese.Big5.NewDecoder(),
	} {
		if s, err := dec.String(string(b)); err == nil && s != "" {
			return s
		}
	}
	return string(b)
}

// decodeUTF16NoBOM 识别没有 BOM 的 UTF-16 cue。cue 一定含 TRACK/FILE/INDEX
// 等 ASCII 关键字，UTF-16 编码下对应字节一半是 0；结合关键字校验避免把
// 恰好偶数长度且有连续 0 的 GB18030 文本误判。
func decodeUTF16NoBOM(b []byte) (string, bool) {
	if len(b) < 8 || len(b)%2 != 0 {
		return "", false
	}
	pairs := len(b) / 2
	for _, little := range []bool{true, false} {
		zeros := 0
		for i := 0; i+1 < len(b); i += 2 {
			if (little && b[i+1] == 0) || (!little && b[i] == 0) {
				zeros++
			}
		}
		if zeros*4 < pairs {
			continue
		}
		text := core.DecodeUTF16(b, little)
		if strings.ContainsRune(text, '\ufffd') {
			continue
		}
		up := strings.ToUpper(text)
		if strings.Contains(up, "TRACK") || strings.Contains(up, "FILE") || strings.Contains(up, "INDEX") {
			return text, true
		}
	}
	return "", false
}

// cueParser 是逐行解析 cue 的状态：当前正在填充的轨与整张表。
type cueParser struct {
	sh  *Sheet
	cur *Track
}

// Parse 解析 cue 文本。坏行直接跳过：一张几百行的 cue 里有一行写错，
// 不该让整张专辑都切不出来。
func Parse(text string) (*Sheet, error) {
	p := &cueParser{sh: &Sheet{}}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	for _, raw := range strings.Split(text, "\n") {
		p.line(strings.TrimSpace(raw))
	}
	if len(p.sh.Tracks) == 0 {
		return nil, errors.New("cue 里没有 TRACK，可能不是 cue 文件")
	}
	p.fillGroupCounts()
	p.fillTimeline()
	return p.sh, nil
}

// line 解析一行：REM 与字段行分开处理，未知字段直接忽略。
func (p *cueParser) line(line string) {
	if line == "" {
		return
	}
	up := strings.ToUpper(line)
	if strings.HasPrefix(up, "REM ") {
		p.rem(line)
		return
	}
	f := splitFields(line)
	if len(f) == 0 {
		return
	}
	switch strings.ToUpper(f[0]) {
	case "FILE":
		p.fileField(f)
	case "TRACK":
		p.trackField(f)
	case "TITLE":
		if len(f) >= 2 {
			if p.cur != nil {
				p.cur.Title = f[1]
			} else {
				p.sh.Album = f[1]
			}
		}
	case "PERFORMER":
		if len(f) >= 2 {
			if p.cur != nil {
				p.cur.Artist = f[1]
			} else {
				p.sh.Artist = f[1]
			}
		}
	case "GENRE":
		if len(f) >= 2 && p.sh.Genre == "" {
			p.sh.Genre = f[1]
		}
	case "DATE":
		if len(f) >= 2 && p.sh.Date == "" {
			p.sh.Date = f[1]
		}
	case "INDEX":
		p.indexField(f)
	}
}

// rem 处理 REM 行：REM GENRE / REM DATE 是常见写法，只填补空字段。
func (p *cueParser) rem(line string) {
	// REM 里也可能藏信息：REM GENRE / REM DATE 是常见写法。
	f := strings.Fields(strings.ToUpper(line))
	if len(f) < 2 {
		return
	}
	v, ok := remValue(line)
	if !ok {
		return
	}
	switch f[1] {
	case "GENRE":
		if p.sh.Genre == "" {
			p.sh.Genre = v
		}
	case "DATE":
		if p.sh.Date == "" {
			p.sh.Date = v
		}
	}
}

// fileField 开一个新组；首个 FILE 的名字同时记作整轨名。
func (p *cueParser) fileField(f []string) {
	if len(f) < 2 {
		return
	}
	if p.sh.File == "" {
		p.sh.File = f[1]
	}
	p.sh.Groups = append(p.sh.Groups, Group{File: f[1], Start: len(p.sh.Tracks)})
	// 新 FILE 开始，上一组里的 TRACK 上下文结束。
	p.cur = nil
}

// trackField 起一轨；没有 FILE 行的坏 cue 补一个空组兜底。
func (p *cueParser) trackField(f []string) {
	if len(f) < 2 {
		return
	}
	n, err := strconv.Atoi(strings.TrimSpace(f[1]))
	if err != nil {
		return
	}
	// 没有 FILE 行直接写 TRACK 的坏 cue：补一个空组兜底。
	if len(p.sh.Groups) == 0 {
		p.sh.Groups = append(p.sh.Groups, Group{})
	}
	p.sh.Tracks = append(p.sh.Tracks, Track{No: n})
	p.cur = &p.sh.Tracks[len(p.sh.Tracks)-1]
}

// indexField 只认 INDEX 01：那是这一轨真正开始的位置。
func (p *cueParser) indexField(f []string) {
	// INDEX 00 是预间隙（上一轨结束），INDEX 01 才是这一轨真正开始的位置。
	// 分割按 01 切，和大多数播放器一致；00 只用于完整保留间隙，这里不需要。
	if p.cur == nil || len(f) < 3 || strings.TrimSpace(f[1]) != "01" {
		return
	}
	v, ok := parseStamp(f[2])
	if !ok {
		// 时间戳格式非法（如 00:99:99）：不能按算出来的怪数字切，
		// 置为未读到 INDEX，让 ValidateTimeline 明确拒绝。
		p.cur.indexed = false
		return
	}
	p.cur.Start = v
	p.cur.indexed = true
}

// fillGroupCounts 补每组的轨数：下一组起点减本组起点，最后一组到末尾。
func (p *cueParser) fillGroupCounts() {
	for i := range p.sh.Groups {
		end := len(p.sh.Tracks)
		if i+1 < len(p.sh.Groups) {
			end = p.sh.Groups[i+1].Start
		}
		if end > p.sh.Groups[i].Start {
			p.sh.Groups[i].Count = end - p.sh.Groups[i].Start
		}
	}
}

// fillTimeline 算每轨终点与时长：同一组里的下一轨起点，最后一轨留 0。
func (p *cueParser) fillTimeline() {
	// 多 FILE 时跨文件不能拿下一轨起点当终点——那是另一个文件里的时间。
	for _, g := range p.sh.Groups {
		for i := g.Start; i < g.Start+g.Count && i < len(p.sh.Tracks); i++ {
			if i+1 < g.Start+g.Count && i+1 < len(p.sh.Tracks) {
				p.sh.Tracks[i].End = p.sh.Tracks[i+1].Start
			}
		}
	}
	for i := range p.sh.Tracks {
		if p.sh.Tracks[i].End > p.sh.Tracks[i].Start {
			p.sh.Tracks[i].Duration = p.sh.Tracks[i].End - p.sh.Tracks[i].Start
		}
	}
}

// ValidateTimeline 检查要分割的组时间轴是否可用于切分。
//
// 只在「一组里有多个轨」时要求 INDEX 01 齐全且严格递增：这种组只有一个音频，
// 每轨的起点都必须写清楚，否则缺 INDEX 的轨会从 0 秒重新切一遍，和上一轨重叠。
// 多 FILE 的一轨一文件写法（TagAndRename 用的那种）本来就不需要 INDEX，不校验。
func (sh *Sheet) ValidateTimeline() error {
	if sh == nil {
		return errors.New("cue 为空")
	}
	groups := sh.Groups
	if len(groups) == 0 {
		groups = []Group{{File: sh.File, Start: 0, Count: len(sh.Tracks)}}
	}
	for _, g := range groups {
		if g.Count <= 1 {
			continue
		}
		prev := -1.0
		for i := g.Start; i < g.Start+g.Count && i < len(sh.Tracks); i++ {
			t := sh.Tracks[i]
			if !t.indexed {
				return fmt.Errorf("第 %d 轨缺少 INDEX 01，时间轴无法确定；切分会与上一轨重叠，已拒绝", t.No)
			}
			if t.Start < 0 {
				return fmt.Errorf("第 %d 轨起点为负（%v），时间轴异常", t.No, t.Start)
			}
			if prev >= 0 && t.Start <= prev {
				return fmt.Errorf("第 %d 轨起点 %.2f 秒未晚于上一轨（%.2f 秒），时间轴非递增，已拒绝切分",
					t.No, t.Start, prev)
			}
			prev = t.Start
		}
	}
	return nil
}

// remValue 取 REM 行后面的值（去掉引号）。
func remValue(line string) (string, bool) {
	rest := strings.TrimSpace(line[4:])
	i := strings.IndexAny(rest, " \t")
	if i < 0 {
		return "", false
	}
	return unquote(strings.TrimSpace(rest[i:])), true
}

// splitFields 按空白切字段，但引号里的空格不切。
func splitFields(line string) []string {
	var out []string
	var b strings.Builder
	inQuote := false
	for _, r := range line {
		switch {
		case r == '"':
			inQuote = !inQuote
			b.WriteRune(r)
		case !inQuote && (r == ' ' || r == '\t'):
			if b.Len() > 0 {
				out = append(out, unquote(b.String()))
				b.Reset()
			}
		default:
			b.WriteRune(r)
		}
	}
	if b.Len() > 0 {
		out = append(out, unquote(b.String()))
	}
	return out
}

func unquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return s[1 : len(s)-1]
	}
	return s
}

// parseStamp 解析 "mm:ss:ff"（ff 是 1/75 秒的帧）。也接受 "mm:ss"。
// 第二个返回值表示格式是否合法：mm:ss 之外，ss 必须 <=59、ff 必须 <=74，
// 否则按「没读到 INDEX」处理，交给 ValidateTimeline 报错，绝不按错时间切。
func parseStamp(s string) (float64, bool) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, false
	}
	mm, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	ss, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || mm < 0 || ss < 0 || ss > 59 {
		return 0, false
	}
	sec := float64(mm*60 + ss)
	if len(parts) == 3 {
		ff, err := strconv.Atoi(strings.TrimSpace(parts[2]))
		if err != nil || ff < 0 || ff > 74 {
			return 0, false
		}
		sec += float64(ff) / 75.0
	}
	return sec, true
}

// Package lyrics 是歌词文件与 LRC 摘要的纯领域逻辑：读取/编码识别、解析摘要、
// 坏行统计、原文预览和同时间戳双语合并。这里不写库、不写 HTTP 响应。
package lyrics

import (
	"io"
	"os"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// MaxDocumentBytes 是歌词文件读取上限（8 MiB）；误指大文件时直接按读取失败处理。
const MaxDocumentBytes int64 = core.MaxLyricFileBytes

// Document 是一份歌词文件解码后的结果。
type Document struct {
	Path         string
	Text         string
	Encoding     string
	NeedsConvert bool
}

// Read 读取并识别歌词编码；文件不存在/读不了/超过大小上限时返回带 Path 的空文档。
func Read(path string) Document {
	if strings.TrimSpace(path) == "" {
		return Document{}
	}
	f, err := os.Open(path) // #nosec G304 -- path 由调用方校验音乐目录边界
	if err != nil {
		return Document{Path: path}
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || st.Size() > MaxDocumentBytes {
		return Document{Path: path}
	}
	raw, err := io.ReadAll(io.LimitReader(f, MaxDocumentBytes+1))
	if err != nil || int64(len(raw)) > MaxDocumentBytes {
		return Document{Path: path}
	}
	return FromBytes(path, raw)
}

// FromBytes 对已读入的歌词字节做编码识别。
func FromBytes(path string, raw []byte) Document {
	info := core.DetectEncoding(raw)
	return Document{Path: path, Text: info.Text, Encoding: info.Encoding, NeedsConvert: info.NeedsConvert}
}

// LineCount 返回解析出的有效歌词行数。
func LineCount(text string) int {
	return len(core.ParseText(text).Entries)
}

// OffsetRange 是可整体偏移的毫秒区间。
type OffsetRange struct {
	MinMS    int
	MaxMS    int
	MaxKnown bool
}

// PlayLine 是播放器/编辑器使用的一行歌词：时间戳（秒）与文本。
type PlayLine struct {
	T    float64 `json:"t"`
	Text string  `json:"text"`
}

// BadLineSample 是坏行样例：行号从 1 开始。
type BadLineSample struct {
	Line int    `json:"line"`
	Text string `json:"text"`
}

// Summary 是播放器/编辑器需要的 LRC 摘要。
type Summary struct {
	Lines       []PlayLine
	Plain       []PlayLine
	LineCount   int
	Encoding    string
	Raw         string
	Bilingual   int
	Meta        map[string]string
	Duration    float64
	OffsetRange OffsetRange
}

// Summarize 把文本解析成播放器需要的行、原文预览、元信息和可调区间。
func Summarize(doc Document, duration float64) Summary {
	parsed := core.ParseText(doc.Text)
	plain := make([]PlayLine, 0, len(parsed.Entries))
	for _, e := range parsed.Entries {
		plain = append(plain, PlayLine{T: e.Start, Text: e.Text})
	}
	lines := MergeSameTimeForPlay(parsed.Entries)
	meta := make(map[string]string, len(parsed.Meta))
	for k, v := range parsed.Meta {
		meta[k] = v
	}
	rng := OffsetRange{MinMS: -3600000, MaxMS: 3600000}
	if parsed.HasTimeline {
		lo, hi, known := core.OffsetRange(parsed.FirstStart, parsed.LastStart, duration)
		rng = OffsetRange{MinMS: lo, MaxMS: hi, MaxKnown: known}
	}
	return Summary{
		Lines: lines, Plain: plain, LineCount: len(parsed.Entries),
		Encoding: doc.Encoding, Raw: RawPreview(doc.Text, 3000),
		Bilingual: BilingualCount(lines), Meta: meta, Duration: duration,
		OffsetRange: rng,
	}
}

// BadLineStats 统计含替换字符（U+FFFD）的行数，并保留前 maxSamples 条样例。
func BadLineStats(text string, maxSamples int) (int, []BadLineSample) {
	bad := 0
	var samples []BadLineSample
	for i, ln := range strings.Split(text, "\n") {
		if !strings.ContainsRune(ln, '\ufffd') {
			continue
		}
		bad++
		if maxSamples > 0 && len(samples) < maxSamples {
			samples = append(samples, BadLineSample{Line: i + 1, Text: ln})
		}
	}
	return bad, samples
}

// RawPreview 返回原文前 maxRunes 个字符，避免大歌词撑爆响应。
func RawPreview(text string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	if len(text) <= maxRunes {
		return text
	}
	count := 0
	for i := range text {
		if count == maxRunes {
			return text[:i]
		}
		count++
	}
	return text
}

// BilingualCount 统计合并后的双语行数量。
func BilingualCount(lines []PlayLine) int {
	n := 0
	for _, l := range lines {
		if strings.Contains(l.Text, "\n") {
			n++
		}
	}
	return n
}

// MergeSameTimeForPlay 把同一时间戳的连续多行并成一条多行文本（英文在上、中文在下，
// 三语时按原顺序全部并入），避免第三行同时间戳歌词被拆成单独一行。
func MergeSameTimeForPlay(entries []core.Entry) []PlayLine {
	var out []PlayLine
	for i := 0; i < len(entries); {
		e := entries[i]
		texts := []string{e.Text}
		j := i + 1
		for j < len(entries) && entries[j].Start == e.Start {
			texts = append(texts, entries[j].Text)
			j++
		}
		out = append(out, PlayLine{T: e.Start, Text: strings.Join(texts, "\n")})
		i = j
	}
	return out
}

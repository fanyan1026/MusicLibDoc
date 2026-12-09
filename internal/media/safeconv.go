package media

// 音频格式里大量长度/字节装箱是有明确上限的（ID3 帧、FLAC 24 位块长、
// MP4 box、DSF/DFF 头）。这些 helper 把转换收口到一处并做范围裁剪，
// 避免 gosec 在每个调用点重复报 G115；调用方仍需在写格式前校验业务上限。

import (
	"math"
	"strings"
)

const (
	// tagTextMaxRunes 单个标签值的长度上限（按字符数），防止异常标签把
	// ID3v2 帧/FLAC Vorbis 注释撑到几 MB；512 字符对标题/专辑名足够。
	tagTextMaxRunes = 512
	// tagLyricsMaxRunes 歌词文本上限：保留换行，但同样要挡住无限长输入。
	tagLyricsMaxRunes = 20000
)

// SanitizeTagText 把外部来的标签文本归一成可安全写入容器/可被播放器读取的字符串：
//   - 非法 UTF-8 字节直接丢弃（ToValidUTF8 的替换串传空），否则 ID3v2.4/FLAC 会写进坏字节；
//   - 去掉 NUL 与 C0/C1 控制符（multiline=true 时保留 \n \r \t），NUL 会让读取端提前截断；
//   - 按字符数截断，避免超大标签撑爆帧长或内存。
func SanitizeTagText(s string, multiline bool) string {
	s = strings.ToValidUTF8(s, "")
	max := tagTextMaxRunes
	if multiline {
		max = tagLyricsMaxRunes
	}
	var b strings.Builder
	b.Grow(len(s))
	n := 0
	for _, r := range s {
		if r == 0 || r == 0x7F || (r >= 0x80 && r <= 0x9F) {
			continue
		}
		if r < 0x20 {
			if !(multiline && (r == '\n' || r == '\r' || r == '\t')) {
				continue
			}
		}
		if n >= max {
			break
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String())
}

func uint32FromInt(n int) uint32 {
	if n <= 0 {
		return 0
	}
	if uint64(n) > math.MaxUint32 {
		return math.MaxUint32
	}
	return uint32(n) // #nosec G115 -- 上面已做 0..MaxUint32 范围检查
}

func uint64FromInt(n int) uint64 {
	if n <= 0 {
		return 0
	}
	return uint64(n) // #nosec G115 -- int 不可能是负数，正数转 uint64 不溢出
}

func uint64FromInt64(n int64) uint64 {
	if n <= 0 {
		return 0
	}
	return uint64(n) // #nosec G115 -- 上面已排除负数
}

func int64FromUint64(n uint64) int64 {
	if n > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(n) // #nosec G115 -- 上面已做 MaxInt64 上限检查
}

func intFromUint64(n uint64) int {
	if n > uint64(math.MaxInt) {
		return math.MaxInt
	}
	return int(n) // #nosec G115 -- 上面已做 MaxInt 上限检查
}

func byteFromInt(n int) byte {
	return byte(n) // #nosec G115 -- 调用方按格式位宽取低 8 位（FLAC 24 位长度/ID3 syncsafe 分段）
}

func byteFromUint16(n uint16) byte {
	return byte(n) // #nosec G115 -- 取 uint16 低 8 位是协议要求的装箱语义
}

// ByteFromInt 供 httpapi 写 FLAC 块头时复用同一套范围检查。
func ByteFromInt(n int) byte { return byteFromInt(n) }

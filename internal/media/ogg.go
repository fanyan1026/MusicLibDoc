package media

// Ogg 容器（Vorbis / Opus）的标签读取。
//
// 容器结构：每页 27 字节固定头（"OggS"、版本、headerType、granule position、
// 流序号、页序号、CRC、段数），随后是段表，段表长度之和即页数据长度。
// 同一逻辑流的前两个包分别是：
//   Opus   : "OpusHead"（规格） + "OpusTags"（VorbisComment）
//   Vorbis : "\x01vorbis"（规格） + "\x03vorbis"（VorbisComment）
// 这里只认第一个音频逻辑流；chained/multiplexed 的其余流不处理（本应用的曲目
// 都是单流文件）。时长用文件尾最后一个页的 granule position 计算。

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"strings"
)

const (
	oggHeadSize   = 27
	oggHeaderScan = 128 << 10 // 头部扫描窗口初值；不够时 ReadOgg 会按需翻倍
	oggTailScan   = 64 << 10
	// 单曲时长上限（秒）：超过 24 小时的 Ogg granule 视为容器损坏，
	// 不把天文数字写进 duration。
	maxPlausibleDuration = 24 * 3600.0
)

// ReadOgg 读取 .ogg / .opus 的规格与标签。采样率、声道取编码器头部，
// 时长取最后一个完整页的 granule position（Opus 固定 48kHz 计时）。
func ReadOgg(path string) (*AudioInfo, error) {
	f, err := os.Open(path) // #nosec G304 -- path 为已入库音频文件，API 层入口已做音乐根目录校验
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := st.Size()
	if size < oggHeadSize {
		return nil, errors.New("不是有效的 Ogg 文件")
	}

	// 头部窗口按需扩张：内嵌大封面时 OpusTags/Vorbis 注释包会跨很多页，
	// 从小初值按需翻倍读取，避免普通文件也先分配 4MB 大缓冲；最多扩到 32MB 或文件长度。
	const oggHeaderScanMax = 32 << 20
	headLen := size
	if headLen > oggHeaderScan {
		headLen = oggHeaderScan
	}
	var head []byte
	var packets [][]byte
	for {
		head = make([]byte, headLen)
		if _, err := f.ReadAt(head, 0); err != nil && err != io.EOF {
			return nil, err
		}
		packets = oggPackets(head, 2)
		if len(packets) >= 2 || headLen >= size || headLen >= oggHeaderScanMax {
			break
		}
		next := headLen * 2
		if next > size {
			next = size
		}
		if next > oggHeaderScanMax {
			next = oggHeaderScanMax
		}
		if next <= headLen {
			break
		}
		headLen = next
	}
	if len(packets) < 2 {
		return nil, errors.New("ogg 头部包不完整")
	}

	info := &AudioInfo{Path: path, Format: "ogg", Size: size, MTime: st.ModTime().Unix()}
	first := packets[0]

	switch {
	case len(first) >= 8 && string(first[:8]) == "OpusHead":
		info.Codec = "opus"
		if len(first) >= 19 {
			info.Channels = int(first[9])
			// Opus 解码输出恒为 48kHz；input sample rate 只是原始来源的提示。
			info.Rate = 48000
		}
	case len(first) >= 30 && string(first[:7]) == "\x01vorbis":
		info.Codec = "vorbis"
		info.Channels = int(first[11])
		info.Rate = int(binary.LittleEndian.Uint32(first[12:16]))
	default:
		return nil, errors.New("不是 Vorbis/Opus 编码的 Ogg 文件")
	}

	// 注释包前缀长度：OpusTags 8 字节，Vorbis 头 7 字节
	var comments []Comment
	second := packets[1]
	if len(second) >= 8 && string(second[:8]) == "OpusTags" {
		comments = ParseVorbis(second[8:])
	} else if len(second) >= 7 && string(second[:7]) == "\x03vorbis" {
		comments = ParseVorbis(second[7:])
	}
	info.Comments = comments
	applyVorbisComments(info, comments)

	if dur := oggDuration(f, size, info.Rate, info.Codec == "opus"); dur > 0 {
		info.Duration = dur
	}
	return info, nil
}

// oggPackets 从页流里组装前 limit 个完整包。页不完整（文件被截断或窗口不够）
// 时停止，已经组装好的包照原样返回，由调用方判断够不够用。
func oggPackets(buf []byte, limit int) [][]byte {
	var packets [][]byte
	var cur []byte
	pos := 0
	for len(packets) < limit && pos+oggHeadSize <= len(buf) {
		if string(buf[pos:pos+4]) != "OggS" {
			break
		}
		nseg := int(buf[pos+oggHeadSize-1])
		if pos+oggHeadSize+nseg > len(buf) {
			break
		}
		segs := buf[pos+oggHeadSize : pos+oggHeadSize+nseg]
		bodyStart := pos + oggHeadSize + nseg
		bodyLen := 0
		for _, s := range segs {
			bodyLen += int(s)
		}
		if bodyStart+bodyLen > len(buf) {
			break
		}
		body := buf[bodyStart : bodyStart+bodyLen]

		// 上一页的包在本页继续时头部有 continued 标记；没有则丢弃残留半包。
		if buf[pos+5]&0x01 == 0 && len(cur) > 0 {
			cur = nil
		}
		off := 0
		for _, s := range segs {
			cur = append(cur, body[off:off+int(s)]...)
			off += int(s)
			if int(s) < 255 {
				packets = append(packets, cur)
				cur = nil
				if len(packets) >= limit {
					break
				}
			}
		}
		pos = bodyStart + bodyLen
	}
	return packets
}

// oggDuration 读文件尾窗口，从后往前找最后一个有效页的 granule position。
// Opus 的 granule 以 48kHz 计；Vorbis 用流自身的采样率。
func oggDuration(f *os.File, size int64, rate int, opus bool) float64 {
	if size <= 0 || rate <= 0 {
		return 0
	}
	tailLen := int64(oggTailScan)
	if size < tailLen {
		tailLen = size
	}
	tail := make([]byte, tailLen)
	if _, err := f.ReadAt(tail, size-tailLen); err != nil && err != io.EOF {
		return 0
	}
	for i := len(tail) - oggHeadSize; i >= 0; i-- {
		if string(tail[i:i+4]) != "OggS" {
			continue
		}
		// 只认合法的页头：version 必须为 0，段表长度要能落在缓冲区内。
		// 音频数据里偶然出现「OggS」+ 合理 granule 时不能当尾页。
		if tail[i+4] != 0 || i+oggHeadSize > len(tail) {
			continue
		}
		segs := int(tail[i+26])
		if i+oggHeadSize+segs > len(tail) {
			continue
		}
		raw := binary.LittleEndian.Uint64(tail[i+6 : i+14])
		// Ogg granule 是有符号 64 位，-1 是「本页没有可定格的样本」的哨兵值。
		// 全 1 按无符号读会变成 9.2e18，再被钳到 MaxInt64 就得到 1.9e14 秒的
		// 天文数字时长，歌词时间轴判断会跟着全错。
		if raw == 0 || raw >= uint64(1)<<63 {
			continue
		}
		granule := int64(raw) // #nosec G115 -- 上面已排除 >= 2^63
		if granule <= 0 {
			continue
		}
		den := float64(rate)
		if opus {
			den = 48000
		}
		dur := float64(granule) / den
		// 再按「文件再大也不可能播这么久」兜一层：单页 granule 异常时宁可
		// 认为未知（0），也不要写进一个毁掉体检/歌词判断的数字。
		if dur > maxPlausibleDuration {
			continue
		}
		return dur
	}
	return 0
}

// applyVorbisComments 把 VorbisComment 映射到 AudioInfo：字段、歌词、封面。
// FLAC 与 Ogg 共用同一套注释结构，映射规则集中在这里，避免两边口径漂移。
func applyVorbisComments(info *AudioInfo, comments []Comment) {
	var track, trackTotal, disc, discTotal string
	for _, c := range comments {
		switch strings.ToUpper(c.Key) {
		case "TITLE":
			info.Title = c.Value
		case "ARTIST":
			info.Artist = c.Value
		case "ALBUMARTIST", "ALBUM ARTIST", "ALBUM_ARTIST":
			if info.AlbumArtist == "" {
				info.AlbumArtist = c.Value
			}
		case "ALBUM":
			info.Album = c.Value
		case "TRACKNUMBER":
			track = c.Value
		case "TRACKTOTAL", "TOTALTRACKS":
			trackTotal = c.Value
		case "DISCNUMBER", "DISC":
			disc = c.Value
		case "DISCTOTAL", "TOTALDISCS":
			discTotal = c.Value
		case "DATE", "YEAR":
			info.Year = c.Value
		case "GENRE":
			info.Genre = c.Value
		case "METADATA_BLOCK_PICTURE":
			// Ogg 没有独立的 picture 块，封面以 base64 编码的 FLAC 结构存在注释里。
			if info.Cover != nil {
				continue
			}
			raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(c.Value))
			if err != nil {
				continue
			}
			if pic := ParsePicture(raw); pic != nil && len(pic.Data) > 0 {
				info.Cover = pic.Data
			}
		}
		if IsLyricField(c.Key) && strings.TrimSpace(c.Value) != "" {
			info.Lyrics = append(info.Lyrics, InlineLyric{Key: c.Key, Text: c.Value})
		}
	}
	if track != "" {
		info.Track = combineVorbisNumber(track, trackTotal)
	}
	if disc != "" {
		info.Disc = combineVorbisNumber(disc, discTotal)
	}
	sortLyrics(info)
}

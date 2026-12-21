// Package media 读写音频容器标签、封面与基础音频信息。
package media

// WMA（ASF 容器）标签读取。
//
// ASF 是「GUID + 长度」组成的对象树：文件头是 Header Object，其下依次挂
// File Properties（时长）、Stream Properties（音频规格）、Content Description
// （标题/作者）、Extended Content Description（专辑/曲号/封面/歌词等键值对）。
// 文本一律 UTF-16LE。这里只读头部对象区，不碰数据包。

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

const (
	asfPrologue    = 30 // GUID(16) + Size(8) + NumObjects(4) + Reserved2
	asfMinObject   = 24 // GUID(16) + Size(8)
	asfMaxHeader   = 64 << 20
	asfPlay100ns   = 1e7
	asfStreamProps = 54 // Stream Properties 固定段长度（含类型与两处长度字段）
)

var (
	guidASFHeader     = [16]byte{0x30, 0x26, 0xB2, 0x75, 0x8E, 0x66, 0xCF, 0x11, 0xA6, 0xD9, 0x00, 0xAA, 0x00, 0x62, 0xCE, 0x6C}
	guidFileProps     = [16]byte{0xA1, 0xDC, 0xAB, 0x8C, 0x47, 0xA9, 0xCF, 0x11, 0x8E, 0xE4, 0x00, 0xC0, 0x0C, 0x20, 0x53, 0x65}
	guidStreamProps   = [16]byte{0x91, 0x07, 0xDC, 0xB7, 0xB7, 0xA9, 0xCF, 0x11, 0x8E, 0xE6, 0x00, 0xC0, 0x0C, 0x20, 0x53, 0x65}
	guidAudioMedia    = [16]byte{0x40, 0x9E, 0x69, 0xF8, 0x4D, 0x5B, 0xCF, 0x11, 0xA8, 0xFD, 0x00, 0x80, 0x5F, 0x5C, 0x44, 0x2B}
	guidContentDesc   = [16]byte{0x33, 0x26, 0xB2, 0x75, 0x8E, 0x66, 0xCF, 0x11, 0xA6, 0xD9, 0x00, 0xAA, 0x00, 0x62, 0xCE, 0x6C}
	guidExtContentDes = [16]byte{0x40, 0xA4, 0xD0, 0xD2, 0x07, 0xE3, 0xD2, 0x11, 0x97, 0xF0, 0x00, 0xA0, 0xC9, 0x5E, 0xA8, 0x50}
	guidHeaderExt     = [16]byte{0xB5, 0x03, 0xBF, 0x5F, 0x2E, 0xA9, 0xCF, 0x11, 0x8E, 0xE3, 0x00, 0xC0, 0x0C, 0x20, 0x53, 0x65}
	guidMetadata      = [16]byte{0xEA, 0xCB, 0xF8, 0xC5, 0xAF, 0x5B, 0x77, 0x48, 0x84, 0x67, 0xAA, 0x8C, 0x44, 0xFA, 0x4C, 0xCA}
	guidMetadataLib   = [16]byte{0x94, 0x1C, 0x23, 0x44, 0x98, 0x94, 0xD1, 0x49, 0xA1, 0x41, 0x1D, 0x13, 0x4E, 0x45, 0x70, 0x54}
)

// ReadWMA 读取 .wma 的规格与标签。
func ReadWMA(path string) (*AudioInfo, error) {
	f, err := os.Open(path) // #nosec G304 -- path 为已入库音频文件，API 层入口已做音乐根目录校验
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}

	prologue := make([]byte, asfPrologue)
	if _, err := io.ReadFull(f, prologue); err != nil {
		return nil, err
	}
	if [16]byte(prologue[:16]) != guidASFHeader {
		return nil, errors.New("不是 ASF/WMA 文件")
	}
	headerSize := int64FromUint64(binary.LittleEndian.Uint64(prologue[16:24]))
	if headerSize < asfPrologue || headerSize > asfMaxHeader {
		return nil, errors.New("ASF 头部长度异常")
	}
	body := make([]byte, headerSize-asfPrologue)
	if _, err := io.ReadFull(f, body); err != nil {
		return nil, err
	}

	info := &AudioInfo{Path: path, Format: "wma", Codec: "wma", Size: st.Size(), MTime: st.ModTime().Unix()}
	info.Duration = asfDuration(body)

	for pos := 0; pos+asfMinObject <= len(body); {
		objGUID := [16]byte(body[pos : pos+16])
		objSize := int64FromUint64(binary.LittleEndian.Uint64(body[pos+16 : pos+24]))
		if objSize < asfMinObject || objSize > int64(len(body)-pos) {
			break // 长度不自洽：停止解析，已读到的字段保留
		}
		data := body[pos+asfMinObject : pos+int(objSize)]
		switch objGUID {
		case guidContentDesc:
			asfContentDescription(data, info)
		case guidExtContentDes:
			asfExtendedContent(data, info)
		case guidStreamProps:
			asfStreamProperties(data, info)
		case guidHeaderExt:
			asfHeaderExtension(data, info)
		}
		pos += int(objSize)
	}
	sortLyrics(info)
	return info, nil
}

// asfDuration 从 File Properties 读播放时长（100ns 单位，减去 preroll 毫秒）。
func asfDuration(body []byte) float64 {
	// File Properties 通常紧跟头前导段，但按规范应遍历对象；这里统一走遍历。
	for pos := 0; pos+asfMinObject <= len(body); {
		objGUID := [16]byte(body[pos : pos+16])
		objSize := int64FromUint64(binary.LittleEndian.Uint64(body[pos+16 : pos+24]))
		if objSize < asfMinObject || objSize > int64(len(body)-pos) {
			return 0
		}
		if objGUID == guidFileProps {
			data := body[pos+asfMinObject : pos+int(objSize)]
			// FileID(16) FileSize(8) CreationDate(8) Packets(8) Play(8) Send(8) Preroll(8) ...
			if len(data) >= 80 {
				play := binary.LittleEndian.Uint64(data[40:48])
				preroll := binary.LittleEndian.Uint64(data[56:64])
				d := float64(play)/asfPlay100ns - float64(preroll)/1000
				if d > 0 {
					return d
				}
			}
			return 0
		}
		pos += int(objSize)
	}
	return 0
}

// asfStreamProperties 只关心音频流失的 WAVEFORMATEX：声道、采样率、位深。
func asfStreamProperties(data []byte, info *AudioInfo) {
	if len(data) < asfStreamProps {
		return
	}
	if [16]byte(data[:16]) != guidAudioMedia {
		return // 视频流/其他流
	}
	typeLen := int(binary.LittleEndian.Uint32(data[40:44]))
	start := asfStreamProps
	if typeLen < 16 || start+typeLen > len(data) {
		return
	}
	wf := data[start : start+typeLen]
	// wFormatTag(2) nChannels(2) nSamplesPerSec(4) nAvgBytesPerSec(4) nBlockAlign(2) wBitsPerSample(2)
	info.Channels = int(binary.LittleEndian.Uint16(wf[2:4]))
	if rate := binary.LittleEndian.Uint32(wf[4:8]); rate > 0 {
		info.Rate = int(rate)
	}
	if len(wf) >= 16 {
		info.Bits = int(binary.LittleEndian.Uint16(wf[14:16]))
	}
}

// asfContentDescription：五个长度字段 + 依序的 UTF-16LE 字符串。
func asfContentDescription(data []byte, info *AudioInfo) {
	if len(data) < 10 {
		return
	}
	names := []string{"title", "author", "copyright", "description", "rating"}
	lens := make([]int, 5)
	total := 10
	for i := 0; i < 5; i++ {
		lens[i] = int(binary.LittleEndian.Uint16(data[i*2 : i*2+2]))
		total += lens[i]
	}
	if total > len(data) {
		return
	}
	pos := 10
	vals := map[string]string{}
	for i, name := range names {
		vals[name] = asfUTF16(data[pos : pos+lens[i]])
		pos += lens[i]
	}
	if info.Title == "" {
		info.Title = vals["title"]
	}
	if info.Artist == "" {
		info.Artist = vals["author"]
	}
}

// asfExtendedContent：键值对表，覆盖专辑、专辑艺人、曲号、封面与歌词。
func asfExtendedContent(data []byte, info *AudioInfo) {
	if len(data) < 2 {
		return
	}
	count := int(binary.LittleEndian.Uint16(data[0:2]))
	pos := 2
	for i := 0; i < count && pos+4 <= len(data); i++ {
		nameLen := int(binary.LittleEndian.Uint16(data[pos : pos+2]))
		pos += 2
		if pos+nameLen+4 > len(data) {
			return
		}
		name := strings.ToUpper(strings.TrimSpace(asfUTF16(data[pos : pos+nameLen])))
		pos += nameLen
		valType := binary.LittleEndian.Uint16(data[pos : pos+2])
		valLen := int(binary.LittleEndian.Uint16(data[pos+2 : pos+4]))
		pos += 4
		if pos+valLen > len(data) {
			return
		}
		raw := data[pos : pos+valLen]
		pos += valLen

		switch valType {
		case 0: // Unicode 字符串
			if name == "WM/PICTURE" {
				// 有些写入器把 WM/PICTURE 写成字符串（valType 0）：内容是
				// Base64，或者直接是图片二进制。先按 UTF-16 取文本再解码。
				if cover := asfPictureString(asfUTF16(raw)); len(cover) > 0 {
					info.Cover = cover
					continue
				}
			}
			asfApplyString(name, asfUTF16(raw), info)
		case 1: // 字节数组：封面
			if name == "WM/PICTURE" {
				if cover := asfPicture(raw); len(cover) > 0 && cover != nil {
					info.Cover = cover
				}
			}
		case 3: // DWORD
			if valLen >= 4 {
				v := binary.LittleEndian.Uint32(raw[:4])
				switch name {
				case "WM/TRACKNUMBER":
					info.Track = itoa32(v)
				case "WM/TRACK":
					// WM/Track 是 0 基索引
					info.Track = itoa32(v + 1)
				}
			}
		}
	}
}

// asfHeaderExtension 解开 Header Extension Object：
// Reserved GUID(16) + Reserved(2) + DataSize(4) + 若干子对象。
// 很多 WMA 的 WM/Picture、WM/Lyrics 和多值字段只写在这里的 Metadata /
// Metadata Library 对象里，只看 Extended Content Description 会读不到。
func asfHeaderExtension(data []byte, info *AudioInfo) {
	if len(data) < 22 {
		return
	}
	size := int(binary.LittleEndian.Uint32(data[18:22]))
	body := data[22:]
	if size < 0 || size > len(body) {
		size = len(body) // 长度不自洽时按实际可读范围尽力解析
	}
	body = body[:size]
	for pos := 0; pos+asfMinObject <= len(body); {
		objGUID := [16]byte(body[pos : pos+16])
		objSize := int64FromUint64(binary.LittleEndian.Uint64(body[pos+16 : pos+24]))
		if objSize < asfMinObject || objSize > int64(len(body)-pos) {
			return
		}
		sub := body[pos+asfMinObject : pos+int(objSize)]
		switch objGUID {
		case guidMetadata, guidMetadataLib:
			asfMetadata(sub, info)
		}
		pos += int(objSize)
	}
}

// asfMetadata 解 Metadata / Metadata Library 对象：
// 记录数(2) + 每条 [语言(2) 流号(2) 名称长(2) 类型(2) 数据长(4) 名称 数据]。
// 与 Extended Content Description 共用同一套字段映射，避免两处口径漂移。
func asfMetadata(data []byte, info *AudioInfo) {
	if len(data) < 2 {
		return
	}
	count := int(binary.LittleEndian.Uint16(data[0:2]))
	pos := 2
	for i := 0; i < count && pos+12 <= len(data); i++ {
		nameLen := int(binary.LittleEndian.Uint16(data[pos+4 : pos+6]))
		valType := binary.LittleEndian.Uint16(data[pos+6 : pos+8])
		valLen := int(binary.LittleEndian.Uint32(data[pos+8 : pos+12]))
		pos += 12
		if pos+nameLen > len(data) || nameLen < 0 {
			return
		}
		name := strings.ToUpper(strings.TrimSpace(asfUTF16(data[pos : pos+nameLen])))
		pos += nameLen
		if valLen < 0 || pos+valLen > len(data) {
			return
		}
		raw := data[pos : pos+valLen]
		pos += valLen
		switch valType {
		case 0: // Unicode 字符串
			asfApplyString(name, asfUTF16(raw), info)
		case 5: // WORD
			if valLen >= 2 {
				asfApplyNumber(name, uint32(binary.LittleEndian.Uint16(raw[:2])), info)
			}
		case 1: // 字节数组：封面
			if name == "WM/PICTURE" {
				if cover := asfPicture(raw); len(cover) > 0 {
					info.Cover = cover
				}
			}
		case 2, 3: // BOOL / DWORD
			if valLen >= 4 {
				asfApplyNumber(name, binary.LittleEndian.Uint32(raw[:4]), info)
			}
		case 4: // QWORD：曲号等只取低 32 位足够
			if valLen >= 8 {
				asfApplyNumber(name, uint32(binary.LittleEndian.Uint32(raw[:4])), info)
			}
		}
	}
}

func asfApplyNumber(name string, v uint32, info *AudioInfo) {
	switch name {
	case "WM/TRACKNUMBER":
		info.Track = itoa32(v)
	case "WM/TRACK":
		// WM/Track 是 0 基索引
		info.Track = itoa32(v + 1)
	}
}

// asfApplyString 处理字符串型键值。
func asfApplyString(name, val string, info *AudioInfo) {
	val = strings.TrimSpace(val)
	if val == "" {
		return
	}
	switch name {
	case "TITLE":
		if info.Title == "" {
			info.Title = val
		}
	case "AUTHOR", "WM/ARTIST":
		if info.Artist == "" {
			info.Artist = val
		}
	case "WM/ALBUMTITLE":
		info.Album = val
	case "WM/ALBUMARTIST":
		if info.AlbumArtist == "" {
			info.AlbumArtist = val
		}
	case "WM/TRACKNUMBER", "WM/TRACK":
		if info.Track == "" {
			info.Track = val
		}
	case "WM/LYRICS":
		info.Lyrics = append(info.Lyrics, InlineLyric{Key: "WM/Lyrics", Text: val})
	}
}

// asfPicture 解出 WM/Picture：类型(1) 长度(4) mime(UTF16LE 零结尾) 描述(UTF16LE 零结尾) 数据。
// asfPictureString 处理 valType 0 的 WM/PICTURE：先试 Base64（标准写法），
// 解出来的内容既可能是完整的 PICTURE 结构，也可能直接就是图片字节。
func asfPictureString(s string) []byte {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) == 0 {
		return nil
	}
	if cover := asfPicture(b); len(cover) > 0 {
		return cover
	}
	if core.LooksLikeImage(b) {
		return b
	}
	return nil
}

func asfPicture(raw []byte) []byte {
	if len(raw) < 5 {
		return nil
	}
	dataLen := int(binary.LittleEndian.Uint32(raw[1:5]))
	pos := 5
	_, n := asfUTF16Z(raw[pos:])
	pos += n
	_, n = asfUTF16Z(raw[pos:])
	pos += n
	if dataLen <= 0 || pos+dataLen > len(raw) {
		return nil
	}
	return raw[pos : pos+dataLen]
}

func asfUTF16(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	return strings.Trim(core.DecodeUTF16(b, true), "\x00")
}

// asfUTF16Z 读到 0x0000 为止，返回文本与消耗的字节数。
func asfUTF16Z(b []byte) (string, int) {
	for i := 0; i+2 <= len(b); i += 2 {
		if b[i] == 0 && b[i+1] == 0 {
			return asfUTF16(b[:i]), i + 2
		}
	}
	return asfUTF16(b), len(b)
}

func itoa32(v uint32) string {
	if v == 0 {
		return ""
	}
	return strconv.Itoa(int(v))
}

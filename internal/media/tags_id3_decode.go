package media

// ID3 帧内容解码：文本/USLT/TXXX/SYLT 与 MP3 时长估算。
import (
	"encoding/binary"
	"fmt"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func DecodePayload(enc byte, payload []byte) string {
	switch enc {
	case 0:
		out, ok := core.DecodeWith(payload, "gb18030")
		if !ok {
			return string(payload)
		}
		return strings.Trim(out, "\x00")
	case 1:
		little := true
		if len(payload) >= 2 {
			switch {
			case payload[0] == 0xFF && payload[1] == 0xFE:
				payload = payload[2:]
			case payload[0] == 0xFE && payload[1] == 0xFF:
				payload = payload[2:]
				little = false
			}
		}
		return strings.Trim(core.DecodeUTF16(payload, little), "\x00")
	case 2:
		if len(payload) >= 2 && payload[0] == 0xFE && payload[1] == 0xFF {
			payload = payload[2:]
		}
		return strings.Trim(core.DecodeUTF16(payload, false), "\x00")
	default:
		return strings.Trim(string(payload), "\x00")
	}
}

func DecodeTextFrame(body []byte) string {
	if len(body) < 1 {
		return ""
	}
	return DecodePayload(body[0], body[1:])
}

// DecodeUSLT：USLT 帧是「编码(1) + 语言码(3) + 内容描述(以 0 结尾) + 歌词正文」，
// 之前直接复用 DecodeTextFrame，把语言码和描述符一起当成歌词，导出时会带
// “engMusicLibDoc\x00”这类垃圾前缀。这里先跳过 4 字节头和描述符再解码正文。
func DecodeUSLT(body []byte) string {
	if len(body) < 4 {
		return ""
	}
	enc := body[0]
	p := 4
	if enc == 1 || enc == 2 {
		for p+1 < len(body) && !(body[p] == 0 && body[p+1] == 0) {
			p += 2
		}
		p += 2
	} else {
		for p < len(body) && body[p] != 0 {
			p++
		}
		p++
	}
	if p > len(body) {
		p = len(body)
	}
	return DecodePayload(enc, body[p:])
}

func DecodeTXXX(body []byte) (string, string, bool) {
	if len(body) < 1 {
		return "", "", false
	}
	enc := body[0]
	payload := body[1:]
	var sepLen int
	if enc == 1 || enc == 2 {
		sepLen = 2
	} else {
		sepLen = 1
	}
	for i := 0; i+sepLen <= len(payload); i += sepLen {
		if sepLen == 1 && payload[i] == 0 {
			k := DecodeTextFrame(append([]byte{enc}, payload[:i]...))
			v := DecodeTextFrame(append([]byte{enc}, payload[i+1:]...))
			return strings.TrimSpace(k), v, true
		}
		if sepLen == 2 && payload[i] == 0 && payload[i+1] == 0 {
			k := DecodeTextFrame(append([]byte{enc}, payload[:i]...))
			v := DecodeTextFrame(append([]byte{enc}, payload[i+2:]...))
			return strings.TrimSpace(k), v, true
		}
	}
	return "", "", false
}

// id3TerminatedText 按编码单元寻找文本终止符，返回终止符前的原始字节及
// 后续内容起点。UTF-16 的双零必须落在字符边界，不能与前后字符的零字节错配。
func id3TerminatedText(data []byte, start, unit int) ([]byte, int, bool) {
	if start < 0 || start > len(data) {
		return nil, start, false
	}
	for i := start; i+unit <= len(data); i += unit {
		if unit == 1 {
			if data[i] == 0 {
				return data[start:i], i + 1, true
			}
		} else if data[i] == 0 && data[i+1] == 0 {
			return data[start:i], i + 2, true
		}
	}
	return nil, len(data), false
}

// DecodeSYLT 把同步歌词还原成普通 LRC 文本，便于统一比较。
func DecodeSYLT(body []byte) string {
	if len(body) < 6 {
		return ""
	}
	enc := body[0]
	unit := 1
	if enc == 1 || enc == 2 {
		unit = 2
	}
	payload := body[6:]
	_, pos, ok := id3TerminatedText(payload, 0, unit) // content descriptor 不属于歌词行。
	if !ok {
		return ""
	}
	var lines []string
	for pos < len(payload) {
		raw, next, ok := id3TerminatedText(payload, pos, unit)
		if !ok || next+4 > len(payload) {
			break
		}
		text := DecodeTextFrame(append([]byte{enc}, raw...))
		ms := int(binary.BigEndian.Uint32(payload[next : next+4]))
		lines = append(lines, fmt.Sprintf("[%s]%s", core.FmtTime(float64(ms)/1000.0), text))
		pos = next + 4
	}
	return strings.Join(lines, "\n")
}

var mp3Bitrates = map[int]int{1: 32, 2: 40, 3: 48, 4: 56, 5: 64, 6: 80, 7: 96, 8: 112, 9: 128,
	10: 160, 11: 192, 12: 224, 13: 256, 14: 320}

// MPEG 版本 -> 采样率表（按采样率索引）。版本 1 是保留值，不参与。
var mp3SampleRates = map[int][3]int{
	3: {44100, 48000, 32000}, // MPEG1
	2: {22050, 24000, 16000}, // MPEG2
	0: {11025, 12000, 8000},  // MPEG2.5
}

// EstimateMP3Duration 估算整首时长。
//
// 旧实现拿「读到的前 8 KiB」当整首音频长度算：128 kbps 的文件会算出约 0.5 秒，
// 于是歌词时间轴清理把 duration+5 秒之后的整段歌词当成多余行删掉。
// 现在用文件里的真实音频字节数，并优先读首帧的 Xing/Info 帧数（VBR 也准）。
func EstimateMP3Duration(head []byte, audioBytes int64) float64 {
	d, _ := estimateMP3Duration(head, audioBytes)
	return d
}

// estimateMP3Duration 在返回时说明时长是不是头里声明的：
// 只有 Xing/Info 的帧数算声明值；按文件大小算出来的只能当估算。
func estimateMP3Duration(head []byte, audioBytes int64) (float64, bool) {
	for i := 0; i+4 < len(head) && i < 8192; i++ {
		if head[i] != 0xFF || head[i+1]&0xE0 != 0xE0 {
			continue
		}
		version := int((head[i+1] >> 3) & 0x03) // 3=MPEG1 2=MPEG2 0=MPEG2.5
		layer := int((head[i+1] >> 1) & 0x03)   // 1=Layer III
		bri := int(head[i+2] >> 4)
		sri := int((head[i+2] >> 1) & 0x03)
		if layer != 1 || version == 1 || sri == 3 {
			continue
		}
		br, ok := mp3Bitrates[bri]
		if !ok {
			continue
		}
		rates, ok := mp3SampleRates[version]
		if !ok {
			continue
		}
		rate := rates[sri]
		kbps := br
		samplesPerFrame := 1152
		sideInfo := 32
		if version == 3 {
			if (head[i+3]>>6)&0x03 == 3 { // 单声道
				sideInfo = 17
			}
		} else {
			kbps = br / 2
			samplesPerFrame = 576
			sideInfo = 17
			if (head[i+3]>>6)&0x03 == 3 {
				sideInfo = 9
			}
		}
		if kbps <= 0 || rate <= 0 {
			continue
		}
		// VBR：首帧里带 Xing/Info（LAME 也写在这里），帧数 × 每帧采样数最准。
		if p := i + 4 + sideInfo; p+12 <= len(head) {
			if tag := string(head[p : p+4]); tag == "Xing" || tag == "Info" {
				flags := binary.BigEndian.Uint32(head[p+4 : p+8])
				if flags&1 != 0 {
					if frames := binary.BigEndian.Uint32(head[p+8 : p+12]); frames > 0 {
						return float64(frames) * float64(samplesPerFrame) / float64(rate), true
					}
				}
			}
		}
		bytes := audioBytes
		if bytes <= 0 {
			bytes = int64(len(head))
		}
		return float64(bytes) * 8 / (float64(kbps) * 1000), false
	}
	return 0, false
}

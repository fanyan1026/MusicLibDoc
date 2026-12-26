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
		// ID3v2 规范写的是 ISO-8859-1，但大量中文老标签实际用 GB18030 /
		// UTF-8；固定按 GB18030 解会把西欧重音字符解成乱码。与 ID3v1 共用
		// 同一套启发式：合法 UTF-8 优先，再按高字节密度选 GB18030，最后 Latin-1。
		return strings.Trim(decodeID3v1Text(payload), "\x00")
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
// 时间戳格式字节（body[4]）为 1 时存的是 MPEG 帧号而不是毫秒；标签解析发生在
// 读音频帧之前，拿不到采样率与 MPEG 版本，只能按最常见的 44.1kHz MPEG1 Layer III
// （1152 采样/帧）做近似换算。48kHz 或 MPEG2（576 采样/帧）文件的时间轴会偏，
// 该结果仅用于歌词比对/展示参考，不能当作精确时间轴使用。
func DecodeSYLT(body []byte) string {
	if len(body) < 6 {
		return ""
	}
	enc := body[0]
	unit := 1
	if enc == 1 || enc == 2 {
		unit = 2
	}
	tsFormat := body[4]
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
		stamp := binary.BigEndian.Uint32(payload[next : next+4])
		sec := float64(stamp) / 1000.0
		if tsFormat == 1 {
			// MPEG 帧号近似值：按 44.1kHz MPEG1 Layer III（1152 采样/帧）估算；
			// 48kHz / MPEG2 会偏，见函数注释。
			sec = float64(stamp) * 1152.0 / 44100.0
		}
		lines = append(lines, fmt.Sprintf("[%s]%s", core.FmtTime(sec), text))
		pos = next + 4
	}
	return strings.Join(lines, "\n")
}

var mp3Bitrates = map[int]int{1: 32, 2: 40, 3: 48, 4: 56, 5: 64, 6: 80, 7: 96, 8: 112, 9: 128,
	10: 160, 11: 192, 12: 224, 13: 256, 14: 320}

// MPEG2/2.5 Layer III 有自己的一张码率表，不是 MPEG1 表减半：
// 索引 1 在 MPEG1 里是 32 kbps（一半是 16），在低版本里实际是 8 kbps。
// 22kHz 的低码率文件按旧算法算，时长会偏短 14%~100%。
var mp3BitratesLow = map[int]int{1: 8, 2: 16, 3: 24, 4: 32, 5: 40, 6: 48, 7: 56, 8: 64,
	9: 80, 10: 96, 11: 112, 12: 128, 13: 144, 14: 160}

// MPEG 版本 -> 采样率表（按采样率索引）。版本 1 是保留值，不参与。
var mp3SampleRates = map[int][3]int{
	3: {44100, 48000, 32000}, // MPEG1
	2: {22050, 24000, 16000}, // MPEG2
	0: {11025, 12000, 8000},  // MPEG2.5
}

// estimateMP3Duration 在返回时说明时长是不是头里声明的：
// 只有 Xing/Info 的帧数算声明值；按文件大小算出来的只能当估算。
func estimateMP3Duration(head []byte, audioBytes int64) (float64, bool) {
	for i := 0; i+4 < len(head) && i < 8192; i++ {
		if head[i] != 0xFF || head[i+1]&0xE0 != 0xE0 {
			continue
		}
		fr, ok := parseMP3Frame(head, i)
		if !ok {
			continue
		}
		// VBR：首帧里带 Xing/Info（LAME 也写在这里），帧数 × 每帧采样数最准。
		if p := i + 4 + fr.sideInfo; p+12 <= len(head) {
			if tag := string(head[p : p+4]); tag == "Xing" || tag == "Info" {
				flags := binary.BigEndian.Uint32(head[p+4 : p+8])
				if flags&1 != 0 {
					if frames := binary.BigEndian.Uint32(head[p+8 : p+12]); frames > 0 {
						return float64(frames) * float64(fr.samplesPerFrame) / float64(fr.rate), true
					}
				}
			}
		}
		bytes := audioBytes
		if bytes <= 0 {
			bytes = int64(len(head))
		}
		return float64(bytes) * 8 / (float64(fr.kbps) * 1000), false
	}
	return 0, false
}

// mp3Frame 一帧头里跟算时长有关的参数。
type mp3Frame struct {
	kbps            int
	rate            int
	samplesPerFrame int
	sideInfo        int
}

// parseMP3Frame 解析 offset 处的 MPEG 音频帧头；不是合法 Layer III 帧就返回 false。
func parseMP3Frame(head []byte, i int) (mp3Frame, bool) {
	version := int((head[i+1] >> 3) & 0x03) // 3=MPEG1 2=MPEG2 0=MPEG2.5
	layer := int((head[i+1] >> 1) & 0x03)   // 1=Layer III
	bri := int(head[i+2] >> 4)
	sri := int((head[i+2] >> 1) & 0x03)
	if layer != 1 || version == 1 || sri == 3 {
		return mp3Frame{}, false
	}
	br, ok := mp3Bitrates[bri]
	rates, rok := mp3SampleRates[version]
	if !ok || !rok {
		return mp3Frame{}, false
	}
	fr := mp3Frame{kbps: br, rate: rates[sri], samplesPerFrame: 1152, sideInfo: 32}
	if version == 3 {
		if (head[i+3]>>6)&0x03 == 3 { // 单声道
			fr.sideInfo = 17
		}
	} else {
		// 低版本 Layer III 用自己那张表，不能拿 MPEG1 的减半。
		if low, lok := mp3BitratesLow[bri]; lok {
			fr.kbps = low
		}
		fr.samplesPerFrame = 576
		fr.sideInfo = 17
		if (head[i+3]>>6)&0x03 == 3 {
			fr.sideInfo = 9
		}
	}
	if fr.kbps <= 0 || fr.rate <= 0 {
		return mp3Frame{}, false
	}
	return fr, true
}

func Syncsafe(b []byte) int {
	return int(b[0])<<21 | int(b[1])<<14 | int(b[2])<<7 | int(b[3])
}

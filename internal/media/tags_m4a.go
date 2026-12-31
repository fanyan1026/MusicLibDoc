package media

// M4A/MP4：box 遍历、ilst 元数据与 mvhd/时长。
import (
	"encoding/binary"
	"fmt"
	"os"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// ---------------- M4A / MP4 ----------------

// MP4BoxAt 读取一个 MP4 box 的头。MP4 的 box 长度可能是 32 位、64 位（size=1）
// 或“到文件尾”（size=0），损坏文件必须直接停下，不能继续按固定 8 字节往前跳。
func MP4BoxAt(data []byte, pos, end int) (typ string, body, next int, ok bool) {
	if pos < 0 || pos+8 > end || end > len(data) {
		return "", 0, 0, false
	}
	size := int64(binary.BigEndian.Uint32(data[pos : pos+4]))
	typ = string(data[pos+4 : pos+8])
	body = pos + 8
	switch size {
	case 0:
		size = int64(end - pos)
	case 1:
		if pos+16 > end {
			return "", 0, 0, false
		}
		rawSize := binary.BigEndian.Uint64(data[pos+8 : pos+16])
		if rawSize > uint64FromInt(end-pos) {
			return "", 0, 0, false
		}
		size = int64FromUint64(rawSize)
		body = pos + 16
	}
	if size < int64(body-pos) || int64(pos)+size > int64(end) {
		return "", 0, 0, false
	}
	return typ, body, int(int64(pos) + size), true
}

// M4AMetaInnerStart 返回 meta box 内子 box（hdlr/ilst/...）的起始位置。
// meta 在 ISO 标准里是 FullBox，头后 4 字节是 version/flags；但 QuickTime
// 风格和部分老封装工具会把 meta 写成普通 box，头后直接就是 hdlr/ilst。
// 两种必须都认：写死 +4 时，裸 meta 的 hdlr size 会被当成天文数字长度，
// 整个 ilst 都找不到——表现就是 M4A 字段全空，但播放器里显示正常。
//
// 判断办法：看 body 处本身是否就是一个合法的、类型为已知 meta 子 box 的
// box 头；是则按裸 meta 处理，否则按 FullBox 跳过 version/flags。
func M4AMetaInnerStart(data []byte, body, end int) int {
	if body+8 > end {
		return body
	}
	if _, _, next, ok := MP4BoxAt(data, body, end); ok && next > body {
		switch string(data[body+4 : body+8]) {
		case "hdlr", "ilst", "keys", "free", "skip", "wide", "mdta":
			return body // 裸 meta：头后第一个 box 就是 hdlr/ilst
		}
	}
	if body+4 <= end {
		return body + 4 // 标准 FullBox：跳过 version/flags
	}
	return body
}

func M4AText(typ uint32, payload []byte) string {
	if typ == 2 {
		return strings.Trim(core.DecodeUTF16(payload, false), "\x00\ufeff")
	}
	return strings.Trim(string(payload), "\x00")
}

func ParseM4AILST(data []byte, start, end int, info *AudioInfo) {
	for pos := start; pos+8 <= end; {
		typ, body, next, ok := MP4BoxAt(data, pos, end)
		if !ok {
			return
		}
		text := m4aILSTItemText(data, body, next, typ, info)
		switch typ {
		case "\xa9nam":
			// 与 albumartist 一致只接受非空值：历史文件可能同时有
			// moov/meta 和 udta/meta 两份标签，后一份的空占位不能清掉前一份的真实标签。
			if text != "" {
				info.Title = text
			}
		case "\xa9ART":
			if text != "" {
				info.Artist = text
			}
		case "aART":
			// 与 title/artist 一致取最后一份非空值：历史文件可能同时有
			// moov/meta 和 udta/meta 两份标签，后写的 udta 才是新值。
			// 以前「第一个非空」会拿到 direct meta 里的旧 albumartist，
			// 写入后回读校验永远失败。
			if text != "" {
				info.AlbumArtist = text
			}
		case "\xa9alb":
			if text != "" {
				info.Album = text
			}
		case "\xa9day":
			if text != "" {
				info.Year = text
			}
		case "\xa9gen":
			if text != "" {
				info.Genre = text
			}
		case "\xa9lyr":
			if strings.TrimSpace(text) != "" {
				info.Lyrics = append(info.Lyrics, InlineLyric{"LYRICS", text})
			}
		}
		pos = next
	}
}

// m4aILSTItemText 解析单个 ilst 条目的子盒：封面取最大图、trkn/disk 取编号与总数，
// 其余条目返回 data 文本（空占位返回空串）。副作用会写 info.Cover / info.Track / info.Disc 等字段。
func m4aILSTItemText(data []byte, body, next int, typ string, info *AudioInfo) string {
	var text string
	for cpos := body; cpos+8 <= next; {
		ct, cbody, cnext, cok := MP4BoxAt(data, cpos, next)
		if !cok {
			break
		}
		if ct == "data" && cbody+8 <= cnext {
			dtyp := binary.BigEndian.Uint32(data[cbody:cbody+4]) & 0x00FFFFFF
			payload := data[cbody+8 : cnext]
			switch typ {
			case "covr":
				if dtyp == 13 || dtyp == 14 || len(info.Cover) == 0 {
					if len(payload) > len(info.Cover) {
						info.Cover = append([]byte(nil), payload...)
					}
				}
			case "trkn":
				// trkn: 2 字节保留 + 2 字节曲目号 + 2 字节总数 + 2 字节保留。
				info.Track = m4aTrackDiscValue(payload)
			case "disk":
				// disk 与 trkn 同布局：2 字节保留 + 2 字节碟号 + 2 字节总数 + 2 字节保留。
				info.Disc = m4aTrackDiscValue(payload)
			default:
				if text == "" && len(payload) > 0 {
					text = M4AText(dtyp, payload)
				}
			}
		}
		cpos = cnext
	}
	return text
}

// m4aTrackDiscValue 解析 trkn/disk 的 data payload：编号为空时返回空串；
// 存在非零总数时按「编号/总数」返回，保证与写入值及其他格式的回读口径一致。
func m4aTrackDiscValue(payload []byte) string {
	if len(payload) < 4 {
		return ""
	}
	n := binary.BigEndian.Uint16(payload[2:4])
	if n == 0 {
		return ""
	}
	if len(payload) >= 6 {
		if total := binary.BigEndian.Uint16(payload[4:6]); total > 0 {
			return fmt.Sprintf("%d/%d", n, total)
		}
	}
	return fmt.Sprintf("%d", n)
}

func ParseM4AMVHD(data []byte, start, end int, info *AudioInfo) {
	if start+4 > end {
		return
	}
	ver := data[start]
	var scale, dur uint32
	if ver == 1 {
		if start+32 > end {
			return
		}
		scale = binary.BigEndian.Uint32(data[start+20 : start+24])
		d0 := binary.BigEndian.Uint64(data[start+24 : start+32])
		if scale > 0 && d0 > 0 && d0 < 1<<62 {
			info.Duration = float64(d0) / float64(scale)
		}
		return
	}
	if start+20 > end {
		return
	}
	scale = binary.BigEndian.Uint32(data[start+12 : start+16])
	dur = binary.BigEndian.Uint32(data[start+16 : start+20])
	if scale > 0 && dur > 0 {
		info.Duration = float64(dur) / float64(scale)
	}
}

// M4ACodec 从 moov/trak/mdia/minf/stbl/stsd 的第一个采样条目取音频编码。
// 常见条目：mp4a（AAC）、alac（Apple Lossless）、ac-3、ec-3；alac 浏览器
// 基本不支持，需要转码才能试听。找不到时返回空串（按未知处理，不当成 alac）。
func M4ACodec(data []byte) string {
	tops := M4AParseBoxes(data, 0, len(data))
	moov := M4AFindBox(tops, "moov")
	if moov == nil {
		return ""
	}
	traks := M4AParseBoxes(data, moov.Body, moov.End)
	for i := range traks {
		if traks[i].Typ != "trak" {
			continue
		}
		mdia := M4AFindBox(M4AParseBoxes(data, traks[i].Body, traks[i].End), "mdia")
		if mdia == nil {
			continue
		}
		minf := M4AFindBox(M4AParseBoxes(data, mdia.Body, mdia.End), "minf")
		if minf == nil {
			continue
		}
		stbl := M4AFindBox(M4AParseBoxes(data, minf.Body, minf.End), "stbl")
		if stbl == nil {
			continue
		}
		stsd := M4AFindBox(M4AParseBoxes(data, stbl.Body, stbl.End), "stsd")
		if stsd == nil || stsd.Body+8 > stsd.End {
			continue
		}
		// stsd 是 FullBox：version/flags(4) + entry_count(4)，再往后是第一个采样条目 box。
		first := M4AParseBoxes(data, stsd.Body+8, stsd.End)
		if len(first) > 0 {
			return first[0].Typ
		}
	}
	return ""
}

// maxM4AMoovBytes 限制只读 moov 的内存占用。正常歌曲 moov 通常几百 KB，
// 含大封面的极端文件也很少超过几十 MB；超过上限按损坏文件处理，避免恶意
// box 长度把内存吃满。
const maxM4AMoovBytes = 64 << 20

// readMP4BoxHeaderAt 只读 box 头，不读 payload。size=0 表示到文件尾，
// size=1 表示后面跟 64 位长度；损坏的 box 直接返回 ok=false。
func readMP4BoxHeaderAt(f *os.File, pos, end int64) (typ string, body, next int64, ok bool) {
	if pos < 0 || pos+8 > end {
		return "", 0, 0, false
	}
	var hdr [16]byte
	n, err := f.ReadAt(hdr[:8], pos)
	if err != nil && n < 8 {
		return "", 0, 0, false
	}
	size := int64(binary.BigEndian.Uint32(hdr[0:4]))
	typ = string(hdr[4:8])
	body = pos + 8
	switch size {
	case 0:
		size = end - pos
	case 1:
		if pos+16 > end {
			return "", 0, 0, false
		}
		n, err := f.ReadAt(hdr[8:16], pos+8)
		if err != nil && n < 8 {
			return "", 0, 0, false
		}
		raw := binary.BigEndian.Uint64(hdr[8:16])
		if raw > uint64FromInt64(end-pos) {
			return "", 0, 0, false
		}
		size = int64FromUint64(raw)
		body = pos + 16
	}
	if size < body-pos || pos+size > end {
		return "", 0, 0, false
	}
	return typ, body, pos + size, true
}

// ReadM4A 读取 MP4/M4A 的 ilst 文本与封面（不写回标签）。
// 只扫描顶层 box 头并读取 moov 盒，不再把整首音频读进内存。
func ReadM4A(path string) (*AudioInfo, error) {
	f, err := os.Open(path) // #nosec G304 -- path 为已入库音频文件，API 层入口已做音乐根目录校验
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	info := &AudioInfo{Path: path, Format: "m4a", Size: st.Size(), MTime: st.ModTime().Unix()}
	fileSize := st.Size()

	var moovBox []byte
	for pos := int64(0); pos+8 <= fileSize; {
		typ, _, next, ok := readMP4BoxHeaderAt(f, pos, fileSize)
		if !ok {
			break
		}
		if typ == "moov" {
			size := next - pos
			if size > maxM4AMoovBytes {
				return nil, fmt.Errorf("M4A moov 过大（%d 字节），拒绝整块读入", size)
			}
			moovBox = make([]byte, size)
			if _, err := f.ReadAt(moovBox, pos); err != nil {
				return nil, err
			}
			break
		}
		pos = next
	}
	if len(moovBox) < 8 {
		if fileSize < 8 {
			return nil, fmt.Errorf("M4A 文件过短，缺少 moov 元数据盒")
		}
		return nil, fmt.Errorf("M4A 缺少 moov 元数据盒，无法读取标签")
	}

	// 深度上限：盒子嵌套合法层数不到 10 层，而每层只需 8 字节即可构造，
	// 64MiB 文件能塞进上百万层递归直接爆栈（栈溢出是 fatal，recover 不住）。
	const maxM4ADepth = 10
	var walk func(start, end, depth int)
	walk = func(start, end, depth int) {
		if depth > maxM4ADepth {
			return
		}
		for pos := start; pos+8 <= end; {
			typ, body, next, ok := MP4BoxAt(moovBox, pos, end)
			if !ok {
				return
			}
			switch typ {
			case "moov", "udta":
				walk(body, next, depth+1)
			case "meta":
				// 标准 FullBox 跳 4 字节 version/flags；QuickTime 裸 meta 不跳。
				if inner := M4AMetaInnerStart(moovBox, body, next); inner < next {
					walk(inner, next, depth+1)
				}
			case "ilst":
				ParseM4AILST(moovBox, body, next, info)
			case "mvhd":
				ParseM4AMVHD(moovBox, body, next, info)
			}
			pos = next
		}
	}
	walk(0, len(moovBox), 0)
	info.Codec = M4ACodec(moovBox)
	return info, nil
}

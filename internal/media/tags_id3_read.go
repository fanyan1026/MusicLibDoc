package media

// ID3 读取：v2.2/2.3/2.4 帧解析、APIC/PIC 解码、v1 兜底。
import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// ---------------- MP3 / ID3v2 ----------------

type id3Frame struct {
	ID   string
	Body []byte
}

// maxID3TagBody 是 ID3v2 标签体的读/写上限（32 MiB）：读取只解析前段，
// 写入直接拒绝超限声明，避免损坏/恶意文件触发内存放大。
const maxID3TagBody = 32 << 20

func ReadMP3(path string) (*AudioInfo, error) {
	f, err := os.Open(path) // #nosec G304 -- path 为已入库音频文件，API 层入口已做音乐根目录校验
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	info := &AudioInfo{Path: path, Format: "mp3", Mp3Text: map[string]string{}, Size: st.Size(), MTime: st.ModTime().Unix()}
	var audioStart int64
	if st.Size() >= 10 {
		head := make([]byte, 10)
		if n, _ := f.ReadAt(head, 0); n == 10 && string(head[:3]) == "ID3" {
			ver := head[3]
			size := int64(Syncsafe(head[6:10]))
			// footer 是 ID3v2.4 才有的标志；v2.2 的 0x10 位不是 footer。
			footer := int64(0)
			if ver >= 4 && head[5]&0x10 != 0 {
				footer = 10
			}
			// 只读标签体，不再整首 MP3 读入内存；超过 32 MiB 的异常标签只解析前段，
			// 避免恶意/损坏文件把扫描进程撑爆。
			bodySize := size
			if bodySize > maxID3TagBody {
				bodySize = maxID3TagBody
			}
			if avail := st.Size() - 10; bodySize > avail {
				bodySize = avail
			}
			if bodySize > 0 {
				body := make([]byte, bodySize)
				n, _ := f.ReadAt(body, 10)
				if n > 0 {
					ParseID3WithHeader(body[:n], ver, head[5], info)
				}
			}
			audioStart = 10 + size + footer
			if audioStart > st.Size() {
				audioStart = st.Size()
			}
		}
	}
	audioBytes := st.Size() - audioStart
	// 没有 v2 或 v2 字段不完整时，用末尾 128 字节的 ID3v1 兜底。
	if st.Size() >= 128 {
		tail := make([]byte, 128)
		if n, _ := f.ReadAt(tail, st.Size()-128); n == 128 {
			if string(tail[:3]) == "TAG" {
				if audioBytes > 128 {
					audioBytes -= 128
				}
			}
			parseID3v1(tail, info)
		}
	}
	audioStart, audioBytes = mp3AudioRange(f, audioStart, audioBytes)
	if err := validateMP3Audio(f, audioStart, audioStart+audioBytes); err != nil {
		return nil, err
	}
	audio := make([]byte, 8192)
	n, _ := f.ReadAt(audio, audioStart)
	info.Duration, info.DurationDeclared = estimateMP3Duration(audio[:n], audioBytes)
	return info, nil
}

// DecodeAPIC 解析 ID3v2 的 APIC（内嵌封面）帧。
// 帧结构：encoding(1) + mime(单字节 0 结尾) + pictureType(1) + description + 图片数据。
// 关键坑：mime 始终是 ISO-8859-1、单字节 0 终止；description 的终止符长度取决于
// encoding——UTF-16(enc 1/2) 用两个 0 字节且必须按 2 字节步进搜索，否则 ASCII
// 字符的高位 0 会和终止符拼成假的 "00 00"，导致图片数据起点错位 1 字节。
func DecodeAPIC(body []byte) []byte {
	if len(body) < 5 {
		return nil
	}
	enc := body[0]
	mimeEnd := -1
	for i := 1; i < len(body); i++ {
		if body[i] == 0 {
			mimeEnd = i
			break
		}
	}
	if mimeEnd < 0 || mimeEnd+2 >= len(body) {
		return nil
	}
	pos := mimeEnd + 2 // 跳过 mime 终止符和 pictureType 1 字节
	if enc == 1 || enc == 2 {
		// UTF-16 描述：按 2 字节步进找连续两个 0，保证奇偶对齐。
		found := -1
		for i := pos; i+1 < len(body); i += 2 {
			if body[i] == 0 && body[i+1] == 0 {
				found = i
				break
			}
		}
		if found < 0 {
			return nil
		}
		pos = found + 2
	} else {
		idx := -1
		for i := pos; i < len(body); i++ {
			if body[i] == 0 {
				idx = i
				break
			}
		}
		if idx < 0 {
			return nil
		}
		pos = idx + 1
	}
	if pos >= len(body) {
		return nil
	}
	data := body[pos:]
	if !core.LooksLikeImage(data) {
		return nil
	}
	return data
}

// DecodePIC 解析 ID3v2.2 的 PIC 帧。
// 结构：encoding(1) + image format(3，如 JPG/PNG) + pictureType(1) +
// description + 图片数据。与 v2.3 的 APIC 不同，v2.2 没有 MIME 字符串，
// 不能复用 DecodeAPIC，否则会把 "JPG" 当成 MIME 并错位。
func DecodePIC(body []byte) []byte {
	if len(body) < 5 {
		return nil
	}
	enc := body[0]
	pos := 5 // 跳过 encoding、3 字节格式、pictureType
	if enc == 1 || enc == 2 {
		found := -1
		for i := pos; i+1 < len(body); i += 2 {
			if body[i] == 0 && body[i+1] == 0 {
				found = i
				break
			}
		}
		if found < 0 {
			return nil
		}
		pos = found + 2
	} else {
		idx := -1
		for i := pos; i < len(body); i++ {
			if body[i] == 0 {
				idx = i
				break
			}
		}
		if idx < 0 {
			return nil
		}
		pos = idx + 1
	}
	if pos >= len(body) {
		return nil
	}
	data := body[pos:]
	if !core.LooksLikeImage(data) {
		return nil
	}
	return data
}

func deunsyncID3(body []byte) []byte {
	if !bytes.Contains(body, []byte{0xFF, 0x00}) {
		return body
	}
	out := make([]byte, 0, len(body))
	for i := 0; i < len(body); i++ {
		out = append(out, body[i])
		if body[i] == 0xFF && i+1 < len(body) && body[i+1] == 0x00 {
			i++ // 去掉 ID3 unsynchronisation 插入的 0x00
		}
	}
	return out
}

// normalizeID3FrameBody 处理 v2.3/v2.4 帧头的格式标志。
// 压缩/加密帧无法在不引入第三方解码器的情况下还原，直接跳过；
// 分组标识、数据长度指示只占固定字节，跳过即可；v2.4 帧级 unsync 需要反转义。
func normalizeID3FrameBody(ver, format byte, body []byte, tagLevelUnsync bool) ([]byte, bool) {
	if ver == 3 {
		if format&0xC0 != 0 { // compression / encryption
			return nil, false
		}
		if format&0x20 != 0 { // grouping identity
			if len(body) < 1 {
				return nil, false
			}
			body = body[1:]
		}
	}
	if ver >= 4 {
		if format&0x0C != 0 { // compression / encryption
			return nil, false
		}
		if format&0x40 != 0 { // grouping identity
			if len(body) < 1 {
				return nil, false
			}
			body = body[1:]
		}
		if format&0x01 != 0 { // data length indicator
			if len(body) < 4 {
				return nil, false
			}
			body = body[4:]
		}
		if format&0x02 != 0 && !tagLevelUnsync {
			body = deunsyncID3(body)
		}
	}
	return body, true
}

// parseID3v1 兜底读取文件末尾 128 字节的 ID3v1/ID3v1.1 标签。
// 只在 v2 字段为空时补，避免老 ID3v1 覆盖较新的 v2 标签。
func parseID3v1(data []byte, info *AudioInfo) {
	if len(data) < 128 {
		return
	}
	tag := data[len(data)-128:]
	if string(tag[:3]) != "TAG" {
		return
	}
	field := func(b []byte) string {
		return decodeID3v1Text(b)
	}
	if info.Title == "" {
		info.Title = field(tag[3:33])
	}
	if info.Artist == "" {
		info.Artist = field(tag[33:63])
	}
	if info.Album == "" {
		info.Album = field(tag[63:93])
	}
}

func skipID3ExtendedHeader(body []byte, ver byte) ([]byte, bool) {
	if len(body) < 4 {
		return nil, false
	}
	var skip int
	if ver == 3 {
		// v2.3 的扩展头长度不包含长度字段自身。
		skip = 4 + int(binary.BigEndian.Uint32(body[:4]))
	} else {
		// v2.4 的扩展头长度是 syncsafe，且包含长度字段自身。
		skip = Syncsafe(body[:4])
	}
	if skip < 4 || skip > len(body) {
		return nil, false
	}
	return body[skip:], true
}

// ParseID3WithHeader 传入标签头 flags（第 6 字节），先处理标签级 unsynchronisation。
func ParseID3WithHeader(body []byte, ver byte, flags byte, info *AudioInfo) {
	tagUnsync := flags&0x80 != 0
	if tagUnsync {
		body = deunsyncID3(body)
	}
	if ver == 2 {
		// v2.2 的 0x40 是整标签压缩，没有标准解压器时不解析，避免把压缩流当帧。
		if flags&0x40 != 0 {
			return
		}
		parseID3v22(body, info)
		return
	}
	if flags&0x40 != 0 {
		var ok bool
		body, ok = skipID3ExtendedHeader(body, ver)
		if !ok {
			return
		}
	}
	parseID3Frames(body, ver, tagUnsync, info)
}

// id3v24FrameSize 解析 ID3v2.4 帧体长度。规范是 Syncsafe 7-bit，但不少
// 老写入器直接写普通大端 32 位长度；当 Syncsafe 解出的边界落点不像下一个
// 帧头（或已越界），而普通大端长度能落到合法帧边界时回退按大端读。
func id3v24FrameSize(body []byte, pos int) int {
	syncSize := Syncsafe(body[pos+4 : pos+8])
	bigSize := int(binary.BigEndian.Uint32(body[pos+4 : pos+8]))
	if syncSize == bigSize {
		return syncSize
	}
	endSync := pos + 10 + syncSize
	endBig := pos + 10 + bigSize
	syncOK := syncSize > 0 && endSync <= len(body)
	bigOK := bigSize > 0 && endBig <= len(body)
	if bigOK && (!syncOK || (!frameBoundaryOK(body, endSync) && frameBoundaryOK(body, endBig))) {
		return bigSize
	}
	return syncSize
}

// frameBoundaryOK 粗略判断该偏移像不像帧边界：文件尾、零填充或 4 字节大写帧 ID。
func frameBoundaryOK(body []byte, pos int) bool {
	if pos == len(body) {
		return true
	}
	if pos < 0 || pos+4 > len(body) {
		return false
	}
	b := body[pos : pos+4]
	if b[0] == 0 && b[1] == 0 && b[2] == 0 && b[3] == 0 {
		return true
	}
	for _, c := range b {
		if !((c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

// hasComment 判断注释里是否已经有这个键（不区分大小写）。
func hasComment(info *AudioInfo, key string) bool {
	for _, c := range info.Comments {
		if strings.EqualFold(strings.TrimSpace(c.Key), key) {
			return true
		}
	}
	return false
}

func parseID3Frames(body []byte, ver byte, tagUnsync bool, info *AudioInfo) {
	pos := 0
	for pos+10 <= len(body) {
		id := string(body[pos : pos+4])
		if id == "\x00\x00\x00\x00" || strings.Trim(id, "\x00") == "" {
			break
		}
		var size int
		if ver >= 4 {
			size = id3v24FrameSize(body, pos)
		} else {
			size = int(binary.BigEndian.Uint32(body[pos+4 : pos+8]))
		}
		var format byte
		if ver >= 3 {
			format = body[pos+9]
		}
		pos += 10
		if size <= 0 || pos+size > len(body) {
			break
		}
		text := body[pos : pos+size]
		pos += size
		if ver >= 3 {
			var ok bool
			text, ok = normalizeID3FrameBody(ver, format, text, tagUnsync)
			if !ok {
				continue
			}
		}
		switch id {
		case "TIT2":
			info.Title = DecodeTextFrame(text)
		case "TPE1":
			info.Artist = DecodeTextFrame(text)
		case "TPE2":
			info.AlbumArtist = DecodeTextFrame(text)
		case "TALB":
			info.Album = DecodeTextFrame(text)
		case "TRCK":
			info.Track = DecodeTextFrame(text)
		case "TPOS":
			info.Disc = DecodeTextFrame(text)
		case "TCON":
			info.Genre = DecodeTextFrame(text)
		case "TDRC", "TYER":
			// 年份：ID3v2.4 写 TDRC，老文件是 TYER。统一补一条 date 注释，
			// 让只认 date/year 的整理与展示逻辑不至于把「年」这一层算空。
			if v := strings.TrimSpace(DecodeTextFrame(text)); v != "" {
				info.Year = v
				info.Mp3Text[id] = v
				if !hasComment(info, "date") {
					info.Comments = append(info.Comments, Comment{Key: "date", Value: v})
				}
			}
		case "TLEN":
			// TLEN 是 ID3v2.3/2.4 标准的时长帧（毫秒）。以前只从 TXXX:TLEN
			// 取，标准写入器写的 TLEN 读不到，导致完整 MP3 被判无法判定。
			if v := strings.TrimSpace(DecodeTextFrame(text)); v != "" {
				info.Mp3Text[id] = v
			}
		case "APIC":
			// 内嵌封面：多张时取字节最大的那张（通常是最高分辨率的 front cover）。
			if pic := DecodeAPIC(text); len(pic) > len(info.Cover) {
				info.Cover = pic
			}
		case "USLT":
			info.Mp3USLT = DecodeUSLT(text)
			if strings.TrimSpace(info.Mp3USLT) != "" {
				info.Lyrics = append(info.Lyrics, InlineLyric{"USLT", info.Mp3USLT})
			}
		case "SYLT":
			if s := DecodeSYLT(text); strings.TrimSpace(s) != "" {
				info.Lyrics = append(info.Lyrics, InlineLyric{"SYLT", s})
			}
		case "TXXX":
			if k, v, ok := DecodeTXXX(text); ok {
				info.Mp3Text[k] = v
				if IsLyricField(k) && strings.TrimSpace(v) != "" {
					info.Lyrics = append(info.Lyrics, InlineLyric{k, v})
				}
			}
		}
	}
	sort.Slice(info.Lyrics, func(i, j int) bool {
		return lyricRank(info.Lyrics[i].Key) < lyricRank(info.Lyrics[j].Key)
	})
}

// parseID3v22 解析 ID3v2.2 的帧：3 字节 ID + 3 字节长度，没有帧 flags。
// 老 MP3/DSF 里仍有大量 v2.2 标签；旧实现按 v2.3 的 10 字节帧头推进，
// 会把帧体首字节当成尺寸高位并直接 break，导致所有字段读空。
func parseID3v22(body []byte, info *AudioInfo) {
	pos := 0
	for pos+6 <= len(body) {
		id := string(body[pos : pos+3])
		if strings.Trim(id, "\x00") == "" {
			break
		}
		size := int(body[pos+3])<<16 | int(body[pos+4])<<8 | int(body[pos+5])
		pos += 6
		if size <= 0 || pos+size > len(body) {
			break
		}
		text := body[pos : pos+size]
		pos += size
		switch id {
		case "TT2":
			info.Title = DecodeTextFrame(text)
		case "TP1":
			info.Artist = DecodeTextFrame(text)
		case "TP2":
			info.AlbumArtist = DecodeTextFrame(text)
		case "TAL":
			info.Album = DecodeTextFrame(text)
		case "TRK":
			info.Track = DecodeTextFrame(text)
		case "TPA":
			info.Disc = DecodeTextFrame(text)
		case "TCO":
			info.Genre = DecodeTextFrame(text)
		case "TYE":
			// v2.2 的年份帧：和 v2.3/2.4 一样补一条 date 注释。
			if v := strings.TrimSpace(DecodeTextFrame(text)); v != "" {
				info.Year = v
				info.Mp3Text["TYE"] = v
				if !hasComment(info, "date") {
					info.Comments = append(info.Comments, Comment{Key: "date", Value: v})
				}
			}
		case "TLE":
			// v2.2 的标准时长帧，对应 v2.3/2.4 的 TLEN。
			if v := strings.TrimSpace(DecodeTextFrame(text)); v != "" {
				info.Mp3Text["TLEN"] = v
			}
		case "PIC":
			if pic := DecodePIC(text); len(pic) > len(info.Cover) {
				info.Cover = pic
			}
		case "ULT":
			info.Mp3USLT = DecodeUSLT(text)
			if strings.TrimSpace(info.Mp3USLT) != "" {
				info.Lyrics = append(info.Lyrics, InlineLyric{"ULT", info.Mp3USLT})
			}
		case "SLT":
			if s := DecodeSYLT(text); strings.TrimSpace(s) != "" {
				info.Lyrics = append(info.Lyrics, InlineLyric{"SLT", s})
			}
		case "TXX":
			if k, v, ok := DecodeTXXX(text); ok {
				info.Mp3Text[k] = v
				if IsLyricField(k) && strings.TrimSpace(v) != "" {
					info.Lyrics = append(info.Lyrics, InlineLyric{k, v})
				}
			}
		}
	}
	sort.Slice(info.Lyrics, func(i, j int) bool {
		return lyricRank(info.Lyrics[i].Key) < lyricRank(info.Lyrics[j].Key)
	})
}

// v22ToV23ID 把 ID3v2.2 的 3 字符帧 ID 映射到 ID3v2.3 的 4 字符 ID。
// 只映射标准帧；未知帧在写回前拒绝，避免升级时静默丢弃。
// 末尾 7 个是 iTunes 早期写在 ID3v2.2 里的非标准帧（归并/排序类），
// 不映射会让这些老文件「能扫不能修」，所以按现行 v2.3 对应帧补全。
var v22ToV23ID = map[string]string{
	"BUF": "RBUF", "CNT": "PCNT", "COM": "COMM", "CRA": "AENC",
	"EQU": "EQUA", "ETC": "ETCO", "GEO": "GEOB", "IPL": "IPLS",
	"LNK": "LINK", "MCI": "MCDI", "MLL": "MLLT", "PIC": "APIC",
	"POP": "POPM", "REV": "RVRB", "RVA": "RVAD", "SLT": "SYLT",
	"STC": "SYTC", "TAL": "TALB", "TBP": "TBPM", "TCM": "TCOM",
	"TCO": "TCON", "TCR": "TCOP", "TDY": "TDLY", "TEN": "TENC",
	"TFT": "TFLT", "TIM": "TIME", "TKE": "TKEY", "TLA": "TLAN",
	"TLE": "TLEN", "TMT": "TMED", "TOA": "TOPE", "TOF": "TOFN",
	"TOL": "TOLY", "TOR": "TORY", "TOT": "TOAL", "TP1": "TPE1",
	"TP2": "TPE2", "TP3": "TPE3", "TP4": "TPE4", "TPA": "TPOS",
	"TPB": "TPUB", "TRC": "TSRC", "TRD": "TRDA", "TRK": "TRCK",
	"TSI": "TSIZ", "TSS": "TSSE", "TT1": "TIT1", "TT2": "TIT2",
	"TT3": "TIT3", "TXT": "TEXT", "TXX": "TXXX", "TYE": "TYER",
	"UFI": "UFID", "ULT": "USLT", "WAF": "WOAF", "WAR": "WOAR",
	"WAS": "WOAS", "WCM": "WCOM", "WCP": "WCOP", "WPB": "WPUB",
	"WXX": "WXXX",
	"TCP": "TCMP", "TDA": "TDAT", "TST": "TSOT", "TSP": "TSOP",
	"TSA": "TSOA", "TS2": "TSO2", "TSC": "TSOC",
}

func v22PICToAPIC(body []byte) ([]byte, error) {
	if len(body) < 5 {
		return nil, errors.New("ID3v2.2 PIC 帧截断")
	}
	enc := body[0]
	format := strings.ToUpper(strings.TrimSpace(string(body[1:4])))
	mime := "image/jpeg"
	switch format {
	case "PNG":
		mime = "image/png"
	case "GIF":
		mime = "image/gif"
	case "BMP":
		mime = "image/bmp"
	}
	// v2.2: enc + 3 字节图片格式 + 类型 + 描述/数据
	// v2.3: enc + MIME 字符串 + 0 + 类型 + 描述/数据
	out := []byte{enc}
	out = append(out, []byte(mime)...)
	out = append(out, 0, body[4])
	out = append(out, body[5:]...)
	return out, nil
}

// SplitFramesV22 解析 ID3v2.2 帧并直接转换为 v2.3 帧。
func SplitFramesV22(body []byte) ([]id3Frame, error) {
	var out []id3Frame
	pos := 0
	for pos+6 <= len(body) {
		id := string(body[pos : pos+3])
		if strings.Trim(id, "\x00") == "" {
			break
		}
		size := int(body[pos+3])<<16 | int(body[pos+4])<<8 | int(body[pos+5])
		next := pos + 6 + size
		if next < pos || next > len(body) {
			return nil, fmt.Errorf("ID3v2.2 帧 %q 声明长度越界，已拒绝写入", id)
		}
		payload := body[pos+6 : next]
		mapped, ok := v22ToV23ID[id]
		if !ok {
			return nil, fmt.Errorf("ID3v2.2 帧 %q 没有对应的 ID3v2.3 帧，已拒绝无损升级", id)
		}
		if id == "PIC" {
			converted, err := v22PICToAPIC(payload)
			if err != nil {
				return nil, err
			}
			payload = converted
		}
		out = append(out, id3Frame{ID: mapped, Body: payload})
		pos = next
	}
	for _, b := range body[pos:] {
		if b != 0 {
			return nil, errors.New("ID3v2.2 标签尾部存在无法保留的数据")
		}
	}
	return out, nil
}

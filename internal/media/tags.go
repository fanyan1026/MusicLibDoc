package media

// 标签读写：FLAC 的 Vorbis Comment、MP3 的 ID3v2。用于读取音频里的内嵌歌词、
// 标题/艺人/专辑，以及把歌词写回内嵌（写入时按“只留一份 LYRICS”的规则清理）。

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf16"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"github.com/fanyan1026/MusicLibDoc/internal/tagio"
)

type Comment struct {
	Key   string
	Value string
}

type Pic struct {
	Mime string
	Data []byte
}

type AudioInfo struct {
	Path        string
	Format      string // flac / mp3 / other
	StreamMD5   string // FLAC STREAMINFO 里的原始 PCM MD5（小写 hex；全 0 时为空）
	Title       string
	Artist      string
	AlbumArtist string
	Album       string
	Track       string
	Duration    float64
	// DurationDeclared 表示 Duration 来自文件头的明确声明（如 MP3 的 Xing 帧数），
	// 而不是按文件大小估算。前者可以用来判断文件是否完整，后者不行。
	DurationDeclared bool
	Rate             int
	Bits             int
	Channels         int
	Codec            string // 音频编码：aac / alac / mp3 / flac ...（用于试听兼容性判断）
	Lyrics           []InlineLyric
	Cover            []byte
	Size             int64
	MTime            int64
	Comments         []Comment
	Mp3Text          map[string]string
	Mp3USLT          string
}

type InlineLyric struct {
	Key  string
	Text string
}

var lyricExempt = map[string]bool{"lyricist": true, "lyric_writer": true, "lyric-writer": true, "lyricwriter": true}

// IsLyricField 判断一个标签键是不是“歌词类”字段（含 lyric 字样，排除作词人）。
func IsLyricField(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	if lyricExempt[k] {
		return false
	}
	if strings.Contains(k, "lyric") {
		return true
	}
	if k == "uslt" || k == "sylt" || k == "unsyncedlyrics" || k == "syncedlyrics" {
		return true
	}
	return false
}

// lyricRank 用于挑“主要歌词字段”：LYRICS 优先，其次 unsynced 之类。
func lyricRank(key string) int {
	k := strings.ToLower(strings.TrimSpace(key))
	switch k {
	case "lyrics":
		return 0
	case "unsyncedlyrics", "unsynced_lyrics":
		return 1
	case "syncedlyrics":
		return 2
	case "uslt":
		return 3
	}
	return 4
}

// ---------------- FLAC ----------------

func ReadFLAC(path string) (*AudioInfo, error) {
	f, err := os.Open(path) // #nosec G304 -- path 为已入库音频文件，API 层入口已做音乐根目录校验
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	hdr := make([]byte, 4)
	// 必须用 io.ReadFull：os.File.Read 允许短读，只读到 2~3 字节时不会报错，
	// 会把残缺的 FLAC 头/元数据块当成完整块解析，得到错误的采样率或坏封面。
	if _, err := io.ReadFull(f, hdr); err != nil || string(hdr) != "fLaC" {
		return nil, errors.New("不是有效的 FLAC 文件")
	}
	info := &AudioInfo{Path: path, Format: "flac", Size: st.Size(), MTime: st.ModTime().Unix()}
	for {
		h := make([]byte, 4)
		if _, err := io.ReadFull(f, h); err != nil {
			break
		}
		last := h[0]&0x80 != 0
		btype := h[0] & 0x7F
		length := int(h[1])<<16 | int(h[2])<<8 | int(h[3])
		body := make([]byte, length)
		if _, err := io.ReadFull(f, body); err != nil {
			break
		}
		switch btype {
		case 0:
			if len(body) >= 34 {
				rate := uint32(body[10])<<12 | uint32(body[11])<<4 | uint32(body[12])>>4
				channels := int((body[12]>>1)&0x07) + 1
				bits := int((body[12]&0x01)<<4|body[13]>>4) + 1
				total := uint64(body[13]&0x0F)<<32 | uint64(body[14])<<24 | uint64(body[15])<<16 | uint64(body[16])<<8 | uint64(body[17])
				info.Rate, info.Channels, info.Bits = int(rate), channels, bits
				if rate > 0 {
					info.Duration = float64(total) / float64(rate)
				}
				md5sum := body[18:34]
				zero := true
				for _, b := range md5sum {
					if b != 0 {
						zero = false
						break
					}
				}
				if !zero {
					info.StreamMD5 = hex.EncodeToString(md5sum)
				}
			}
		case 4:
			info.Comments = ParseVorbis(body)
		case 6:
			pic := ParsePicture(body)
			if pic != nil && (info.Cover == nil || len(pic.Data) > len(info.Cover)) {
				info.Cover = pic.Data
			}
		}
		if last {
			break
		}
	}
	applyVorbisComments(info, info.Comments)
	return info, nil
}

// sortLyrics 按歌词类型优先级排序（同步歌词优先、纯文本靠后）。
func sortLyrics(info *AudioInfo) {
	sort.Slice(info.Lyrics, func(i, j int) bool {
		return lyricRank(info.Lyrics[i].Key) < lyricRank(info.Lyrics[j].Key)
	})
}

func ParseVorbis(body []byte) []Comment {
	if len(body) < 8 {
		return nil
	}
	vlen := int(binary.LittleEndian.Uint32(body[0:4]))
	pos := 4 + vlen
	if pos+4 > len(body) {
		return nil
	}
	count := int(binary.LittleEndian.Uint32(body[pos : pos+4]))
	pos += 4
	var out []Comment
	for i := 0; i < count && pos+4 <= len(body); i++ {
		l := int(binary.LittleEndian.Uint32(body[pos : pos+4]))
		pos += 4
		if pos+l > len(body) {
			break
		}
		s := string(body[pos : pos+l])
		pos += l
		if idx := strings.Index(s, "="); idx > 0 {
			out = append(out, Comment{s[:idx], s[idx+1:]})
		}
	}
	return out
}

func ParsePicture(body []byte) *Pic {
	if len(body) < 8 {
		return nil
	}
	pos := 4 // picture type + mime len
	mimeLen := int(binary.BigEndian.Uint32(body[4:8]))
	pos = 8
	if pos+mimeLen+4 > len(body) {
		return nil
	}
	mime := string(body[pos : pos+mimeLen])
	pos += mimeLen
	descLen := int(binary.BigEndian.Uint32(body[pos : pos+4]))
	// 先校验再累加。descLen 来自外部数据：32 位平台上超大值会让 int 溢出成
	// 负数，pos 反而回退，后面的切片越界 panic。本项目只支持 64 位，但校验
	// 前移成本为零；同时把后续要读的 20 字节（尺寸信息 + 数据长度）一并留够。
	if descLen < 0 || int64(pos)+4+int64(descLen)+20 > int64(len(body)) {
		return nil
	}
	pos += 4 + descLen
	if pos+20 > len(body) {
		return nil
	}
	pos += 16 // width/height/depth/colors
	dataLen := int(binary.BigEndian.Uint32(body[pos : pos+4]))
	pos += 4
	if pos+dataLen > len(body) || dataLen <= 0 {
		return nil
	}
	return &Pic{Mime: mime, Data: body[pos : pos+dataLen]}
}

func BuildVorbis(comments []Comment) []byte {
	var body []byte
	vendor := []byte("MusicLibDoc (Go)")
	tmp := make([]byte, 4)
	binary.LittleEndian.PutUint32(tmp, uint32FromInt(len(vendor)))
	body = append(body, tmp...)
	body = append(body, vendor...)
	binary.LittleEndian.PutUint32(tmp, uint32FromInt(len(comments)))
	body = append(body, tmp...)
	for _, c := range comments {
		s := []byte(c.Key + "=" + c.Value)
		binary.LittleEndian.PutUint32(tmp, uint32FromInt(len(s)))
		body = append(body, tmp...)
		body = append(body, s...)
	}
	return body
}

func MakeID3Frame(ver byte, id string, body []byte) []byte {
	out := append([]byte(nil), []byte(id)...)
	var size [4]byte
	if ver == 4 {
		n := len(body)
		size[0], size[1], size[2], size[3] = byteFromInt(n>>21)&0x7F, byteFromInt(n>>14)&0x7F, byteFromInt(n>>7)&0x7F, byteFromInt(n)&0x7F
	} else {
		binary.BigEndian.PutUint32(size[:], uint32FromInt(len(body)))
	}
	out = append(out, size[:]...)
	out = append(out, 0, 0)
	out = append(out, body...)
	return out
}

func APICFrameVersion(ver byte, cover []byte) []byte {
	normalized, mime, err := NormalizeCoverForEmbedding(cover)
	if err == nil {
		cover = normalized
	} else {
		// RewriteMP3 会在写文件前返回此错误；这里的回退只保证直接构造帧时
		// 不把未知或尚未转换的格式伪装成 JPEG。
		mime = EmbeddedCoverMIME(cover)
		if mime == "" {
			mime = "application/octet-stream"
		}
	}
	body := []byte{0} // ISO-8859-1
	body = append(body, []byte(mime)...)
	body = append(body, 0, 3) // 封面图
	body = append(body, []byte("Cover")...)
	body = append(body, 0)
	body = append(body, cover...)
	return MakeID3Frame(ver, "APIC", body)
}

func BuildPicture(cover []byte) []byte {
	normalized, mime, err := NormalizeCoverForEmbedding(cover)
	if err == nil {
		cover = normalized
	} else {
		// 保持声明与原始字节一致；有效 GIF/WebP 上面已成功转换为 JPEG。
		mime = EmbeddedCoverMIME(cover)
		if mime == "" {
			mime = "application/octet-stream"
		}
	}
	var b []byte
	tmp := make([]byte, 4)
	binary.BigEndian.PutUint32(tmp, 3) // front cover
	b = append(b, tmp...)
	binary.BigEndian.PutUint32(tmp, uint32FromInt(len(mime)))
	b = append(b, tmp...)
	b = append(b, mime...)
	binary.BigEndian.PutUint32(tmp, 0) // empty description
	b = append(b, tmp...)
	for i := 0; i < 4; i++ { // w/h/depth/colors 未知填 0
		b = append(b, 0, 0, 0, 0)
	}
	binary.BigEndian.PutUint32(tmp, uint32FromInt(len(cover)))
	b = append(b, tmp...)
	b = append(b, cover...)
	return b
}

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
					if len(payload) >= 4 {
						if n := binary.BigEndian.Uint16(payload[2:4]); n > 0 {
							info.Track = fmt.Sprintf("%d", n)
						}
					}
				default:
					if text == "" && len(payload) > 0 {
						text = M4AText(dtyp, payload)
					}
				}
			}
			cpos = cnext
		}
		switch typ {
		case "\xa9nam":
			info.Title = text
		case "\xa9ART":
			info.Artist = text
		case "aART":
			// 与 title/artist 一致取最后一份非空值：历史文件可能同时有
			// moov/meta 和 udta/meta 两份标签，后写的 udta 才是新值。
			// 以前「第一个非空」会拿到 direct meta 里的旧 albumartist，
			// 写入后回读校验永远失败。
			if text != "" {
				info.AlbumArtist = text
			}
		case "\xa9alb":
			info.Album = text
		case "\xa9lyr":
			if strings.TrimSpace(text) != "" {
				info.Lyrics = append(info.Lyrics, InlineLyric{"LYRICS", text})
			}
		}
		pos = next
	}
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
		// 没有 moov 时不报错，保持旧行为：返回已知的路径/大小/时长信息。
		return info, nil
	}

	var walk func(start, end int)
	walk = func(start, end int) {
		for pos := start; pos+8 <= end; {
			typ, body, next, ok := MP4BoxAt(moovBox, pos, end)
			if !ok {
				return
			}
			switch typ {
			case "moov", "udta":
				walk(body, next)
			case "meta":
				// 标准 FullBox 跳 4 字节 version/flags；QuickTime 裸 meta 不跳。
				if inner := M4AMetaInnerStart(moovBox, body, next); inner < next {
					walk(inner, next)
				}
			case "ilst":
				ParseM4AILST(moovBox, body, next, info)
			case "mvhd":
				ParseM4AMVHD(moovBox, body, next, info)
			}
			pos = next
		}
	}
	walk(0, len(moovBox))
	info.Codec = M4ACodec(moovBox)
	return info, nil
}

// ---------------- MP3 / ID3v2 ----------------

type id3Frame struct {
	ID   string
	Body []byte
}

func Syncsafe(b []byte) int {
	return int(b[0])<<21 | int(b[1])<<14 | int(b[2])<<7 | int(b[3])
}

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
			const maxID3Body = 32 << 20
			bodySize := size
			if bodySize > maxID3Body {
				bodySize = maxID3Body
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
				// 末尾的 ID3v1 不是音频数据，算码率时长时不能计入。
				if audioBytes > 128 {
					audioBytes -= 128
				}
			}
			parseID3v1(tail, info)
		}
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
		return strings.TrimSpace(DecodePayload(0, b))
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

// ParseID3 解析 ID3v2 帧体；调用方没有传标签头 flags 时按无 unsync 处理。
func ParseID3(body []byte, ver byte, info *AudioInfo) {
	ParseID3WithHeader(body, ver, 0, info)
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
			size = Syncsafe(body[pos+4 : pos+8])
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
		case "TDRC", "TYER":
			// 年份：ID3v2.4 写 TDRC，老文件是 TYER。统一补一条 date 注释，
			// 让只认 date/year 的整理与展示逻辑不至于把「年」这一层算空。
			if v := strings.TrimSpace(DecodeTextFrame(text)); v != "" {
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
		case "TYE":
			// v2.2 的年份帧：和 v2.3/2.4 一样补一条 date 注释。
			if v := strings.TrimSpace(DecodeTextFrame(text)); v != "" {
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

func EncodeID3Text(ver byte, text string) (byte, []byte) {
	if ver == 4 {
		return 3, []byte(text)
	}
	units := utf16.Encode([]rune(text))
	raw := []byte{0xFF, 0xFE} // v2.3 使用带 BOM 的 UTF-16LE。
	for _, u := range units {
		raw = append(raw, byteFromUint16(u), byteFromUint16(u>>8))
	}
	return 1, raw
}

func TextFrame(id, text string) []byte {
	return TextFrameVersion(3, id, text)
}

func TextFrameVersion(ver byte, id, text string) []byte {
	enc, raw := EncodeID3Text(ver, text)
	payload := append([]byte{enc}, raw...)
	return MakeID3Frame(ver, id, payload)
}

func TXXXFrame(key, value string) []byte {
	return txxxFrameVersion(3, key, value)
}

func txxxFrameVersion(ver byte, key, value string) []byte {
	enc, encodedKey := EncodeID3Text(ver, key)
	_, encodedValue := EncodeID3Text(ver, value)
	payload := append([]byte{enc}, encodedKey...)
	if ver == 3 {
		payload = append(payload, 0, 0)
	} else {
		payload = append(payload, 0)
	}
	payload = append(payload, encodedValue...)
	return MakeID3Frame(ver, "TXXX", payload)
}

func usltFrameVersion(ver byte, text string) []byte {
	enc, descriptor := EncodeID3Text(ver, "MusicLibDoc")
	_, encodedText := EncodeID3Text(ver, text)
	payload := []byte{enc}
	payload = append(payload, []byte("eng")...)
	payload = append(payload, descriptor...)
	if ver == 3 {
		payload = append(payload, 0, 0)
	} else {
		payload = append(payload, 0)
	}
	payload = append(payload, encodedText...)
	return MakeID3Frame(ver, "USLT", payload)
}

// ID3TagForRewrite 校验当前重写器能够无损处理的 ID3 结构。
// 不支持的扩展头、反同步和帧标志必须在碰源文件前拒绝，避免解析失败后静默丢帧。
func ID3TagForRewrite(data []byte) (audioStart, bodyEnd int, ver byte, err error) {
	if len(data) < 3 || string(data[:3]) != "ID3" {
		return 0, 0, 0, nil
	}
	if len(data) < 10 {
		return 0, 0, 0, errors.New("ID3 标签头截断，已拒绝写入")
	}
	ver = data[3]
	if ver == 2 {
		// v2.2 支持读取，但写回统一升级为 v2.3：先完整校验帧，未知帧
		// 直接拒绝，避免升级过程中静默丢字段。
		if data[5] != 0 {
			return 0, 0, 0, errors.New("ID3v2.2 的压缩/反同步标签暂不支持无损升级")
		}
		for _, b := range data[6:10] {
			if b&0x80 != 0 {
				return 0, 0, 0, errors.New("ID3 标签长度不是合法的 Syncsafe 整数")
			}
		}
		size := Syncsafe(data[6:10])
		bodyEnd = 10 + size
		audioStart = bodyEnd
		if bodyEnd < 10 || audioStart > len(data) {
			return 0, 0, 0, errors.New("ID3 标签声明长度超过文件实际大小，已拒绝写入")
		}
		if _, err := SplitFramesV22(data[10:bodyEnd]); err != nil {
			return 0, 0, 0, err
		}
		return audioStart, bodyEnd, ver, nil
	}
	if ver != 3 && ver != 4 {
		return 0, 0, 0, fmt.Errorf("暂不支持重写 ID3v2.%d 标签", ver)
	}
	flags := data[5]
	if (ver == 3 && flags != 0) || (ver == 4 && flags&^0x10 != 0) {
		return 0, 0, 0, errors.New("ID3 扩展头、反同步或其它标签标志暂不支持无损重写")
	}
	for _, b := range data[6:10] {
		if b&0x80 != 0 {
			return 0, 0, 0, errors.New("ID3 标签长度不是合法的 Syncsafe 整数")
		}
	}
	size := Syncsafe(data[6:10])
	bodyEnd = 10 + size
	audioStart = bodyEnd
	if flags&0x10 != 0 {
		audioStart += 10
	}
	if bodyEnd < 10 || audioStart < bodyEnd || audioStart > len(data) {
		return 0, 0, 0, errors.New("ID3 标签声明长度超过文件实际大小，已拒绝写入")
	}
	if flags&0x10 != 0 && string(data[audioStart-10:audioStart-7]) != "3DI" {
		return 0, 0, 0, errors.New("ID3 footer 截断或损坏，已拒绝写入")
	}
	for pos := 10; pos < bodyEnd; {
		if bodyEnd-pos < 10 {
			for _, b := range data[pos:bodyEnd] {
				if b != 0 {
					return 0, 0, 0, errors.New("ID3 帧头截断，已拒绝写入")
				}
			}
			break
		}
		id := string(data[pos : pos+4])
		if strings.Trim(id, "\x00") == "" {
			for _, b := range data[pos:bodyEnd] {
				if b != 0 {
					return 0, 0, 0, errors.New("ID3 padding 中存在无法保留的数据")
				}
			}
			break
		}
		if data[pos+8] != 0 || data[pos+9] != 0 {
			return 0, 0, 0, fmt.Errorf("ID3 帧 %q 使用了暂不支持无损重写的压缩、反同步或其它标志", id)
		}
		var frameSize int
		if ver == 4 {
			for _, b := range data[pos+4 : pos+8] {
				if b&0x80 != 0 {
					return 0, 0, 0, fmt.Errorf("ID3 帧 %q 长度不是合法的 Syncsafe 整数", id)
				}
			}
			frameSize = Syncsafe(data[pos+4 : pos+8])
		} else {
			frameSize = int(binary.BigEndian.Uint32(data[pos+4 : pos+8]))
		}
		next := pos + 10 + frameSize
		if frameSize < 0 || next < pos || next > bodyEnd {
			return 0, 0, 0, fmt.Errorf("ID3 帧 %q 声明长度越界，已拒绝写入", id)
		}
		pos = next
	}
	return audioStart, bodyEnd, ver, nil
}

// RewriteMP3 用给定的文本帧/USLT 重建同版本 ID3 标签，音频数据原样保留。
// 无源标签时默认 ID3v2.3；v2.3 文本使用 UTF-16LE，v2.4 使用 UTF-8。
func RewriteMP3(path string, texts map[string]string, uslt *string, dropLyric bool, cover []byte) error {
	if len(cover) > 0 {
		normalized, _, err := NormalizeCoverForEmbedding(cover)
		if err != nil {
			return err
		}
		cover = normalized
	}
	src, err := os.Open(path) // #nosec G304 -- path 为已入库音频文件，写回前由调用方做音乐根目录校验
	if err != nil {
		return err
	}
	defer src.Close()
	head := make([]byte, 10)
	n, _ := io.ReadFull(src, head)
	if n >= 3 && string(head[:3]) == "ID3" && n < 10 {
		return errors.New("ID3 标签头截断，已拒绝写入")
	}
	tagData := head
	audioStart := 0
	if string(head[:3]) == "ID3" {
		size := Syncsafe(head[6:10])
		extra := size
		if head[5]&0x10 != 0 {
			extra += 10
		}
		rest := make([]byte, extra)
		if _, err := io.ReadFull(src, rest); err != nil {
			return errors.New("ID3 标签读取失败，已拒绝写入")
		}
		tagData = append(head, rest...)
		audioStart = len(tagData)
	}
	var frames []id3Frame
	end, bodyEnd, ver, err := ID3TagForRewrite(tagData)
	if err != nil {
		return err
	}
	if end > 0 {
		if ver == 2 {
			var splitErr error
			frames, splitErr = SplitFramesV22(tagData[10:bodyEnd])
			if splitErr != nil {
				return splitErr
			}
			ver = 3 // v2.2 写回统一升级为 v2.3
		} else {
			frames = SplitFrames(tagData[10:bodyEnd], ver)
		}
	} else {
		ver = 3
	}
	var kept []id3Frame
	for _, fr := range frames {
		if dropLyric && (fr.ID == "USLT" || fr.ID == "SYLT") {
			continue
		}
		if dropLyric && fr.ID == "TXXX" {
			if k, _, ok := DecodeTXXX(fr.Body); ok && IsLyricField(k) {
				continue
			}
		}
		// albumartist 统一走 TPE2：旧版本写过的 TXXX:albumartist 在这里丢掉，
		// 否则同一字段两种表示并存，读取可能拿到旧 TXXX 值。
		if fr.ID == "TXXX" && texts["albumartist"] != "" {
			if k, _, ok := DecodeTXXX(fr.Body); ok && strings.EqualFold(strings.TrimSpace(k), "albumartist") {
				continue
			}
		}
		// 只替换本次真正要改的帧。只嵌封面/只写歌词时 texts 为空，
		// 原有标题、歌手、专辑必须原样保留，不能静默清空元数据。
		switch fr.ID {
		case "TIT2":
			if _, ok := texts["title"]; ok {
				continue
			}
		case "TPE1":
			if _, ok := texts["artist"]; ok {
				continue
			}
		case "TALB":
			if _, ok := texts["album"]; ok {
				continue
			}
		case "TPE2":
			if _, ok := texts["albumartist"]; ok {
				continue
			}
		}
		if len(cover) > 0 && fr.ID == "APIC" && apicReplaceable(fr.Body) {
			continue
		}
		kept = append(kept, fr)
	}
	var body []byte
	for _, fr := range kept {
		body = append(body, MakeID3Frame(ver, fr.ID[:4], fr.Body)...)
	}
	if v, ok := texts["title"]; ok && v != "" {
		body = append(body, TextFrameVersion(ver, "TIT2", v)...)
	}
	if v, ok := texts["artist"]; ok && v != "" {
		body = append(body, TextFrameVersion(ver, "TPE1", v)...)
	}
	if v, ok := texts["album"]; ok && v != "" {
		body = append(body, TextFrameVersion(ver, "TALB", v)...)
	}
	if v, ok := texts["albumartist"]; ok && v != "" {
		body = append(body, TextFrameVersion(ver, "TPE2", v)...)
	}
	if len(cover) > 0 {
		body = append(body, APICFrameVersion(ver, cover)...)
	}
	if uslt != nil && strings.TrimSpace(*uslt) != "" {
		body = append(body, usltFrameVersion(ver, *uslt)...)
	}
	for k, v := range texts {
		// 只补上面没有显式写过的字段：albumartist 已写成 TPE2，cover/lyrics
		// 走专用帧，不能再用 TXXX 复制一份。
		if k == "title" || k == "artist" || k == "album" || k == "albumartist" ||
			k == "cover" || k == "lyrics" || v == "" || IsLyricField(k) {
			continue
		}
		body = append(body, txxxFrameVersion(ver, k, v)...)
	}
	var tag []byte
	tag = append(tag, "ID3"...)
	tag = append(tag, ver, 0, 0) // 保留源主版本，无扩展标志/footer。
	ss := len(body)
	if ss > 0x0FFFFFFF {
		return fmt.Errorf("ID3 标签体超过 28 位上限：%d 字节", ss)
	}
	tag = append(tag, byteFromInt(ss>>21)&0x7F, byteFromInt(ss>>14)&0x7F, byteFromInt(ss>>7)&0x7F, byteFromInt(ss)&0x7F)
	tag = append(tag, body...)
	st, err := src.Stat()
	if err != nil {
		return err
	}
	audioBytes := st.Size() - int64(audioStart)
	if audioBytes < 0 {
		return errors.New("ID3 标签长度超过文件实际大小，已拒绝写入")
	}
	// 文件尾如果有 ID3v1，那 128 字节要先从音频正文里扣掉，再用新值重写，
	// 否则老播放器/车机仍显示旧标题。
	v1, hasV1 := readID3v1(path)
	copyBytes := audioBytes
	if hasV1 {
		copyBytes -= 128
		if copyBytes < 0 {
			return errors.New("ID3v1 标签长度超过文件实际大小，已拒绝写入")
		}
	}
	return writeAtomicStream(path, func(w io.Writer) error {
		if _, err := w.Write(tag); err != nil {
			return err
		}
		// 无 ID3v2 时 audioStart 为 0，但上面读标签头已把文件偏移推到 10；
		// 必须显式 Seek 回标签结束处，否则会把文件开头 10 字节音频丢掉（P0）。
		if _, err := src.Seek(int64(audioStart), io.SeekStart); err != nil {
			return err
		}
		n, err := io.CopyN(w, src, copyBytes)
		if err != nil {
			return err
		}
		// 第二道保险：实际搬过来的音频字节数必须等于「原文件大小 - 标签长度」，
		// 少一个字节也不提交，避免截断型损坏被 verifyStagedTags 放过。
		if n != copyBytes {
			return fmt.Errorf("音频数据长度不符（实际 %d 字节，应为 %d），已放弃提交", n, copyBytes)
		}
		if hasV1 {
			if _, err := w.Write(buildID3v1(v1, texts)); err != nil {
				return err
			}
		}
		// Windows 上打开着的文件不能 rename；复制完必须先关源文件。
		return src.Close()
	})
}

// apicReplaceable 判断这条 APIC（封面）帧是否可以被新封面覆盖。
// APIC 体：编码(1) + MIME(0结尾) + 描述(0结尾) + 图片类型(1) + 图片数据。
// 3=front cover，0=other 会被替换；封底(4)、内页(5)、艺人照(8) 等保留。
func apicReplaceable(body []byte) bool {
	if len(body) < 4 {
		return true
	}
	pos := 1
	for ; pos < len(body); pos++ {
		if body[pos] == 0 {
			pos++
			break
		}
	}
	if pos >= len(body) {
		return true
	}
	// APIC 顺序是 mime NUL → pictureType(1) → description，pictureType 紧跟
	// mime 终止符。以前按 description 解析，会把图片首字节当成类型，
	// 旧封面永远判成「不可替换」，替换后留下两个 APIC。
	pt := body[pos]
	return pt == 3 || pt == 0
}

func SplitFrames(body []byte, ver byte) []id3Frame {
	var out []id3Frame
	pos := 0
	for pos+10 <= len(body) {
		id := string(body[pos : pos+4])
		if strings.Trim(id, "\x00") == "" {
			break
		}
		var size int
		if ver >= 4 {
			size = Syncsafe(body[pos+4 : pos+8])
		} else {
			size = int(binary.BigEndian.Uint32(body[pos+4 : pos+8]))
		}
		pos += 10
		if size < 0 || pos+size > len(body) {
			break
		}
		out = append(out, id3Frame{ID: id, Body: body[pos : pos+size]})
		pos += size
	}
	return out
}

// writeAtomicStream 用于大文件重写：音频正文直接 io.Copy 到临时文件，
// 不再把整个音频读进内存再复制一份。MP3/FLAC 这类“头小、正文大”的格式
// 峰值从 2~3 倍文件大小降到只占标签/元数据大小。
func writeAtomicStream(path string, fn func(io.Writer) error) error {
	mode := os.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode()
	}
	return writeAtomicStreamMode(path, mode, fn)
}

func syncDirBestEffort(path string) {
	d, err := os.Open(path) // #nosec G304 -- path 是调用方刚写入文件的父目录，仅用于目录 fsync
	if err != nil {
		store.Logf("WARN", "Failed to open directory for fsync: "+path+"："+err.Error())
		return
	}
	if err := d.Sync(); err != nil {
		store.Logf("WARN", "Directory fsync failed: "+path+"："+err.Error())
	}
	_ = d.Close()
}

func writeAtomicStreamMode(path string, mode os.FileMode, fn func(io.Writer) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".ldtmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if err := fn(f); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	// exFAT/NTFS/SMB/CIFS 不支持 chmod，权限设置失败不能阻断写标签。
	_ = f.Chmod(mode)
	// rename 前刷文件内容；目录同步放在 rename 后 best-effort，减少掉电后
	// “目录项已更新、内容没落盘”的空文件窗口。
	// SMB/NFS/exFAT 常在 sync 阶段才报 ENOSPC/EIO，这里必须把错误当成写失败，
	// 否则未落盘的半截内容会被 rename 成正式文件。
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	store.PreserveOwner(tmp, path)
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	syncDirBestEffort(filepath.Dir(path))
	return nil
}

// ReadAudio 统一入口，按扩展名分发。
func ReadAudio(path string) (info *AudioInfo, err error) {
	ext := strings.ToLower(filepath.Ext(path))
	defer func() {
		if err == nil || tagio.KindOf(err) != "" {
			return
		}
		err = &tagio.Error{
			Kind:    tagio.KindReadFailed,
			Op:      "read",
			Format:  ext,
			Message: err.Error(),
			Cause:   err,
		}
	}()
	if !tagio.CapsFor(ext).Read {
		return nil, &tagio.Error{
			Kind:    tagio.KindUnsupportedFormat,
			Op:      "read",
			Format:  ext,
			Message: "暂不支持该音频格式",
		}
	}
	// 0 字节文件不是可解析音频。部分容器解析器对空文件很宽容，会返回空元数据
	// 而不是报错；这里统一拒绝，避免扫描把空壳当成正常曲目。
	if info, statErr := os.Stat(path); statErr != nil {
		return nil, statErr
	} else if info.Size() == 0 {
		return nil, &tagio.Error{
			Kind:    tagio.KindReadFailed,
			Op:      "read",
			Format:  ext,
			Message: "音频文件为空",
		}
	}
	switch ext {
	case ".flac":
		return ReadFLAC(path)
	case ".mp3":
		return ReadMP3(path)
	case ".m4a", ".m4b", ".mp4":
		return ReadM4A(path)
	case ".wav":
		return ReadWAV(path)
	case ".ape":
		return ReadAPE(path)
	case ".dsf":
		return ReadDSF(path)
	case ".dff":
		return ReadDFF(path)
	case ".ogg", ".opus", ".oga":
		return ReadOgg(path)
	case ".wma", ".asf":
		return ReadWMA(path)
	}
	return nil, &tagio.Error{
		Kind:    tagio.KindUnsupportedFormat,
		Op:      "read",
		Format:  ext,
		Message: "暂不支持该音频格式",
	}
}

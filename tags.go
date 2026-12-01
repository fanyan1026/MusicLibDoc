package main

// 标签读写：FLAC 的 Vorbis Comment、MP3 的 ID3v2。用于读取音频里的内嵌歌词、
// 标题/艺人/专辑，以及把歌词写回内嵌（写入时按“只留一份 LYRICS”的规则清理）。

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"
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
	Title       string
	Artist      string
	AlbumArtist string
	Album       string
	Duration    float64
	Rate        int
	Bits        int
	Channels    int
	Codec       string // 音频编码：aac / alac / mp3 / flac ...（用于试听兼容性判断）
	Lyrics      []InlineLyric
	Cover       []byte
	Size        int64
	MTime       int64
	Comments    []Comment
	Mp3Text     map[string]string
	Mp3USLT     string
}

type InlineLyric struct {
	Key  string
	Text string
}

var lyricExempt = map[string]bool{"lyricist": true, "lyric_writer": true, "lyric-writer": true, "lyricwriter": true}

// isLyricField 判断一个标签键是不是“歌词类”字段（含 lyric 字样，排除作词人）。
func isLyricField(key string) bool {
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

func readFLAC(path string) (*AudioInfo, error) {
	f, err := os.Open(path)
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
			if len(body) >= 18 {
				rate := uint32(body[10])<<12 | uint32(body[11])<<4 | uint32(body[12])>>4
				channels := int((body[12]>>1)&0x07) + 1
				bits := int((body[12]&0x01)<<4|body[13]>>4) + 1
				total := uint64(body[13]&0x0F)<<32 | uint64(body[14])<<24 | uint64(body[15])<<16 | uint64(body[16])<<8 | uint64(body[17])
				info.Rate, info.Channels, info.Bits = int(rate), channels, bits
				if rate > 0 {
					info.Duration = float64(total) / float64(rate)
				}
			}
		case 4:
			info.Comments = parseVorbis(body)
		case 6:
			pic := parsePicture(body)
			if pic != nil && (info.Cover == nil || len(pic.Data) > len(info.Cover)) {
				info.Cover = pic.Data
			}
		}
		if last {
			break
		}
	}
	for _, c := range info.Comments {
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
		}
		if isLyricField(c.Key) && strings.TrimSpace(c.Value) != "" {
			info.Lyrics = append(info.Lyrics, InlineLyric{c.Key, c.Value})
		}
	}
	sort.Slice(info.Lyrics, func(i, j int) bool {
		return lyricRank(info.Lyrics[i].Key) < lyricRank(info.Lyrics[j].Key)
	})
	return info, nil
}

func parseVorbis(body []byte) []Comment {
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

func parsePicture(body []byte) *Pic {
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
	pos += 4 + descLen
	// 这里还要继续读 16 字节尺寸信息和 4 字节数据长度，总共 20 字节；
	// 原来只校验了 16，损坏封面块会在读 dataLen 时越界 panic。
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

func buildVorbis(comments []Comment) []byte {
	var body []byte
	vendor := []byte("MusicLibDoc (Go)")
	tmp := make([]byte, 4)
	binary.LittleEndian.PutUint32(tmp, uint32(len(vendor)))
	body = append(body, tmp...)
	body = append(body, vendor...)
	binary.LittleEndian.PutUint32(tmp, uint32(len(comments)))
	body = append(body, tmp...)
	for _, c := range comments {
		s := []byte(c.Key + "=" + c.Value)
		binary.LittleEndian.PutUint32(tmp, uint32(len(s)))
		body = append(body, tmp...)
		body = append(body, s...)
	}
	return body
}

func apicFrame(cover []byte) []byte {
	mime := "image/jpeg"
	if len(cover) > 8 && string(cover[1:4]) == "PNG" {
		mime = "image/png"
	} else if len(cover) > 4 && strings.HasPrefix(string(cover), "GIF8") {
		mime = "image/gif"
	}
	body := []byte{0} // ISO-8859-1
	body = append(body, []byte(mime)...)
	body = append(body, 0, 3) // 封面图
	body = append(body, []byte("Cover")...)
	body = append(body, 0)
	body = append(body, cover...)
	out := []byte("APIC")
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], uint32(len(body)))
	out = append(out, size[:]...)
	out = append(out, 0, 0)
	out = append(out, body...)
	return out
}

func buildPicture(cover []byte) []byte {
	mime := "image/jpeg"
	if len(cover) > 8 && string(cover[1:4]) == "PNG" {
		mime = "image/png"
	}
	var b []byte
	tmp := make([]byte, 4)
	binary.BigEndian.PutUint32(tmp, 3) // front cover
	b = append(b, tmp...)
	binary.BigEndian.PutUint32(tmp, uint32(len(mime)))
	b = append(b, tmp...)
	b = append(b, mime...)
	binary.BigEndian.PutUint32(tmp, 0) // empty description
	b = append(b, tmp...)
	for i := 0; i < 4; i++ { // w/h/depth/colors 未知填 0
		b = append(b, 0, 0, 0, 0)
	}
	binary.BigEndian.PutUint32(tmp, uint32(len(cover)))
	b = append(b, tmp...)
	b = append(b, cover...)
	return b
}

// ---------------- M4A / MP4 ----------------

// mp4BoxAt 读取一个 MP4 box 的头。MP4 的 box 长度可能是 32 位、64 位（size=1）
// 或“到文件尾”（size=0），损坏文件必须直接停下，不能继续按固定 8 字节往前跳。
func mp4BoxAt(data []byte, pos, end int) (typ string, body, next int, ok bool) {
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
		size = int64(binary.BigEndian.Uint64(data[pos+8 : pos+16]))
		body = pos + 16
	}
	if size < int64(body-pos) || int64(pos)+size > int64(end) {
		return "", 0, 0, false
	}
	return typ, body, int(int64(pos) + size), true
}

// m4aMetaInnerStart 返回 meta box 内子 box（hdlr/ilst/...）的起始位置。
// meta 在 ISO 标准里是 FullBox，头后 4 字节是 version/flags；但 QuickTime
// 风格和部分老封装工具会把 meta 写成普通 box，头后直接就是 hdlr/ilst。
// 两种必须都认：写死 +4 时，裸 meta 的 hdlr size 会被当成天文数字长度，
// 整个 ilst 都找不到——表现就是 M4A 字段全空，但播放器里显示正常。
//
// 判断办法：看 body 处本身是否就是一个合法的、类型为已知 meta 子 box 的
// box 头；是则按裸 meta 处理，否则按 FullBox 跳过 version/flags。
func m4aMetaInnerStart(data []byte, body, end int) int {
	if body+8 > end {
		return body
	}
	if _, _, next, ok := mp4BoxAt(data, body, end); ok && next > body {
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

func m4aText(typ uint32, payload []byte) string {
	if typ == 2 {
		return strings.Trim(decodeUTF16(payload, false), "\x00\ufeff")
	}
	return strings.Trim(string(payload), "\x00")
}

func parseM4AILST(data []byte, start, end int, info *AudioInfo) {
	for pos := start; pos+8 <= end; {
		typ, body, next, ok := mp4BoxAt(data, pos, end)
		if !ok {
			return
		}
		var text string
		for cpos := body; cpos+8 <= next; {
			ct, cbody, cnext, cok := mp4BoxAt(data, cpos, next)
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
				default:
					if text == "" && len(payload) > 0 {
						text = m4aText(dtyp, payload)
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
			if info.AlbumArtist == "" {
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

func parseM4AMVHD(data []byte, start, end int, info *AudioInfo) {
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

// m4aCodec 从 moov/trak/mdia/minf/stbl/stsd 的第一个采样条目取音频编码。
// 常见条目：mp4a（AAC）、alac（Apple Lossless）、ac-3、ec-3；alac 浏览器
// 基本不支持，需要转码才能试听。找不到时返回空串（按未知处理，不当成 alac）。
func m4aCodec(data []byte) string {
	tops := m4aParseBoxes(data, 0, len(data))
	moov := m4aFindBox(tops, "moov")
	if moov == nil {
		return ""
	}
	traks := m4aParseBoxes(data, moov.body, moov.end)
	for i := range traks {
		if traks[i].typ != "trak" {
			continue
		}
		mdia := m4aFindBox(m4aParseBoxes(data, traks[i].body, traks[i].end), "mdia")
		if mdia == nil {
			continue
		}
		minf := m4aFindBox(m4aParseBoxes(data, mdia.body, mdia.end), "minf")
		if minf == nil {
			continue
		}
		stbl := m4aFindBox(m4aParseBoxes(data, minf.body, minf.end), "stbl")
		if stbl == nil {
			continue
		}
		stsd := m4aFindBox(m4aParseBoxes(data, stbl.body, stbl.end), "stsd")
		if stsd == nil || stsd.body+8 > stsd.end {
			continue
		}
		// stsd 是 FullBox：version/flags(4) + entry_count(4)，再往后是第一个采样条目 box。
		first := m4aParseBoxes(data, stsd.body+8, stsd.end)
		if len(first) > 0 {
			return first[0].typ
		}
	}
	return ""
}

// readM4A 读取 MP4/M4A 的 ilst 文本与封面（不写回标签）。
func readM4A(path string) (*AudioInfo, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	st, _ := os.Stat(path)
	info := &AudioInfo{Path: path, Format: "m4a"}
	if st != nil {
		info.Size = st.Size()
		info.MTime = st.ModTime().Unix()
	}
	var walk func(start, end int)
	walk = func(start, end int) {
		for pos := start; pos+8 <= end; {
			typ, body, next, ok := mp4BoxAt(data, pos, end)
			if !ok {
				return
			}
			switch typ {
			case "moov", "udta":
				walk(body, next)
			case "meta":
				// 标准 FullBox 跳 4 字节 version/flags；QuickTime 裸 meta 不跳。
				if inner := m4aMetaInnerStart(data, body, next); inner < next {
					walk(inner, next)
				}
			case "ilst":
				parseM4AILST(data, body, next, info)
			case "mvhd":
				parseM4AMVHD(data, body, next, info)
			}
			pos = next
		}
	}
	if len(data) >= 8 {
		walk(0, len(data))
	}
	info.Codec = m4aCodec(data)
	return info, nil
}

// ---------------- MP3 / ID3v2 ----------------

type id3Frame struct {
	ID    string
	Body  []byte
	Large bool
}

func syncsafe(b []byte) int {
	return int(b[0])<<21 | int(b[1])<<14 | int(b[2])<<7 | int(b[3])
}

func readMP3(path string) (*AudioInfo, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	st, _ := os.Stat(path)
	info := &AudioInfo{Path: path, Format: "mp3", Mp3Text: map[string]string{}}
	if st != nil {
		info.Size = st.Size()
		info.MTime = st.ModTime().Unix()
	}
	audioStart := 0
	if len(data) >= 10 && string(data[:3]) == "ID3" {
		ver := data[3]
		size := syncsafe(data[6:10])
		footer := data[5]&0x10 != 0
		total := 10 + size
		if footer {
			total += 10
		}
		if total > len(data) {
			total = len(data)
		}
		audioStart = total
		bodyEnd := 10 + size
		if bodyEnd > len(data) {
			bodyEnd = len(data)
		}
		parseID3(data[10:bodyEnd], ver, info)
	}
	info.Duration = estimateMP3Duration(data[audioStart:])
	return info, nil
}

// decodeAPIC 解析 ID3v2 的 APIC（内嵌封面）帧。
// 帧结构：encoding(1) + mime(单字节 0 结尾) + pictureType(1) + description + 图片数据。
// 关键坑：mime 始终是 ISO-8859-1、单字节 0 终止；description 的终止符长度取决于
// encoding——UTF-16(enc 1/2) 用两个 0 字节且必须按 2 字节步进搜索，否则 ASCII
// 字符的高位 0 会和终止符拼成假的 "00 00"，导致图片数据起点错位 1 字节。
func decodeAPIC(body []byte) []byte {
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
	if !looksLikeImage(data) {
		return nil
	}
	return data
}

func parseID3(body []byte, ver byte, info *AudioInfo) {
	pos := 0
	for pos+10 <= len(body) {
		id := string(body[pos : pos+4])
		if id == "\x00\x00\x00\x00" || strings.Trim(id, "\x00") == "" {
			break
		}
		var size int
		if ver >= 4 {
			size = syncsafe(body[pos+4 : pos+8])
		} else {
			size = int(binary.BigEndian.Uint32(body[pos+4 : pos+8]))
		}
		pos += 10
		if size <= 0 || pos+size > len(body) {
			break
		}
		text := body[pos : pos+size]
		pos += size
		switch id {
		case "TIT2":
			info.Title = decodeTextFrame(text)
		case "TPE1":
			info.Artist = decodeTextFrame(text)
		case "TPE2":
			info.AlbumArtist = decodeTextFrame(text)
		case "TALB":
			info.Album = decodeTextFrame(text)
		case "APIC":
			// 内嵌封面：多张时取字节最大的那张（通常是最高分辨率的 front cover）。
			if pic := decodeAPIC(text); len(pic) > len(info.Cover) {
				info.Cover = pic
			}
		case "USLT":
			info.Mp3USLT = decodeUSLT(text)
			if strings.TrimSpace(info.Mp3USLT) != "" {
				info.Lyrics = append(info.Lyrics, InlineLyric{"USLT", info.Mp3USLT})
			}
		case "SYLT":
			if s := decodeSYLT(text); strings.TrimSpace(s) != "" {
				info.Lyrics = append(info.Lyrics, InlineLyric{"SYLT", s})
			}
		case "TXXX":
			if k, v, ok := decodeTXXX(text); ok {
				info.Mp3Text[k] = v
				if isLyricField(k) && strings.TrimSpace(v) != "" {
					info.Lyrics = append(info.Lyrics, InlineLyric{k, v})
				}
			}
		}
	}
	sort.Slice(info.Lyrics, func(i, j int) bool {
		return lyricRank(info.Lyrics[i].Key) < lyricRank(info.Lyrics[j].Key)
	})
}

func decodePayload(enc byte, payload []byte) string {
	switch enc {
	case 0:
		out, ok := decodeWith(payload, "gb18030")
		if !ok {
			return string(payload)
		}
		return strings.Trim(out, "\x00")
	case 1:
		return strings.Trim(decodeUTF16(payload, true), "\x00")
	case 2:
		return strings.Trim(decodeUTF16(payload, false), "\x00")
	default:
		return strings.Trim(string(payload), "\x00")
	}
}

func decodeTextFrame(body []byte) string {
	if len(body) < 1 {
		return ""
	}
	return decodePayload(body[0], body[1:])
}

// decodeUSLT：USLT 帧是「编码(1) + 语言码(3) + 内容描述(以 0 结尾) + 歌词正文」，
// 之前直接复用 decodeTextFrame，把语言码和描述符一起当成歌词，导出时会带
// “engMusicLibDoc\x00”这类垃圾前缀。这里先跳过 4 字节头和描述符再解码正文。
func decodeUSLT(body []byte) string {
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
	return decodePayload(enc, body[p:])
}

func decodeTXXX(body []byte) (string, string, bool) {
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
			k := decodeTextFrame(append([]byte{enc}, payload[:i]...))
			v := decodeTextFrame(append([]byte{enc}, payload[i+1:]...))
			return strings.TrimSpace(k), v, true
		}
		if sepLen == 2 && payload[i] == 0 && payload[i+1] == 0 {
			k := decodeTextFrame(append([]byte{enc}, payload[:i]...))
			v := decodeTextFrame(append([]byte{enc}, payload[i+2:]...))
			return strings.TrimSpace(k), v, true
		}
	}
	return "", "", false
}

// decodeSYLT 把同步歌词还原成普通 LRC 文本，便于统一比较。
func decodeSYLT(body []byte) string {
	if len(body) < 6 {
		return ""
	}
	enc := body[0]
	payload := body[6:]
	var sepLen int
	if enc == 1 || enc == 2 {
		sepLen = 2
	} else {
		sepLen = 1
	}
	var lines []string
	var cur []byte
	for i := 0; i+sepLen+4 <= len(payload); i++ {
		if sepLen == 1 && payload[i] == 0 {
			text := decodeTextFrame(append([]byte{enc}, cur...))
			cur = nil
			if i+5 <= len(payload) {
				ms := int(binary.BigEndian.Uint32(payload[i+1 : i+5]))
				lines = append(lines, fmt.Sprintf("[%s]%s", fmtTime(float64(ms)/1000.0), text))
			}
			i += 4
			continue
		}
		if sepLen == 2 && payload[i] == 0 && payload[i+1] == 0 {
			text := decodeTextFrame(append([]byte{enc}, cur...))
			cur = nil
			if i+6 <= len(payload) {
				ms := int(binary.BigEndian.Uint32(payload[i+2 : i+6]))
				lines = append(lines, fmt.Sprintf("[%s]%s", fmtTime(float64(ms)/1000.0), text))
			}
			i += 5
			continue
		}
		cur = append(cur, payload[i])
	}
	return strings.Join(lines, "\n")
}

var mp3Bitrates = map[int]int{1: 32, 2: 40, 3: 48, 4: 56, 5: 64, 6: 80, 7: 96, 8: 112, 9: 128,
	10: 160, 11: 192, 12: 224, 13: 256, 14: 320}

func estimateMP3Duration(audio []byte) float64 {
	for i := 0; i+4 < len(audio) && i < 8192; i++ {
		if audio[i] != 0xFF || audio[i+1]&0xE0 != 0xE0 {
			continue
		}
		version := (audio[i+1] >> 3) & 0x03
		layer := (audio[i+1] >> 1) & 0x03
		bri := int(audio[i+2] >> 4)
		br, ok := mp3Bitrates[bri]
		if !ok || layer == 0 || version == 1 {
			continue
		}
		kbps := br
		if version == 2 || version == 0 { // MPEG2 / MPEG2.5 码率表减半
			kbps = br / 2
		}
		if kbps <= 0 {
			continue
		}
		return float64(len(audio)) * 8 / (float64(kbps) * 1000)
	}
	return 0
}

func textFrame(id, text string) []byte {
	payload := append([]byte{3}, []byte(text)...)
	var b []byte
	b = append(b, []byte(id)...)
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], uint32(len(payload)))
	b = append(b, size[:]...)
	b = append(b, 0, 0) // flags
	b = append(b, payload...)
	return b
}

func txxxFrame(key, value string) []byte {
	payload := append([]byte{3}, []byte(key)...)
	payload = append(payload, 0)
	payload = append(payload, []byte(value)...)
	var b []byte
	b = append(b, []byte("TXXX")...)
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], uint32(len(payload)))
	b = append(b, size[:]...)
	b = append(b, 0, 0)
	b = append(b, payload...)
	return b
}

func usltFrame(text string) []byte {
	payload := []byte{3}
	payload = append(payload, []byte("eng")...)
	payload = append(payload, []byte("MusicLibDoc")...)
	payload = append(payload, 0)
	payload = append(payload, []byte(text)...)
	var b []byte
	b = append(b, []byte("USLT")...)
	var size [4]byte
	binary.BigEndian.PutUint32(size[:], uint32(len(payload)))
	b = append(b, size[:]...)
	b = append(b, 0, 0)
	b = append(b, payload...)
	return b
}

// rewriteMP3 用给定的文本帧/USLT 重建 ID3v2.3 标签，音频数据原样保留。
func rewriteMP3(path string, texts map[string]string, uslt *string, dropLyric bool, cover []byte) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	audio := data
	var frames []id3Frame
	if len(data) >= 10 && string(data[:3]) == "ID3" {
		size := syncsafe(data[6:10])
		footer := data[5]&0x10 != 0
		end := 10 + size
		if footer {
			end += 10
		}
		if end > len(data) {
			end = len(data)
		}
		audio = data[end:]
		bodyEnd := 10 + size
		if bodyEnd > len(data) {
			bodyEnd = len(data)
		}
		frames = splitFrames(data[10:bodyEnd], data[3])
	}
	var kept []id3Frame
	for _, fr := range frames {
		if dropLyric && (fr.ID == "USLT" || fr.ID == "SYLT") {
			continue
		}
		if dropLyric && fr.ID == "TXXX" {
			if k, _, ok := decodeTXXX(fr.Body); ok && isLyricField(k) {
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
		}
		if len(cover) > 0 && fr.ID == "APIC" {
			continue
		}
		kept = append(kept, fr)
	}
	var body []byte
	for _, fr := range kept {
		body = append(body, fr.ID[:4]...)
		var size [4]byte
		binary.BigEndian.PutUint32(size[:], uint32(len(fr.Body)))
		body = append(body, size[:]...)
		body = append(body, 0, 0)
		body = append(body, fr.Body...)
	}
	if v, ok := texts["title"]; ok && v != "" {
		body = append(body, textFrame("TIT2", v)...)
	}
	if v, ok := texts["artist"]; ok && v != "" {
		body = append(body, textFrame("TPE1", v)...)
	}
	if v, ok := texts["album"]; ok && v != "" {
		body = append(body, textFrame("TALB", v)...)
	}
	if len(cover) > 0 {
		body = append(body, apicFrame(cover)...)
	}
	if uslt != nil && strings.TrimSpace(*uslt) != "" {
		body = append(body, usltFrame(*uslt)...)
	}
	for k, v := range texts {
		if k == "title" || k == "artist" || k == "album" || v == "" {
			continue
		}
		body = append(body, txxxFrame(k, v)...)
	}
	var tag []byte
	tag = append(tag, "ID3"...)
	tag = append(tag, 3, 0, 0) // v2.3, no flags
	ss := len(body)
	tag = append(tag, byte(ss>>21)&0x7F, byte(ss>>14)&0x7F, byte(ss>>7)&0x7F, byte(ss)&0x7F)
	tag = append(tag, body...)
	out := append(tag, audio...)
	return writeAtomic(path, out)
}

func splitFrames(body []byte, ver byte) []id3Frame {
	var out []id3Frame
	pos := 0
	for pos+10 <= len(body) {
		id := string(body[pos : pos+4])
		if strings.Trim(id, "\x00") == "" {
			break
		}
		var size int
		if ver >= 4 {
			size = syncsafe(body[pos+4 : pos+8])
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

func writeAtomic(path string, data []byte) error {
	tmp := path + ".ldtmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	// 尽量保留原文件权限
	if st, err := os.Stat(path); err == nil {
		_ = os.Chmod(tmp, st.Mode())
	}
	return os.Rename(tmp, path)
}

// readAudio 统一入口，按扩展名分发。
func readAudio(path string) (*AudioInfo, error) {
	ext := strings.ToLower(fileExt(path))
	switch ext {
	case ".flac":
		return readFLAC(path)
	case ".mp3":
		return readMP3(path)
	case ".m4a", ".m4b", ".mp4":
		return readM4A(path)
	}
	return nil, errors.New("暂不支持该音频格式")
}

var _ = regexp.MustCompile

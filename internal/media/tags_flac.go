package media

// FLAC/Vorbis：读取、注释解析与构建、PICTURE 块。
import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"os"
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
	StreamMD5   string // FLAC STREAMINFO 里的原始 PCM MD5（小写 hex；全 0 时为空）
	Title       string
	Artist      string
	AlbumArtist string
	Album       string
	Track       string
	Disc        string
	Year        string
	Genre       string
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

// lyricRank 用于挑“主要歌词字段”：通用 LYRICS 最优先，其次带时间轴的
// SYNCEDLYRICS，无时间轴的 UNSYNCEDLYRICS/USLT 排后；排序按 rank 升序取最小。
func lyricRank(key string) int {
	k := strings.ToLower(strings.TrimSpace(key))
	switch k {
	case "lyrics":
		return 0
	case "syncedlyrics":
		return 1
	case "unsyncedlyrics", "unsynced_lyrics":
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
	total, blocks := 4, 0
	for {
		h := make([]byte, 4)
		if _, err := io.ReadFull(f, h); err != nil {
			return nil, errors.New("FLAC 元数据块损坏")
		}
		last := h[0]&0x80 != 0
		btype := h[0] & 0x7F
		length := int(h[1])<<16 | int(h[2])<<8 | int(h[3])
		// 与写侧 readFlacBlocks 使用同一组上限：损坏文件可以接成千上万个零长度块，
		// 不设限会让读取端按块数放大内存；截断/读块失败必须报错，不能当成正常结束。
		total += 4 + length
		blocks++
		if total > maxFlacMetaBytes || blocks > maxFlacBlocks {
			return nil, errors.New("FLAC 元数据块过多/过大，疑似文件损坏")
		}
		body := make([]byte, length)
		if _, err := io.ReadFull(f, body); err != nil {
			return nil, errors.New("FLAC 元数据块损坏")
		}
		switch btype {
		case 0:
			fillFLACStreamInfo(info, body)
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

// fillFLACStreamInfo 解析 STREAMINFO 块：采样参数、时长与原始 PCM MD5。
func fillFLACStreamInfo(info *AudioInfo, body []byte) {
	if len(body) < 34 {
		return
	}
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

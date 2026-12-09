package media

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf16"
)

// ---------------- 构造最小 Ogg / ASF 样本 ----------------

func oggPage(headerType byte, granule uint64, serial, seq uint32, payloads ...[]byte) []byte {
	var segs []byte
	var body []byte
	for _, p := range payloads {
		// 测试样本刻意让每包 <255 字节：一个段表示「包结束」
		n := len(p)
		for n >= 255 {
			segs = append(segs, 255)
			n -= 255
		}
		segs = append(segs, byte(n))
		body = append(body, p...)
	}
	hdr := make([]byte, 27)
	copy(hdr[0:4], "OggS")
	hdr[4] = 0
	hdr[5] = headerType
	binary.LittleEndian.PutUint64(hdr[6:14], granule)
	binary.LittleEndian.PutUint32(hdr[14:18], serial)
	binary.LittleEndian.PutUint32(hdr[18:22], seq)
	hdr[26] = byte(len(segs))
	return append(append(hdr, segs...), body...)
}

func vorbisCommentPacket(prefix string, comments ...string) []byte {
	out := []byte(prefix)
	out = append(out, u32le(uint32(len("testvendor")))...) // #nosec G115 -- 测试样本固定长度
	out = append(out, []byte("testvendor")...)
	out = append(out, u32le(uint32(len(comments)))...) // #nosec G115 -- 测试样本固定条数
	for _, c := range comments {
		out = append(out, u32le(uint32(len(c)))...) // #nosec G115 -- 测试样本固定长度
		out = append(out, []byte(c)...)
	}
	return out
}

func u32le(v uint32) []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, v)
	return b
}

func writeTemp(t *testing.T, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// ---------------- Ogg / Opus ----------------

func TestReadOggOpus(t *testing.T) {
	head := make([]byte, 19)
	copy(head[:8], "OpusHead")
	head[8] = 1 // version
	head[9] = 2 // channels
	binary.LittleEndian.PutUint16(head[10:12], 3840)
	binary.LittleEndian.PutUint32(head[12:16], 44100)
	binary.LittleEndian.PutUint16(head[16:18], 0)
	head[18] = 0

	tags := vorbisCommentPacket("OpusTags",
		"TITLE=夜曲", "ARTIST=周杰伦", "ALBUM=十一月的萧邦", "TRACKNUMBER=3",
		"LYRICS=第一行\n第二行",
	)

	var file []byte
	file = append(file, oggPage(0x02, 0, 1, 0, head)...)           // BOS
	file = append(file, oggPage(0x00, 0, 1, 1, tags)...)           // 注释页
	file = append(file, oggPage(0x04, 48000*5, 1, 2, []byte{})...) // EOS + 5 秒

	p := writeTemp(t, "a.opus", file)
	info, err := ReadOgg(p)
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	if info.Codec != "opus" || info.Channels != 2 || info.Rate != 48000 {
		t.Fatalf("规格不对：codec=%s ch=%d rate=%d", info.Codec, info.Channels, info.Rate)
	}
	if info.Title != "夜曲" || info.Artist != "周杰伦" || info.Album != "十一月的萧邦" || info.Track != "3" {
		t.Fatalf("标签不对：%+v", info)
	}
	if len(info.Lyrics) != 1 || info.Lyrics[0].Text != "第一行\n第二行" {
		t.Fatalf("歌词没读到：%+v", info.Lyrics)
	}
	if info.Duration < 4.9 || info.Duration > 5.1 {
		t.Fatalf("时长不对：%v", info.Duration)
	}
}

func TestReadOggVorbis(t *testing.T) {
	head := make([]byte, 30)
	copy(head[:7], "\x01vorbis")
	head[11] = 2 // channels
	binary.LittleEndian.PutUint32(head[12:16], 44100)

	tags := vorbisCommentPacket("\x03vorbis", "TITLE=Song", "ALBUMARTIST=Band")

	var file []byte
	file = append(file, oggPage(0x02, 0, 7, 0, head)...)
	file = append(file, oggPage(0x00, 0, 7, 1, tags)...)
	file = append(file, oggPage(0x04, 44100*3, 7, 2, []byte{})...)

	info, err := ReadOgg(writeTemp(t, "b.ogg", file))
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	if info.Codec != "vorbis" || info.Rate != 44100 || info.Channels != 2 {
		t.Fatalf("规格不对：%+v", info)
	}
	if info.Title != "Song" || info.AlbumArtist != "Band" {
		t.Fatalf("标签不对：%+v", info)
	}
	if info.Duration < 2.9 || info.Duration > 3.1 {
		t.Fatalf("时长不对：%v", info.Duration)
	}
}

func TestReadOggRejectsNonOgg(t *testing.T) {
	if _, err := ReadOgg(writeTemp(t, "x.ogg", []byte("not an ogg file"))); err == nil {
		t.Fatal("非 Ogg 文件应报错")
	}
	// 截断的页不应 panic
	head := make([]byte, 19)
	copy(head[:8], "OpusHead")
	file := oggPage(0x02, 0, 1, 0, head)
	if _, err := ReadOgg(writeTemp(t, "y.ogg", file[:20])); err == nil {
		t.Log("截断文件返回错误（可接受）")
	}
}

// ---------------- ASF / WMA ----------------

func utf16le(s string) []byte {
	units := utf16.Encode([]rune(s))
	out := make([]byte, 0, len(units)*2)
	for _, u := range units {
		out = append(out, byte(u), byte(u>>8))
	}
	return out
}

func asfObject(guid [16]byte, data []byte) []byte {
	out := make([]byte, 24, 24+len(data))
	copy(out[:16], guid[:])
	binary.LittleEndian.PutUint64(out[16:24], uint64(24+len(data))) // #nosec G115 -- 测试样本固定长度
	return append(out, data...)
}

func asfHeader(objs ...[]byte) []byte {
	var body []byte
	for _, o := range objs {
		body = append(body, o...)
	}
	hdr := make([]byte, 30)
	copy(hdr[:16], guidASFHeader[:])
	binary.LittleEndian.PutUint64(hdr[16:24], uint64(30+len(body))) // #nosec G115 -- 测试样本固定长度
	binary.LittleEndian.PutUint32(hdr[24:28], uint32(len(objs)))    // #nosec G115 -- 测试样本固定条数
	hdr[28] = 0x01
	hdr[29] = 0x02
	return append(hdr, body...)
}

func TestReadWMA(t *testing.T) {
	// Content Description：标题/作者
	cd := make([]byte, 10)
	binary.LittleEndian.PutUint16(cd[0:2], uint16(len(utf16le("标题")))>>0) // placeholder, 下面重算
	titleEnc := utf16le("标题")
	authorEnc := utf16le("作者")
	cd = make([]byte, 10)
	binary.LittleEndian.PutUint16(cd[0:2], uint16(len(titleEnc)))  // #nosec G115 -- 测试样本
	binary.LittleEndian.PutUint16(cd[2:4], uint16(len(authorEnc))) // #nosec G115 -- 测试样本
	cd = append(cd, titleEnc...)
	cd = append(cd, authorEnc...)
	cd = append(cd, utf16le("")...)

	// Extended Content：专辑名 + 曲号(DWORD)
	var ecd []byte
	ecd = append(ecd, 0, 0) // count 占位
	addStr := func(name, val string) {
		ne := utf16le(name)
		ve := utf16le(val)
		ecd = append(ecd, byte(len(ne)), byte(len(ne)>>8))
		ecd = append(ecd, ne...)
		ecd = append(ecd, 0, 0) // type 0 = Unicode
		ecd = append(ecd, byte(len(ve)), byte(len(ve)>>8))
		ecd = append(ecd, ve...)
	}
	addDword := func(name string, v uint32) {
		ne := utf16le(name)
		ecd = append(ecd, byte(len(ne)), byte(len(ne)>>8))
		ecd = append(ecd, ne...)
		ecd = append(ecd, 3, 0) // DWORD
		ecd = append(ecd, 4, 0)
		ecd = append(ecd, u32le(v)...)
	}
	addStr("WM/AlbumTitle", "专辑名")
	addStr("WM/AlbumArtist", "乐队")
	addDword("WM/TrackNumber", 3)
	ecd[0] = 3 // 三个键值对
	ecd[1] = 0

	// Stream Properties：音频流 WAVEFORMATEX
	sp := make([]byte, 54)
	copy(sp[:16], guidAudioMedia[:])
	// error correction guid 留零
	binary.LittleEndian.PutUint32(sp[40:44], 18)
	binary.LittleEndian.PutUint16(sp[48:50], 1)
	wf := make([]byte, 18)
	binary.LittleEndian.PutUint16(wf[0:2], 0x0161) // WMA v2
	binary.LittleEndian.PutUint16(wf[2:4], 2)
	binary.LittleEndian.PutUint32(wf[4:8], 44100)
	binary.LittleEndian.PutUint32(wf[8:12], 16000)
	binary.LittleEndian.PutUint16(wf[12:14], 1)
	binary.LittleEndian.PutUint16(wf[14:16], 16)
	sp = append(sp, wf...)

	// File Properties：时长 10 秒
	fp := make([]byte, 80)
	binary.LittleEndian.PutUint64(fp[40:48], uint64(10*1e7))
	binary.LittleEndian.PutUint64(fp[56:64], 0)

	file := asfHeader(
		asfObject(guidFileProps, fp),
		asfObject(guidStreamProps, sp),
		asfObject(guidContentDesc, cd),
		asfObject(guidExtContentDes, ecd),
	)

	info, err := ReadWMA(writeTemp(t, "c.wma", file))
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	if info.Title != "标题" || info.Artist != "作者" {
		t.Fatalf("Content Description 没读到：%+v", info)
	}
	if info.Album != "专辑名" || info.AlbumArtist != "乐队" || info.Track != "3" {
		t.Fatalf("Extended Content 没读到：%+v", info)
	}
	if info.Rate != 44100 || info.Channels != 2 || info.Bits != 16 {
		t.Fatalf("音频规格没读到：%+v", info)
	}
	if info.Duration < 9.9 || info.Duration > 10.1 {
		t.Fatalf("时长不对：%v", info.Duration)
	}
	if info.Codec != "wma" {
		t.Fatalf("codec 不对：%s", info.Codec)
	}
}

func TestReadWMARejectsNonASF(t *testing.T) {
	if _, err := ReadWMA(writeTemp(t, "x.wma", []byte("garbage data here"))); err == nil {
		t.Fatal("非 ASF 文件应报错")
	}
	// 声称头部很大但实际被截断：不应 panic
	bogus := make([]byte, 30)
	copy(bogus[:16], guidASFHeader[:])
	binary.LittleEndian.PutUint64(bogus[16:24], 1<<40)
	if _, err := ReadWMA(writeTemp(t, "y.wma", bogus)); err == nil {
		t.Fatal("头部长度异常应报错")
	}
}

// Header Extension 里的 Metadata 对象是 WMA 多值字段/封面的常见落点。
// 只看 Extended Content Description 会漏掉专辑名、曲号、WM/Picture 和歌词。
func TestReadWMAMetadataHeaderExtension(t *testing.T) {
	md := []byte{2, 0} // 两条记录
	addMeta := func(name string, typ uint16, val []byte) {
		ne := utf16le(name)
		md = append(md, 0, 0) // language index
		md = append(md, 0, 0) // stream number
		md = append(md, byte(len(ne)), byte(len(ne)>>8))
		md = append(md, byte(typ), byte(typ>>8))
		md = append(md, byte(len(val)), byte(len(val)>>8), 0, 0)
		md = append(md, ne...)
		md = append(md, val...)
	}
	addMeta("WM/AlbumTitle", 0, utf16le("扩展专辑"))
	trk := make([]byte, 4)
	binary.LittleEndian.PutUint32(trk, 5)
	addMeta("WM/TrackNumber", 3, trk)

	ext := make([]byte, 22) // Reserved GUID + Reserved + DataSize
	binary.LittleEndian.PutUint32(ext[18:22], uint32(len(asfObject(guidMetadata, md))))
	ext = append(ext, asfObject(guidMetadata, md)...)

	file := asfHeader(asfObject(guidHeaderExt, ext))
	info, err := ReadWMA(writeTemp(t, "meta.wma", file))
	if err != nil {
		t.Fatalf("读取失败：%v", err)
	}
	if info.Album != "扩展专辑" {
		t.Fatalf("Header Extension 里的专辑名没读到：%+v", info)
	}
	if info.Track != "5" {
		t.Fatalf("Header Extension 里的曲号没读到：%q", info.Track)
	}
}

func TestReadAudioDispatchNewFormats(t *testing.T) {
	head := make([]byte, 19)
	copy(head[:8], "OpusHead")
	head[9] = 1
	file := append(oggPage(0x02, 0, 1, 0, head), oggPage(0x00, 0, 1, 1, vorbisCommentPacket("OpusTags", "TITLE=X"))...)
	info, err := ReadAudio(writeTemp(t, "d.opus", file))
	if err != nil {
		t.Fatalf("ReadAudio 未分派到 Ogg：%v", err)
	}
	if info.Title != "X" {
		t.Fatalf("标签不对：%+v", info)
	}
}

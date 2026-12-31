package media

import (
	"encoding/binary"
	"strings"
	"testing"
)

func rawOggPage(headerType byte, granule uint64, serial, seq uint32, segs, body []byte) []byte {
	hdr := make([]byte, 27+len(segs))
	copy(hdr[:4], "OggS")
	hdr[4] = 0
	hdr[5] = headerType
	binary.LittleEndian.PutUint64(hdr[6:14], granule)
	binary.LittleEndian.PutUint32(hdr[14:18], serial)
	binary.LittleEndian.PutUint32(hdr[18:22], seq)
	hdr[26] = byte(len(segs))
	copy(hdr[27:], segs)
	return append(hdr, body...)
}

// oggPacketBytes 把单个大包按 Ogg 255 字节段表拆成多页，后续页带 continued 标记。
func oggPacketBytes(serial uint32, seq *uint32, packet []byte) []byte {
	segs := make([]byte, 0, len(packet)/255+2)
	rem := len(packet)
	for rem >= 255 {
		segs = append(segs, 255)
		rem -= 255
	}
	segs = append(segs, byte(rem))
	var out []byte
	bodyPos := 0
	first := true
	for off := 0; off < len(segs); off += 255 {
		end := off + 255
		if end > len(segs) {
			end = len(segs)
		}
		pageSegs := segs[off:end]
		bodyLen := 0
		for _, s := range pageSegs {
			bodyLen += int(s)
		}
		ht := byte(0)
		if !first {
			ht = 0x01
		}
		first = false
		out = append(out, rawOggPage(ht, 0, serial, *seq, pageSegs, packet[bodyPos:bodyPos+bodyLen])...)
		*seq++
		bodyPos += bodyLen
	}
	return out
}

func TestReadOggGrowsHeaderWindowForLargeComments(t *testing.T) {
	head := make([]byte, 19)
	copy(head[:8], "OpusHead")
	head[8] = 1
	head[9] = 2
	binary.LittleEndian.PutUint16(head[10:12], 3840)
	binary.LittleEndian.PutUint32(head[12:16], 44100)

	bigComment := "COMMENT=" + strings.Repeat("a", 300<<10)
	tags := vorbisCommentPacket("OpusTags", "TITLE=大封面", bigComment)
	if len(tags) <= 2*oggHeaderScan {
		t.Fatalf("测试样本需超过两倍初始窗口才能覆盖多级扩容：%d", len(tags))
	}
	var file []byte
	file = append(file, oggPage(0x02, 0, 11, 0, head)...)
	seq := uint32(1)
	file = append(file, oggPacketBytes(11, &seq, tags)...)
	file = append(file, oggPage(0x04, 48000*5, 11, seq, []byte{})...)

	info, err := ReadOgg(writeTemp(t, "large-tags.opus", file))
	if err != nil {
		t.Fatalf("大注释跨页 Ogg 解析失败：%v", err)
	}
	if info.Title != "大封面" || len(info.Comments) != 2 {
		t.Fatalf("跨页注释未完整读出：title=%q comments=%d", info.Title, len(info.Comments))
	}
	if info.Comments[1].Value != strings.Repeat("a", 300<<10) {
		t.Fatalf("大注释内容被截断：len=%d", len(info.Comments[1].Value))
	}
	if info.Duration < 4.9 || info.Duration > 5.1 {
		t.Fatalf("跨页注释不应影响时长读取：%v", info.Duration)
	}
}

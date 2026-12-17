package media

import (
	"encoding/binary"
	"math"
	"testing"
)

func TestSafeConvBounds(t *testing.T) {
	if got := uint32FromInt(-1); got != 0 {
		t.Fatalf("负数应归零：%d", got)
	}
	if got := uint32FromInt(0); got != 0 {
		t.Fatalf("0 应保持 0：%d", got)
	}
	if got := uint32FromInt(123); got != 123 {
		t.Fatalf("正常值应保留：%d", got)
	}
	if got := uint32FromInt(math.MaxUint32 + 1); got != math.MaxUint32 {
		t.Fatalf("超上限应裁剪：%d", got)
	}
	if got := uint64FromInt(-1); got != 0 {
		t.Fatalf("uint64FromInt 负数应归零：%d", got)
	}
	if got := uint64FromInt64(math.MaxInt64); got != uint64(math.MaxInt64) {
		t.Fatalf("MaxInt64 转换错误：%d", got)
	}
	if got := int64FromUint64(math.MaxUint64); got != math.MaxInt64 {
		t.Fatalf("int64FromUint64 超上限应裁剪：%d", got)
	}
	if got := intFromUint64(math.MaxUint64); got != math.MaxInt {
		t.Fatalf("intFromUint64 超上限应裁剪：%d", got)
	}
	if got := byteFromInt(0x1234); got != 0x34 {
		t.Fatalf("byteFromInt 应取低 8 位：%x", got)
	}
	if got := ByteFromInt(-1); got != 0xff {
		t.Fatalf("ByteFromInt(-1) 应回绕为 0xff：%x", got)
	}
	if got := byteFromUint16(0x12ff); got != 0xff {
		t.Fatalf("byteFromUint16 应取低 8 位：%x", got)
	}
}

func TestSyncsafeAndID3Frame(t *testing.T) {
	if got := Syncsafe([]byte{0x00, 0x00, 0x02, 0x00}); got != 256 {
		t.Fatalf("Syncsafe=%d，应为 256", got)
	}
	frame := MakeID3Frame(4, "TIT2", []byte("abc"))
	if len(frame) != 13 || string(frame[:4]) != "TIT2" {
		t.Fatalf("帧结构不对：%x", frame)
	}
	if frame[4] != 0 || frame[5] != 0 || frame[6] != 0 || frame[7] != 3 {
		t.Fatalf("syncsafe 长度不对：%x", frame[4:8])
	}
	frames := SplitFrames(frame, 4)
	if len(frames) != 1 || frames[0].ID != "TIT2" || string(frames[0].Body) != "abc" {
		t.Fatalf("SplitFrames=%+v", frames)
	}
}

func TestDecodeTextAndUSLT(t *testing.T) {
	if got := DecodeTextFrame([]byte{3, 'H', 'i'}); got != "Hi" {
		t.Fatalf("UTF-8 文本解码=%q", got)
	}
	if got := DecodeTextFrame(nil); got != "" {
		t.Fatalf("空帧应返回空串：%q", got)
	}
	uslt := []byte{0, 'e', 'n', 'g', 0, 'h', 'i'}
	if got := DecodeUSLT(uslt); got != "hi" {
		t.Fatalf("USLT 解码=%q", got)
	}
	if got := DecodeUSLT([]byte{0}); got != "" {
		t.Fatalf("短 USLT 应返回空串：%q", got)
	}
}

func TestVorbisRoundTrip(t *testing.T) {
	in := []Comment{
		{Key: "TITLE", Value: "七里香"},
		{Key: "ARTIST", Value: "周杰伦"},
		{Key: "LYRICS", Value: "[00:01]窗外的麻雀"},
	}
	body := BuildVorbis(in)
	out := ParseVorbis(body)
	if len(out) != len(in) {
		t.Fatalf("解析出 %d 条，应为 %d：%+v", len(out), len(in), out)
	}
	for i := range in {
		if out[i] != in[i] {
			t.Errorf("第 %d 条=%+v，应为 %+v", i, out[i], in[i])
		}
	}
	if got := ParseVorbis([]byte{1, 2, 3}); got != nil {
		t.Fatalf("过短数据应返回 nil：%v", got)
	}
}

func TestIsLyricFieldAndRank(t *testing.T) {
	cases := []struct {
		key   string
		lyric bool
		rank  int
	}{
		{"LYRICS", true, 0},
		{"UNSYNCEDLYRICS", true, 1},
		{"SYNCEDLYRICS", true, 2},
		{"USLT", true, 3},
		{"TITLE", false, 4},
	}
	for _, c := range cases {
		if got := IsLyricField(c.key); got != c.lyric {
			t.Errorf("IsLyricField(%q)=%v，应为 %v", c.key, got, c.lyric)
		}
		if got := lyricRank(c.key); got != c.rank {
			t.Errorf("lyricRank(%q)=%d，应为 %d", c.key, got, c.rank)
		}
	}
}

func TestEmbeddedCoverMIME(t *testing.T) {
	if got := EmbeddedCoverMIME([]byte{0xff, 0xd8, 0xff, 0xe0}); got != "image/jpeg" {
		t.Fatalf("JPEG MIME=%q", got)
	}
	if got := EmbeddedCoverMIME([]byte("\x89PNG\r\n\x1a\n")); got != "image/png" {
		t.Fatalf("PNG MIME=%q", got)
	}
	if got := EmbeddedCoverMIME([]byte("not an image")); got != "" {
		t.Fatalf("未知格式应返回空：%q", got)
	}
}

func TestM4ABoxBuildAndFind(t *testing.T) {
	box := BuildM4ABox("test", []byte{1, 2, 3})
	if len(box) != 11 || string(box[4:8]) != "test" {
		t.Fatalf("box 结构=%x", box)
	}
	if binary.BigEndian.Uint32(box[:4]) != 11 {
		t.Fatalf("box 长度=%d", binary.BigEndian.Uint32(box[:4]))
	}
	boxes := M4AParseBoxes(box, 0, len(box))
	if len(boxes) != 1 {
		t.Fatalf("解析 box 数=%d", len(boxes))
	}
	if got := M4AFindBox(boxes, "test"); got == nil {
		t.Fatal("应找到 test box")
	}
	if got := M4AFindBox(boxes, "none"); got != nil {
		t.Fatal("不存在的 box 应返回 nil")
	}
}

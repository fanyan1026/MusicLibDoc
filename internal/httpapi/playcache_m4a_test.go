package httpapi

import (
	"bytes"
	"encoding/binary"
	"github.com/fanyan1026/MusicLibDoc/internal/playback"
	"os"
	"path/filepath"
	"testing"
)

func mp4Box(typ string, parts ...[]byte) []byte {
	body := bytes.Join(parts, nil)
	out := make([]byte, 8, 8+len(body))
	binary.BigEndian.PutUint32(out[0:4], uint32(len(out)+len(body)))
	copy(out[4:8], typ)
	return append(out, body...)
}

func mp4STCO(offset uint32) []byte {
	body := make([]byte, 12)
	binary.BigEndian.PutUint32(body[4:8], 1)
	binary.BigEndian.PutUint32(body[8:12], offset)
	return mp4Box("stco", body)
}

func faststartFixture() ([]byte, uint32, int) {
	ftyp := mp4Box("ftyp", []byte("M4A "))
	payload := []byte("AUDIO-DATA-FOR-FASTSTART-TEST")
	mdat := mp4Box("mdat", payload)
	offset := uint32(len(ftyp) + 8)
	stco := mp4STCO(offset)
	moov := mp4Box("moov", mp4Box("trak", mp4Box("mdia", mp4Box("minf", mp4Box("stbl", stco)))))
	data := append(append(append([]byte(nil), ftyp...), mdat...), moov...)
	return data, offset, len(moov)
}

func TestStreamM4AFaststartRearrangesAndPatches(t *testing.T) {
	data, oldOffset, moovLen := faststartFixture()
	srcPath := filepath.Join(t.TempDir(), "tail-moov.m4a")
	if err := os.WriteFile(srcPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
	src, err := os.Open(srcPath)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()

	var out bytes.Buffer
	changed, err := playback.StreamM4AFaststart(src, &out)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("moov 位于 mdat 之后时应发生重排")
	}
	got := out.Bytes()
	if bytes.Index(got, []byte("moov")) > bytes.Index(got, []byte("mdat")) {
		t.Fatal("重排后 moov 应位于 mdat 之前")
	}
	moovPos := bytes.Index(got, []byte("moov")) - 4
	stcoBody := bytes.Index(got[moovPos:], []byte("stco")) + moovPos + 4
	if stcoBody < 4 || stcoBody+12 > len(got) {
		t.Fatal("重排后找不到 stco")
	}
	gotOffset := binary.BigEndian.Uint32(got[stcoBody+8 : stcoBody+12])
	if gotOffset != oldOffset+uint32(moovLen) {
		t.Fatalf("chunk 偏移未按 moov 长度修正：old=%d got=%d want=%d", oldOffset, gotOffset, oldOffset+uint32(moovLen))
	}
	if !bytes.Contains(got, []byte("AUDIO-DATA-FOR-FASTSTART-TEST")) {
		t.Fatal("重排后 mdat 正文丢失")
	}
}

func TestStreamM4AFaststartAlreadyFastIsNoop(t *testing.T) {
	ftyp := mp4Box("ftyp", []byte("M4A "))
	moov := mp4Box("moov", mp4Box("trak", mp4Box("mdia", mp4Box("minf", mp4Box("stbl", mp4STCO(0))))))
	mdat := mp4Box("mdat", []byte("AUDIO"))
	data := bytes.Join([][]byte{ftyp, moov, mdat}, nil)
	p := filepath.Join(t.TempDir(), "fast.m4a")
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	src, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	var out bytes.Buffer
	changed, err := playback.StreamM4AFaststart(src, &out)
	if err != nil {
		t.Fatal(err)
	}
	if changed || out.Len() != 0 {
		t.Fatal("本来就是 faststart 的文件不应生成缓存")
	}
}

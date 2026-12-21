package media_test

import (
	"encoding/binary"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/playback"
	"os"
	"path/filepath"
	"testing"
)

func id3v23Tag(frames ...[]byte) []byte {
	var body []byte
	for _, f := range frames {
		body = append(body, f...)
	}
	n := len(body)
	hdr := []byte{'I', 'D', '3', 3, 0, 0, byte(n >> 21), byte(n >> 14), byte(n >> 7), byte(n)}
	return append(hdr, body...)
}

func le64(v uint64) []byte {
	b := make([]byte, 8)
	binary.LittleEndian.PutUint64(b, v)
	return b
}

func be64(v uint64) []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, v)
	return b
}

func dffChunk(id string, body []byte) []byte {
	out := append([]byte(id), be64(uint64(len(body)))...)
	out = append(out, body...)
	if len(body)%2 == 1 {
		out = append(out, 0)
	}
	return out
}

func buildDSF(t *testing.T, withID3 bool) []byte {
	fmtb := make([]byte, 52)
	copy(fmtb, "fmt ")
	binary.LittleEndian.PutUint64(fmtb[4:12], 52)
	binary.LittleEndian.PutUint32(fmtb[12:16], 1)
	binary.LittleEndian.PutUint32(fmtb[24:28], 2)
	binary.LittleEndian.PutUint32(fmtb[28:32], 2822400)
	binary.LittleEndian.PutUint32(fmtb[32:36], 1)
	binary.LittleEndian.PutUint64(fmtb[36:44], 2822400)
	binary.LittleEndian.PutUint32(fmtb[44:48], 4096)

	audio := make([]byte, 64)
	data := append([]byte("data"), le64(uint64(12+len(audio)))...)
	data = append(data, audio...)

	var id3 []byte
	if withID3 {
		id3 = id3v23Tag(media.TextFrameVersion(3, "TIT2", "DSD 测试曲"), media.TextFrameVersion(3, "TPE1", "测试歌手"))
	}
	file := make([]byte, 28)
	copy(file, "DSD ")
	binary.LittleEndian.PutUint64(file[4:12], 28)
	binary.LittleEndian.PutUint64(file[20:28], uint64(28+len(fmtb)+len(data)))
	file = append(file, fmtb...)
	file = append(file, data...)
	if withID3 {
		file = append(file, id3...)
	}
	binary.LittleEndian.PutUint64(file[12:20], uint64(len(file)))
	return file
}

func buildDFF(t *testing.T, withID3 bool) []byte {
	prop := []byte("SND ")
	fs := make([]byte, 4)
	binary.BigEndian.PutUint32(fs, 2822400)
	prop = append(prop, dffChunk("FS  ", fs)...)
	chnl := make([]byte, 10)
	binary.BigEndian.PutUint16(chnl[:2], 2)
	prop = append(prop, dffChunk("CHNL", chnl)...)
	prop = append(prop, dffChunk("CMPR", []byte("DSD "))...)

	var body []byte
	body = append(body, dffChunk("PROP", prop)...)
	body = append(body, dffChunk("DSD ", make([]byte, 64))...)
	if withID3 {
		body = append(body, dffChunk("ID3 ", id3v23Tag(media.TextFrameVersion(3, "TIT2", "DFF 测试曲"), media.TextFrameVersion(3, "TPE1", "测试歌手")))...)
	}
	frm := make([]byte, 12)
	copy(frm, "FRM8")
	binary.BigEndian.PutUint64(frm[4:12], uint64(4+len(body)))
	frm = append(frm, []byte("DSD ")...)
	frm = append(frm, body...)
	return frm
}

func TestRealDSDSamples(t *testing.T) {
	dir := os.Getenv("DSD_SAMPLE_DIR")
	if dir == "" {
		t.Skip("未设置 DSD_SAMPLE_DIR，跳过真实 DSF/DFF 样本")
	}
	for _, name := range []string{"sample.dsf", "sample.dff"} {
		info, err := media.ReadAudio(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("%s：%v", name, err)
		}
		if info.Rate <= 0 || info.Channels <= 0 || info.Format == "" {
			t.Fatalf("%s 规格为空：%+v", name, info)
		}
		t.Logf("%s: format=%s rate=%d channels=%d bits=%d duration=%.3f title=%q artist=%q",
			name, info.Format, info.Rate, info.Channels, info.Bits, info.Duration, info.Title, info.Artist)
	}
}

func TestReadDSFAndDFF(t *testing.T) {
	dir := t.TempDir()
	dsf := filepath.Join(dir, "a.dsf")
	if err := os.WriteFile(dsf, buildDSF(t, true), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := media.ReadAudio(dsf)
	if err != nil {
		t.Fatal(err)
	}
	if info.Format != "dsf" || info.Rate != 2822400 || info.Channels != 2 || info.Bits != 1 {
		t.Fatalf("DSF 规格错误：%+v", info)
	}
	if info.Title != "DSD 测试曲" || info.Artist != "测试歌手" {
		t.Fatalf("DSF ID3 未解析：%+v", info)
	}
	if info.Duration < 0.99 || info.Duration > 1.01 {
		t.Fatalf("DSF 时长错误：%v", info.Duration)
	}

	dff := filepath.Join(dir, "b.dff")
	if err := os.WriteFile(dff, buildDFF(t, true), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err = media.ReadAudio(dff)
	if err != nil {
		t.Fatal(err)
	}
	if info.Format != "dff" || info.Rate != 2822400 || info.Channels != 2 || info.Bits != 1 {
		t.Fatalf("DFF 规格错误：%+v", info)
	}
	if info.Title != "DFF 测试曲" || info.Artist != "测试歌手" {
		t.Fatalf("DFF ID3 未解析：%+v", info)
	}
	if info.Duration <= 0 {
		t.Fatalf("DFF 时长错误：%v", info.Duration)
	}
	if got := playback.NeedsTranscode(core.Obj{"codec": "dsd_lsbf"}); !got {
		t.Fatal("DSD 应强制转码")
	}
}

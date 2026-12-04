package media

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func minimalDSF() []byte {
	var b bytes.Buffer
	b.WriteString("DSD ")
	_ = binary.Write(&b, binary.LittleEndian, uint64(28))
	_ = binary.Write(&b, binary.LittleEndian, uint64(93)) // file size
	_ = binary.Write(&b, binary.LittleEndian, uint64(93)) // metadata pointer, no trailing ID3
	b.WriteString("fmt ")
	_ = binary.Write(&b, binary.LittleEndian, uint64(52))
	_ = binary.Write(&b, binary.LittleEndian, uint32(1))       // format version
	_ = binary.Write(&b, binary.LittleEndian, uint32(0))       // format id
	_ = binary.Write(&b, binary.LittleEndian, uint32(1))       // channel type
	_ = binary.Write(&b, binary.LittleEndian, uint32(1))       // channels
	_ = binary.Write(&b, binary.LittleEndian, uint32(2822400)) // DSD64
	_ = binary.Write(&b, binary.LittleEndian, uint32(1))       // bits per sample
	_ = binary.Write(&b, binary.LittleEndian, uint64(8))       // sample count
	_ = binary.Write(&b, binary.LittleEndian, uint32(4096))    // block size per channel
	_ = binary.Write(&b, binary.LittleEndian, uint32(0))       // reserved
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, uint64(13)) // 12-byte header + 1 byte payload
	b.WriteByte(0)
	return b.Bytes()
}

func dffChunk(id string, payload []byte) []byte {
	var b bytes.Buffer
	b.WriteString(id)
	_ = binary.Write(&b, binary.BigEndian, uint64(len(payload)))
	b.Write(payload)
	if len(payload)%2 == 1 {
		b.WriteByte(0)
	}
	return b.Bytes()
}

func minimalDFF() []byte {
	propBody := []byte("SND ")
	propBody = append(propBody, dffChunk("FS  ", []byte{0x00, 0x2B, 0x11, 0x00})...) // 2822400
	propBody = append(propBody, dffChunk("CHNL", []byte{0, 1, 0, 0, 0, 0})...)
	prop := dffChunk("PROP", propBody)
	dsd := dffChunk("DSD ", make([]byte, 8))
	total := 16 + len(prop) + len(dsd)
	var b bytes.Buffer
	b.WriteString("FRM8")
	_ = binary.Write(&b, binary.BigEndian, uint64(total-12))
	b.WriteString("DSD ")
	b.Write(prop)
	b.Write(dsd)
	return b.Bytes()
}

func TestDSFReadAndWriteFullTags(t *testing.T) {
	cover, err := os.ReadFile(filepath.Join("testdata", "cover.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "song.dsf")
	if err := os.WriteFile(path, minimalDSF(), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := ReadAudio(path)
	if err != nil {
		t.Fatalf("初始读取 DSF 失败: %v", err)
	}
	if before.Format != "dsf" || before.Rate == 0 || before.Channels == 0 {
		t.Fatalf("DSF 技术参数异常: %+v", before)
	}
	lyrics := "[00:01.00]DSF 歌词"
	err = WriteAudioTagsWithCover(path, map[string]string{
		"title":        "DSF 标题",
		"artist":       "DSF 歌手",
		"album":        "DSF 专辑",
		"album_artist": "DSF 专辑艺人",
		"year":         "2026",
	}, cover, &lyrics, true)
	if err != nil {
		t.Fatalf("写入 DSF 标签失败: %v", err)
	}
	after, err := ReadAudio(path)
	if err != nil {
		t.Fatalf("回读 DSF 失败: %v", err)
	}
	if after.Title != "DSF 标题" || after.Artist != "DSF 歌手" ||
		after.Album != "DSF 专辑" || after.AlbumArtist != "DSF 专辑艺人" {
		t.Fatalf("DSF 字段未写回: %+v", after)
	}
	if len(after.Lyrics) != 1 || !strings.Contains(after.Lyrics[0].Text, "DSF 歌词") {
		t.Fatalf("DSF 歌词未写回: %+v", after.Lyrics)
	}
	if len(after.Cover) == 0 {
		t.Fatal("DSF 封面未写回")
	}
}

func TestDFFReadAndWriteTitleArtist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "song.dff")
	if err := os.WriteFile(path, minimalDFF(), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := ReadAudio(path)
	if err != nil {
		t.Fatalf("初始读取 DFF 失败: %v", err)
	}
	if before.Format != "dff" || before.Rate == 0 || before.Channels == 0 {
		t.Fatalf("DFF 技术参数异常: %+v", before)
	}
	if err := WriteAudioTags(path, map[string]string{
		"title":  "DFF 标题",
		"artist": "DFF 歌手",
	}, nil, false); err != nil {
		t.Fatalf("写入 DFF 标题/歌手失败: %v", err)
	}
	after, err := ReadAudio(path)
	if err != nil {
		t.Fatalf("回读 DFF 失败: %v", err)
	}
	if after.Title != "DFF 标题" || after.Artist != "DFF 歌手" {
		t.Fatalf("DFF DITI/DIAR 未回读: %+v", after)
	}

	// 不支持的字段必须明确报错，不能静默忽略。
	cases := []struct {
		name    string
		updates map[string]string
		cover   []byte
		lyrics  *string
		clear   bool
	}{
		{"更新专辑", map[string]string{"album": "不支持"}, nil, nil, false},
		{"清空专辑", map[string]string{"album": ""}, nil, nil, false},
		{"写歌词", nil, nil, stringPtr("不支持"), false},
		{"清歌词", nil, nil, nil, true},
		{"写封面", nil, []byte{0xff}, nil, false},
	}
	for _, tc := range cases {
		if err := WriteAudioTagsWithCover(path, tc.updates, tc.cover, tc.lyrics, tc.clear); err == nil ||
			!strings.Contains(err.Error(), "DFF") {
			t.Fatalf("DFF %s 应拒绝，实际 err=%v", tc.name, err)
		}
	}
}

func stringPtr(s string) *string { return &s }

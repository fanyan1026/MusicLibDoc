package media

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func id3v22Tag(body []byte) []byte {
	out := []byte{'I', 'D', '3', 2, 0, 0}
	n := len(body)
	out = append(out, byte((n>>21)&0x7F), byte((n>>14)&0x7F), byte((n>>7)&0x7F), byte(n&0x7F))
	return append(out, body...)
}

func v22TextFrame(id, value string) []byte {
	return v22Frame(id, append([]byte{0}, []byte(value)...))
}

func TestRewriteMP3UpgradesID3v22ToV23(t *testing.T) {
	pic := []byte{0, 'J', 'P', 'G', 3}
	pic = append(pic, []byte("cover\x00")...)
	pic = append(pic, 0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10)

	var body []byte
	body = append(body, v22TextFrame("TT2", "Old Title")...)
	body = append(body, v22TextFrame("TP1", "Old Artist")...)
	body = append(body, v22TextFrame("TAL", "Old Album")...)
	body = append(body, v22Frame("PIC", pic)...)

	audio := []byte{0xFF, 0xFB, 0x90, 0x64, 0, 0, 0, 0}
	path := filepath.Join(t.TempDir(), "v22.mp3")
	if err := os.WriteFile(path, append(id3v22Tag(body), audio...), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := RewriteMP3(path, map[string]string{"title": "New Title"}, nil, false, nil); err != nil {
		t.Fatalf("v2.2 写回应升级为 v2.3，实际报错：%v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) < 4 || string(raw[:3]) != "ID3" || raw[3] != 3 {
		t.Fatalf("写回后标签应为 ID3v2.3，实际头部=% X", raw[:min(len(raw), 4)])
	}
	if !bytes.HasSuffix(raw, audio) {
		t.Fatalf("写回后音频数据未原样保留")
	}

	info, err := ReadMP3(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Title != "New Title" || info.Artist != "Old Artist" || info.Album != "Old Album" {
		t.Fatalf("v2.2 升级写回字段错误：%+v", info)
	}
	if !core.LooksLikeImage(info.Cover) {
		t.Fatalf("v2.2 PIC 封面在升级写回后丢失：%v", info.Cover)
	}
}

func TestRewriteMP3RejectsUnknownV22Frame(t *testing.T) {
	var body []byte
	body = append(body, v22TextFrame("TT2", "Old Title")...)
	body = append(body, v22Frame("ZZZ", []byte{0, 1, 2})...)

	audio := []byte{0xFF, 0xFB, 0x90, 0x64}
	path := filepath.Join(t.TempDir(), "unknown.mp3")
	original := append(id3v22Tag(body), audio...)
	if err := os.WriteFile(path, original, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := RewriteMP3(path, map[string]string{"title": "New Title"}, nil, false, nil); err == nil {
		t.Fatal("含未知 v2.2 帧时应拒绝写回，避免静默丢字段")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, original) {
		t.Fatalf("拒绝写回时源文件被改动")
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

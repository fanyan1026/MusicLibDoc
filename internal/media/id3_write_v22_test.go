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

// P0 回归：完全没有 ID3v2 的老 MP3（只有 ID3v1 或裸帧）在写标签时，
// 读标签头已把文件偏移推到 10，写回必须 Seek 回 0，否则会丢掉开头 10 字节音频。
func TestRewriteMP3KeepsAudioWhenNoID3Header(t *testing.T) {
	audio := bytes.Repeat([]byte{0xFF, 0xFB, 0x90, 0x64, 0x00, 0x01}, 34) // 204 字节
	path := filepath.Join(t.TempDir(), "plain.mp3")
	if err := os.WriteFile(path, audio, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := RewriteMP3(path, map[string]string{"title": "裸帧测试"}, nil, false, nil); err != nil {
		t.Fatalf("无 ID3v2 的 MP3 应能写标签，实际报错：%v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) <= len(audio) || string(raw[:3]) != "ID3" {
		t.Fatalf("写回后应带 ID3 标签且保留音频，实际长度 %d", len(raw))
	}
	if !bytes.HasSuffix(raw, audio) {
		t.Fatal("写回后音频数据被截断：文件开头 10 字节被丢弃")
	}
	if !bytes.Equal(raw[len(raw)-len(audio):len(raw)-len(audio)+10], audio[:10]) {
		t.Fatal("音频首字节未原样保留")
	}
}

// iTunes 早期写进 ID3v2.2 的归并/排序类帧（TCP/TST/TSP/TSA/TS2/TSC/TDA）
// 必须能升级到 v2.3，否则这些老文件会「能扫不能修」。
func TestRewriteMP3UpgradesV22NonStandardFrames(t *testing.T) {
	var body []byte
	body = append(body, v22TextFrame("TT2", "Old Title")...)
	for _, id := range []string{"TCP", "TST", "TSP", "TSA", "TS2", "TSC", "TDA"} {
		body = append(body, v22TextFrame(id, "1")...)
	}
	audio := []byte{0xFF, 0xFB, 0x90, 0x64, 0x00, 0x00}
	path := filepath.Join(t.TempDir(), "itunes-v22.mp3")
	if err := os.WriteFile(path, append(id3v22Tag(body), audio...), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := RewriteMP3(path, map[string]string{"title": "New Title"}, nil, false, nil); err != nil {
		t.Fatalf("常见非标准 v2.2 帧不应阻止升级：%v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"TCMP", "TSOT", "TSOP", "TSOA", "TSO2", "TSOC", "TDAT"} {
		if !bytes.Contains(raw, []byte(want)) {
			t.Fatalf("升级后缺少映射帧 %s", want)
		}
	}
	if !bytes.HasSuffix(raw, audio) {
		t.Fatal("升级写回后音频数据被改动")
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

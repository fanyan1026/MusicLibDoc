package media

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFormatMismatchDetectsWrongExtension(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	flac := append([]byte("fLaC"), make([]byte, 32)...)
	mp3 := append([]byte("ID3"), make([]byte, 20)...)
	mp4 := append([]byte{0, 0, 0, 16, 'f', 't', 'y', 'p'}, make([]byte, 12)...)

	if actual, bad := FormatMismatch(write("song.mp3", flac)); !bad || actual != "flac" {
		t.Fatalf("FLAC 伪装 mp3 应识别为扩展名不符：actual=%q bad=%v", actual, bad)
	}
	if _, bad := FormatMismatch(write("song.flac", flac)); bad {
		t.Fatal("正常 FLAC 不应判定不符")
	}
	if _, bad := FormatMismatch(write("song.m4a", mp4)); bad {
		t.Fatal("正常 M4A 不应判定不符")
	}
	if actual, bad := FormatMismatch(write("song.flac", mp3)); !bad || actual != "mp3" {
		t.Fatalf("MP3 伪装 flac 应识别为扩展名不符：actual=%q bad=%v", actual, bad)
	}
	if actual, bad := FormatMismatch(write("song.mp3", mp4)); !bad || actual != "mp4" {
		t.Fatalf("M4A 伪装 mp3 应识别为扩展名不符：actual=%q bad=%v", actual, bad)
	}
	if _, bad := FormatMismatch(write("unknown.xyz", []byte("random"))); bad {
		t.Fatal("无法识别容器时不应判定扩展名不符")
	}
}

func TestSniffAIFFFormMagic(t *testing.T) {
	for _, form := range []string{"AIFF", "AIFC"} {
		head := append([]byte("FORM\x00\x00\x00\x04"), []byte(form)...)
		if got := sniffContainerBytes(head); got != "aiff" {
			t.Fatalf("FORM/%s 应识别为 aiff，实际 %q", form, got)
		}
	}
	if got := sniffContainerBytes([]byte("RIFF\x00\x00\x00\x04AIFF")); got == "aiff" {
		t.Fatal("RIFF/AIFF 是错误魔数，不应识别为 aiff")
	}
}

func id3Tag(ver byte, body []byte, footer bool) []byte {
	flags := byte(0)
	if footer && ver >= 4 {
		flags = 0x10
	}
	out := []byte{'I', 'D', '3', ver, 0, flags, 0, 0, 0, 0}
	size := len(body)
	for i := 3; i >= 0; i-- {
		out[6+i] = byte(size & 0x7F)
		size >>= 7
	}
	out = append(out, body...)
	if footer && ver >= 4 {
		out = append(out, []byte{'3', 'D', 'I', ver, 0, flags, 0, 0, 0, 0}...)
	}
	return out
}

func writeSniffFile(t *testing.T, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "sample.bin")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSniffContainerSkipsID3Prefix(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		want string
	}{
		{"id3-flac", append(id3Tag(3, []byte("cover-bytes"), false), append([]byte("fLaC"), make([]byte, 16)...)...), "flac"},
		{"id3-aac", append(id3Tag(4, []byte("cover-bytes"), true), 0xFF, 0xF1, 0x50, 0x80, 0x02, 0x1F, 0xFC), "aac"},
		{"id3-mp3", append(id3Tag(3, []byte("cover-bytes"), false), 0xFF, 0xFB, 0x90, 0x64, 0x00, 0x00), "mp3"},
		{"two-id3-then-flac", append(append(id3Tag(3, []byte("first"), false), id3Tag(4, []byte("second"), false)...), append([]byte("fLaC"), make([]byte, 16)...)...), "flac"},
	}
	for _, tc := range cases {
		if got := SniffContainer(writeSniffFile(t, tc.data)); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestSniffContainerID3FallbackOnInvalidOrOversizedTag(t *testing.T) {
	truncated := append([]byte{'I', 'D', '3', 3, 0, 0, 0, 1, 0, 0}, []byte("fLaC")...)
	if got := SniffContainer(writeSniffFile(t, truncated)); got != "mp3" {
		t.Fatalf("截断 ID3 标签应保留旧口径 mp3，实际 %q", got)
	}
	// 声明 33MiB 标签体，超过 maxID3TagBody，不能盲目跳过。
	oversized := []byte{'I', 'D', '3', 3, 0, 0, 0x10, 0x40, 0x00, 0x00}
	oversized = append(oversized, []byte("fLaC")...)
	if got := SniffContainer(writeSniffFile(t, oversized)); got != "mp3" {
		t.Fatalf("超大 ID3 标签应回退 mp3，实际 %q", got)
	}
	plain := append([]byte("fLaC"), make([]byte, 16)...)
	if got := SniffContainer(writeSniffFile(t, plain)); got != "flac" {
		t.Fatalf("无 ID3 前缀的 FLAC 应识别为 flac，实际 %q", got)
	}
}

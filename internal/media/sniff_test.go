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

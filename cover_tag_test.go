package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestRewriteMP3EmbedsAndReplacesCover(t *testing.T) {
	p := filepath.Join(t.TempDir(), "cover.mp3")
	audio := []byte{0xff, 0xfb, 0x90, 0x64, 0x00, 0x00}
	if err := os.WriteFile(p, append(id3v23(nil), audio...), 0o600); err != nil {
		t.Fatal(err)
	}
	jpeg := []byte{0xff, 0xd8, 0xff, 0x01, 0x02}
	png := []byte{0x89, 'P', 'N', 'G', 0x01, 0x02, 0x03, 0x04, 0x05}
	if err := rewriteMP3(p, map[string]string{"album": "Album"}, nil, false, jpeg); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Count(data, []byte("APIC")) != 1 || !bytes.Contains(data, []byte("image/jpeg")) {
		t.Fatalf("JPEG 封面未正确写入 APIC")
	}
	if err := rewriteMP3(p, map[string]string{"album": "Album"}, nil, false, png); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Count(data, []byte("APIC")) != 1 || !bytes.Contains(data, []byte("image/png")) {
		t.Fatalf("替换封面后应只保留一个 PNG APIC，实际 APIC=%d", bytes.Count(data, []byte("APIC")))
	}
}

func TestRewriteMP3KeepsTextFramesUnlessAskedToChange(t *testing.T) {
	p := filepath.Join(t.TempDir(), "tags.mp3")
	body := append(textFrame("TIT2", "Title"), textFrame("TPE1", "Singer")...)
	body = append(body, textFrame("TALB", "Album")...)
	audio := []byte{0xff, 0xfb, 0x90, 0x64}
	if err := os.WriteFile(p, append(id3v23(body), audio...), 0o600); err != nil {
		t.Fatal(err)
	}
	// 只写封面：三个文本帧必须原样保留。
	if err := rewriteMP3(p, nil, nil, false, []byte{0xff, 0xd8, 0xff, 0x01}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Title", "Singer", "Album"} {
		if !bytes.Contains(data, []byte(want)) {
			t.Fatalf("只嵌封面不应删除标签 %q", want)
		}
	}
	// 只改歌手：标题和专辑保留，歌手换成新值。
	if err := rewriteMP3(p, map[string]string{"artist": "NewSinger"}, nil, false, nil); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("Title")) || !bytes.Contains(data, []byte("Album")) {
		t.Fatal("只改歌手不应删除标题和专辑")
	}
	if !bytes.Contains(data, []byte("NewSinger")) {
		t.Fatal("新歌手标签未正确写入")
	}
}

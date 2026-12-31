package media

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteAudioTagsSyncsID3v1ClearAndUpdate(t *testing.T) {
	audio, err := os.ReadFile(filepath.Join("testdata", "tone.mp3"))
	if err != nil {
		t.Fatal(err)
	}
	path := mp3WithID3v1(t, t.TempDir(), audio)

	if err := WriteAudioTags(path, map[string]string{"title": "", "artist": ""}, nil, false); err != nil {
		t.Fatalf("清空标签失败: %v", err)
	}
	v1, ok := readID3v1(path)
	if !ok {
		t.Fatal("清空后 ID3v1 标签丢失")
	}
	if got := decodeID3v1Text(v1.title[:]); got != "" {
		t.Fatalf("ID3v1 标题未清空: %q", got)
	}
	if got := decodeID3v1Text(v1.artist[:]); got != "" {
		t.Fatalf("ID3v1 歌手未清空: %q", got)
	}
	info, err := ReadAudio(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Title != "" || info.Artist != "" {
		t.Fatalf("清空后回读仍带旧值: %+v", info)
	}

	if err := WriteAudioTags(path, map[string]string{"title": "新标题", "artist": "新歌手"}, nil, false); err != nil {
		t.Fatalf("更新标签失败: %v", err)
	}
	v1, ok = readID3v1(path)
	if !ok {
		t.Fatal("更新后 ID3v1 标签丢失")
	}
	if got := decodeID3v1Text(v1.title[:]); got != "新标题" {
		t.Fatalf("ID3v1 标题未同步: %q", got)
	}
	if got := decodeID3v1Text(v1.artist[:]); got != "新歌手" {
		t.Fatalf("ID3v1 歌手未同步: %q", got)
	}
}

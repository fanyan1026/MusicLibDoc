package media

import (
	"os"
	"path/filepath"
	"testing"
)

// UpdateFlacTags 不能就地往调用方的 updates map 里加 "lyrics"：
// 调用方复用一个 map 连续处理多首曲目时，会把这一首的歌词带进下一首。
func TestUpdateFlacTagsDoesNotMutateCallerMap(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "alias.flac")
	var f []byte
	f = append(f, []byte("fLaC")...)
	f = append(f, flacBlockHeader(0, make([]byte, 34), false)...)  // STREAMINFO
	f = append(f, flacBlockHeader(4, []byte{0, 0, 0, 0}, true)...) // VORBIS_COMMENT（空）
	f = append(f, 0xFF, 0xF8, 0, 0, 0, 0, 0, 0)
	if err := os.WriteFile(path, f, 0o644); err != nil {
		t.Fatal(err)
	}

	updates := map[string]string{"title": "T"}
	lyrics := "[00:01.00]hello"
	if err := UpdateFlacTags(path, updates, &lyrics, false, nil); err != nil {
		t.Fatalf("写 FLAC 标签失败：%v", err)
	}
	if _, ok := updates["lyrics"]; ok {
		t.Fatalf("UpdateFlacTags 改写了调用方的 map：%v", updates)
	}
	if len(updates) != 1 || updates["title"] != "T" {
		t.Fatalf("调用方 map 被改动：%v", updates)
	}

	info, err := ReadFLAC(path)
	if err != nil {
		t.Fatalf("回读失败：%v", err)
	}
	if len(info.Lyrics) == 0 {
		t.Fatal("歌词没有写进文件")
	}
}

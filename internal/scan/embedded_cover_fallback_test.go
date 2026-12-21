package scan_test

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 内嵌封面字节数超过 200KB 但解码失败时，旧逻辑直接返回空路径，
// 曲库里就不会留下 cover_embedded_path，页面白板。现在应原样落盘，
// 让 /api/cover 至少能把原图发出去。
func TestPickEmbeddedCoverFallsBackToOriginalWhenThumbFails(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()

	broken := bytes.Repeat([]byte{0xFF}, 300*1024)
	audio := filepath.Join(dir, "broken-cover.flac")
	path, data := scan.PickEmbeddedCover(audio, broken)
	if path == "" {
		t.Fatal("解码失败的大封面也应返回落地路径")
	}
	if !bytes.Equal(data, broken) {
		t.Fatalf("应回退为原始字节：got %d bytes, want %d", len(data), len(broken))
	}
	scan.EmbeddedCoverWork.Delete(path)
}

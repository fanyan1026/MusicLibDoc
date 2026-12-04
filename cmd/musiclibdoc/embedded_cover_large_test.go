package main

import (
	"bytes"
	"image"
	"image/jpeg"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func largeJPEGForTest(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 900, 900))
	r := rand.New(rand.NewSource(42))
	for i := range img.Pix {
		img.Pix[i] = byte(r.Intn(256))
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	if buf.Len() <= 200*1024 {
		t.Fatalf("测试图不够大，无法触发缩略分支：%d bytes", buf.Len())
	}
	return buf.Bytes()
}

// 大于 200KB 的内嵌封面过去会被整张跳过，导致明明 FLAC 里有图，
// 曲库却不显示封面。现在应缩成 240px 缩略图后落盘，内存也不会暴涨。
func TestPickEmbeddedCoverDownscalesLargeCover(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()

	big := largeJPEGForTest(t)
	audio := filepath.Join(dir, "song.flac")
	p, data := scan.PickEmbeddedCover(audio, big)
	if p == "" || len(data) == 0 {
		t.Fatal("大封面应生成可落盘的缩略图")
	}
	if !strings.HasPrefix(filepath.Base(p), "embedded-") {
		t.Fatalf("落地文件名不对：%s", p)
	}
	if len(data) >= len(big) {
		t.Fatalf("应缩成小图，原图 %d / 缩略 %d", len(big), len(data))
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("缩略图不是有效图片：%v", err)
	}
	if cfg.Width != media.CoverThumbWidth {
		t.Fatalf("缩略图宽度应为 %d，实际 %d", media.CoverThumbWidth, cfg.Width)
	}
	defer scan.EmbeddedCoverWork.Delete(p)
	scan.EmbeddedCoverWork.Store(p, data)

	// coverOnce 可能已被别的用例消耗，测试里显式建目录。
	if err := os.MkdirAll(filepath.Join(store.DataDir(), "covers"), 0o755); err != nil {
		t.Fatal(err)
	}
	scan.FlushEmbeddedCovers()
	st, err := os.Stat(p)
	if err != nil {
		t.Fatalf("缩略图未落盘：%v", err)
	}
	if st.Size() != int64(len(data)) {
		t.Fatalf("落盘大小不一致：%d vs %d", st.Size(), len(data))
	}
}

func TestPickEmbeddedCoverPathChangesWithContent(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()
	audio := filepath.Join(dir, "song.flac")
	coverA := []byte("cover-A")
	coverB := []byte("cover-B")
	pathA, dataA := scan.PickEmbeddedCover(audio, coverA)
	pathB, dataB := scan.PickEmbeddedCover(audio, coverB)
	if pathA == "" || pathB == "" || len(dataA) == 0 || len(dataB) == 0 {
		t.Fatal("小封面也应返回可落盘数据")
	}
	if pathA == pathB {
		t.Fatal("同一路径音频更换封面后不得继续命中旧缓存路径")
	}
	again, _ := scan.PickEmbeddedCover(audio, coverA)
	if again != pathA {
		t.Fatal("相同音频和封面内容应保持缓存路径稳定")
	}
}

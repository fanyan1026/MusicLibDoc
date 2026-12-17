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

func jpegForTest(t *testing.T, size int, seed int64, quality int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	r := rand.New(rand.NewSource(seed))
	for i := range img.Pix {
		img.Pix[i] = byte(r.Intn(256))
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// 内嵌封面按内容哈希命名：同一张图在不同曲目/专辑里共用一份文件，
// 换封面后路径随之改变。
func TestPickEmbeddedCoverContentAddressed(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()

	cover := jpegForTest(t, 300, 1, 90)
	audioA := filepath.Join(dir, "a.flac")
	audioB := filepath.Join(dir, "b.flac")
	pA, dataA := scan.PickEmbeddedCover(audioA, cover)
	pB, _ := scan.PickEmbeddedCover(audioB, cover)
	if pA == "" || len(dataA) == 0 {
		t.Fatal("应返回可落盘的封面路径")
	}
	if pA != pB {
		t.Fatalf("同一张图应跨曲目共用同一文件：%s vs %s", pA, pB)
	}
	if want := media.CoverHash(cover) + ".jpg"; filepath.Base(pA) != want {
		t.Fatalf("文件名应为内容哈希：got %s want %s", filepath.Base(pA), want)
	}
	if !strings.HasPrefix(pA, media.CoverStoreDir()) {
		t.Fatalf("应落在内容寻址目录：%s", pA)
	}
	other := jpegForTest(t, 300, 2, 90)
	pC, _ := scan.PickEmbeddedCover(audioA, other)
	if pC == pA {
		t.Fatal("不同内容必须得到不同路径")
	}
}

// 超过 1MiB 的超大内嵌图只保留 1000px 预览，避免扫描期原图常驻内存。
func TestPickEmbeddedCoverDownscalesHugeCover(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()

	big := jpegForTest(t, 2000, 7, 100)
	if len(big) <= media.CoverStoreOrigMax {
		t.Skipf("测试图不够大（%d 字节），跳过", len(big))
	}
	p, data := scan.PickEmbeddedCover(filepath.Join(dir, "song.flac"), big)
	if p == "" || len(data) == 0 {
		t.Fatal("大封面也应可落盘")
	}
	if len(data) >= len(big) {
		t.Fatalf("应缩成预览图：原图 %d / 预览 %d", len(big), len(data))
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("预览图不是有效图片：%v", err)
	}
	if cfg.Width != media.CoverStorePreviewWidth {
		t.Fatalf("预览宽度应为 %d，实际 %d", media.CoverStorePreviewWidth, cfg.Width)
	}
}

func TestFlushEmbeddedCoversWritesContentPath(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()

	cover := jpegForTest(t, 200, 3, 90)
	p, data := scan.PickEmbeddedCover(filepath.Join(dir, "song.flac"), cover)
	if p == "" {
		t.Fatal("应返回封面路径")
	}
	_ = os.Remove(p)
	scan.EmbeddedCoverWork.Delete(p)
	scan.EmbeddedCoverWork.Store(p, data)
	scan.FlushEmbeddedCovers()
	st, err := os.Stat(p)
	if err != nil {
		t.Fatalf("封面未落盘：%v", err)
	}
	if st.Size() != int64(len(data)) {
		t.Fatalf("落盘大小不一致：%d vs %d", st.Size(), len(data))
	}
}

// 落盘失败必须回报失败路径：调用方据此清掉曲目里的 cover_* 字段，
// 否则曲库指向不存在的文件、封面接口一直 404。
// 用「obj 位置被一个同名文件占住」模拟目录不可写，Windows/Linux 都稳定复现。
func TestFlushEmbeddedCoversReportsFailedPaths(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()

	cover := jpegForTest(t, 200, 5, 90)
	p, data := scan.PickEmbeddedCover(filepath.Join(dir, "song.flac"), cover)
	if p == "" {
		t.Fatal("应返回封面路径")
	}
	_ = os.Remove(p)
	blocker := media.CoverStoreDir()
	if err := os.MkdirAll(filepath.Dir(blocker), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(blocker); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(blocker, []byte("block"), 0o600); err != nil {
		t.Fatal(err)
	}
	scan.EmbeddedCoverWork.Delete(p)
	scan.EmbeddedCoverWork.Store(p, data)
	failed, failedPaths := scan.FlushEmbeddedCovers()
	if failed != 1 || !failedPaths[p] {
		t.Fatalf("应回报 1 条失败路径，实际 failed=%d paths=%v", failed, failedPaths)
	}

	// 0 字节残骸不能被当成有效缓存：恢复目录后应重新写入非空内容。
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(blocker, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	scan.EmbeddedCoverWork.Store(p, data)
	scan.FlushEmbeddedCovers()
	st, err := os.Stat(p)
	if err != nil {
		t.Fatalf("恢复目录后应重新落盘：%v", err)
	}
	if st.Size() == 0 {
		t.Fatal("0 字节缓存应被重新写入非空内容")
	}
}

// 曲库记录里落盘失败的封面字段要被清掉，成功的不受影响。
func TestDropFailedEmbeddedCovers(t *testing.T) {
	tracks := []scan.Obj{
		{"cover_embedded_path": "/d/covers/obj/a.jpg", "cover_hash": "a"},
		{"cover_embedded_path": "/d/covers/obj/b.jpg", "cover_hash": "b"},
	}
	n := scan.DropFailedEmbeddedCovers(tracks, map[string]bool{"/d/covers/obj/a.jpg": true})
	if n != 1 {
		t.Fatalf("应清掉 1 条失败记录，实际 %d", n)
	}
	if _, ok := tracks[0]["cover_hash"]; ok {
		t.Fatal("失败曲目的 cover_hash 应删除")
	}
	if tracks[1]["cover_hash"] != "b" {
		t.Fatal("成功曲目不应受影响")
	}
}

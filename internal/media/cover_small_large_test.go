package media

import (
	"bytes"
	"image"
	"image/jpeg"
	"image/png"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 有些封面像素不大，但 PNG 原图超过 200KB。旧逻辑因为 cfg.Width <= 240
// 直接 return nil，扫描阶段把封面整个丢掉，页面就不显示图。
func TestThumbnailJPEGKeepsSmallDimensionLargePNG(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 240, 240))
	r := rand.New(rand.NewSource(7))
	for i := range img.Pix {
		img.Pix[i] = byte(r.Intn(256))
	}
	var src bytes.Buffer
	if err := png.Encode(&src, img); err != nil {
		t.Fatal(err)
	}
	if src.Len() <= 200*1024 {
		t.Fatalf("测试图不够大：%d bytes", src.Len())
	}

	out := ThumbnailJPEG(src.Bytes())
	if len(out) == 0 {
		t.Fatal("尺寸不超过 240 但字节数大的 PNG 也应生成缩略图")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("缩略图无效：%v", err)
	}
	if format != "jpeg" || cfg.Width > CoverThumbWidth {
		t.Fatalf("期望 <=%dpx 的 JPEG，实际 %s %dx%d", CoverThumbWidth, format, cfg.Width, cfg.Height)
	}
	// 重新编码后必须真的变小，否则落到扫描暂存表还是浪费内存。
	if len(out) >= src.Len() {
		t.Fatalf("重新编码后没有变小：原 %d / 新 %d", src.Len(), len(out))
	}
	// 确认输出能被正常 JPEG 解码，前端能显示。
	if _, err := jpeg.Decode(bytes.NewReader(out)); err != nil {
		t.Fatalf("JPEG 解码失败：%v", err)
	}
}

func TestCoverStoreLegacyThumbStatsAndForceGC(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	root := CoverRoot()
	if err := os.MkdirAll(CoverStoreDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	files := []string{
		"embedded-keep.jpg",
		"embedded-stale.jpg",
		strings.Repeat("a", 32) + ".jpg",
		strings.Repeat("b", 64) + ".jpg",
		"not-a-cover.txt",
	}
	for _, name := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	newHash := "0123456789abcdef"
	if err := os.WriteFile(CoverStorePath(newHash), []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	// force 也保留「刚写入 2 分钟」保护，测试要把文件改成旧的才会被清。
	old := time.Now().Add(-time.Hour)
	for _, p := range []string{
		filepath.Join(root, "embedded-stale.jpg"),
		filepath.Join(root, strings.Repeat("a", 32)+".jpg"),
		filepath.Join(root, strings.Repeat("b", 64)+".jpg"),
		CoverStorePath(newHash),
	} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}

	nf, _, lf, _, _, _ := CoverStoreStats()
	if nf != 1 || lf != 4 {
		t.Fatalf("统计应包含新封面 1 个、旧封面/缩略图 4 个，实际 new=%d legacy=%d", nf, lf)
	}
	freed, removed, _, _ := CoverStoreGC(map[string]bool{}, map[string]bool{"embedded-keep.jpg": true}, 0)
	if removed != 4 || freed <= 0 {
		t.Fatalf("force 应删除 2 个无引用旧文件、2 个旧缩略图和 1 个新缓存，实际 removed=%d freed=%d", removed, freed)
	}
	if _, err := os.Stat(filepath.Join(root, "embedded-keep.jpg")); err != nil {
		t.Fatalf("仍被曲库引用的旧封面必须保留：%v", err)
	}
	for _, name := range []string{"embedded-stale.jpg", strings.Repeat("a", 32) + ".jpg", strings.Repeat("b", 64) + ".jpg"} {
		if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Fatalf("无引用旧文件应被清理：%s", name)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "not-a-cover.txt")); err != nil {
		t.Fatalf("非封面文件不应受影响：%v", err)
	}
}

func TestTouchCoverDoesNotFlushImmediately(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	resetCoverAccessForTest()
	defer resetCoverAccessForTest()

	touchCover("0123456789abcdef")
	if _, err := os.Stat(coverAccessFile()); !os.IsNotExist(err) {
		t.Fatalf("首次看图不应立刻写 access.json：%v", err)
	}
}

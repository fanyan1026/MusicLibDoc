package media_test

import (
	"bytes"
	"encoding/hex"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 旧缩略图（hex 命名）应在版本变化时清理，embedded-* 文件不能动。
func TestCoverThumbGCCleansOnlyOldThumbs(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "covers")
	t.Setenv("TRIM_PKGVAR", filepath.Dir(dir))
	store.InitPathsForTest()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	oldThumb := filepath.Join(dir, strings.Repeat("a", 32)+".jpg")
	oldThumb64 := filepath.Join(dir, strings.Repeat("b", 64)+".jpg")
	embedded := filepath.Join(dir, "embedded-abc123.jpg")
	marker := filepath.Join(dir, ".thumb-version")
	for _, p := range []string{oldThumb, oldThumb64, embedded} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// 确认测试文件名符合清理条件
	if _, err := hex.DecodeString(strings.Repeat("a", 32)); err != nil {
		t.Fatal(err)
	}
	if _, err := hex.DecodeString(strings.Repeat("b", 64)); err != nil {
		t.Fatal(err)
	}

	media.ThumbGCBefore(time.Now())

	for _, p := range []string{oldThumb, oldThumb64} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("旧 32/64 位 hex 缩略图应被清理：%s", filepath.Base(p))
		}
	}
	if _, err := os.Stat(embedded); err != nil {
		t.Fatal("embedded-* 封面不应被清理")
	}
	b, err := os.ReadFile(marker)
	if err != nil || strings.TrimSpace(string(b)) != media.CoverThumbVersion {
		t.Fatalf("版本标记应写入 %q, got %q err=%v", media.CoverThumbVersion, b, err)
	}
}

// 延迟 GC 不能把服务启动后刚生成的新版缩略图当旧图删掉。
func TestThumbGCBeforeKeepsNewThumbs(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "covers")
	t.Setenv("TRIM_PKGVAR", filepath.Dir(dir))
	store.InitPathsForTest()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	oldThumb := filepath.Join(dir, strings.Repeat("a", 32)+".jpg")
	newThumb := filepath.Join(dir, strings.Repeat("b", 32)+".jpg")
	for _, p := range []string{oldThumb, newThumb} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	oldTime := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(oldThumb, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	media.ThumbGCBefore(time.Now().Add(-time.Minute))
	if _, err := os.Stat(oldThumb); !os.IsNotExist(err) {
		t.Fatal("启动前生成的旧缩略图应被清理")
	}
	if _, err := os.Stat(newThumb); err != nil {
		t.Fatal("启动后生成的缩略图不能误删")
	}
}

// 小图回退原图时只缓存 1 分钟，避免大图占浏览器缓存一天导致缩略图永不被请求。
func TestServeCoverFallbackShortCache(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()
	src := filepath.Join(dir, "small.png")
	// 尺寸 <= 240px，FinishCoverThumb 会跳过，直接发原图。
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 120, 100))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, pngBuf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	media.ServeCover(rec, httptest.NewRequest(http.MethodGet, "/api/cover", nil), src)
	if cc := rec.Header().Get("Cache-Control"); cc != "private, max-age=60" {
		t.Fatalf("回退原图应短缓存 60s 且仅限私有缓存, got %q", cc)
	}

	// 已生成合法缩略图时应走 24 小时缓存，同样不能标成 public。
	thumb := media.CoverThumbPath(src)
	if err := os.MkdirAll(filepath.Dir(thumb), 0o750); err != nil {
		t.Fatal(err)
	}
	var thumbBuf bytes.Buffer
	if err := jpeg.Encode(&thumbBuf, image.NewRGBA(image.Rect(0, 0, 120, 80)), &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(thumb, thumbBuf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	media.ServeCover(rec, httptest.NewRequest(http.MethodGet, "/api/cover", nil), src)
	if cc := rec.Header().Get("Cache-Control"); cc != "private, max-age=86400" {
		t.Fatalf("缩略图应私有缓存 24h, got %q", cc)
	}
}

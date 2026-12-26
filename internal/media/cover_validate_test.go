package media

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func writeValidTestCover(t *testing.T, path string, width, height int) {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestServeCoverHashRejectsAndRemovesCorruptCache(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	resetCoverAccessForTest()
	defer resetCoverAccessForTest()
	const hash = "a1b2c3d4e5f60718"
	if err := os.MkdirAll(CoverStoreDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	orig := CoverStorePath(hash)
	if err := os.WriteFile(orig, []byte("not-a-real-jpeg"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/cover", nil)
	if ServeCoverHash(rec, req, hash) {
		t.Fatal("损坏的缓存封面不应被当成正常图片返回")
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("损坏封面返回 false 时不应写响应体，实际 %q", rec.Body.String())
	}
	if _, err := os.Stat(orig); !os.IsNotExist(err) {
		t.Fatalf("损坏缓存文件应被删除，stat err=%v", err)
	}
}

func TestServeCoverHashRegeneratesCorruptThumbFromValidOrig(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	resetCoverAccessForTest()
	defer resetCoverAccessForTest()
	const hash = "b1c2d3e4f5061728"
	if err := os.MkdirAll(CoverStoreDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	writeValidTestCover(t, CoverStorePath(hash), 640, 320)
	thumb := CoverStoreThumbPath(hash)
	if err := os.WriteFile(thumb, []byte("truncated-jpeg"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/cover", nil)
	if !ServeCoverHash(rec, req, hash) {
		t.Fatal("缩略图损坏时应从有效原图重建并返回")
	}
	thumbData, err := os.ReadFile(thumb)
	if err != nil || !coverImageBytesValid(thumbData) {
		t.Fatalf("应重建有效缩略图：err=%v len=%d", err, len(thumbData))
	}
}

func TestCoverImageBytesValidAcceptAllEmbeddedFormats(t *testing.T) {
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 8, 8)), &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	if !coverImageBytesValid(append(append([]byte(nil), jpg.Bytes()...), 0, 0, 0, 0)) {
		t.Fatal("带尾部填充字节的 JPEG 应视为完整")
	}
	var gifBuf bytes.Buffer
	pal := color.Palette{color.Black, color.White}
	if err := gif.Encode(&gifBuf, image.NewPaletted(image.Rect(0, 0, 2, 2), pal), nil); err != nil {
		t.Fatal(err)
	}
	if !coverImageBytesValid(gifBuf.Bytes()) {
		t.Fatal("合法 GIF 封面不应被判为损坏")
	}
	webp := make([]byte, 24)
	copy(webp[:4], "RIFF")
	copy(webp[8:12], "WEBP")
	binary.LittleEndian.PutUint32(webp[4:8], uint32(len(webp)-8))
	if !coverImageBytesValid(webp) {
		t.Fatal("RIFF 长度一致的 WebP 封面不应被判为损坏")
	}
	if coverImageBytesValid([]byte("not-an-image")) {
		t.Fatal("非图片数据仍应判为损坏")
	}
}

func TestServeCoverHashKeepsSmallRawGIFCover(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	resetCoverAccessForTest()
	defer resetCoverAccessForTest()
	const hash = "c1d2e3f405162738"
	if err := os.MkdirAll(CoverStoreDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	orig := CoverStorePath(hash)
	var gifBuf bytes.Buffer
	pal := color.Palette{color.Black, color.White}
	if err := gif.Encode(&gifBuf, image.NewPaletted(image.Rect(0, 0, 300, 300), pal), nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(orig, gifBuf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/cover", nil)
	if !ServeCoverHash(rec, req, hash) {
		t.Fatal("≤500px 的合法 GIF 原始封面应直接返回")
	}
	if _, err := os.Stat(orig); err != nil {
		t.Fatalf("合法 GIF 封面不能被读时校验删除：%v", err)
	}
}

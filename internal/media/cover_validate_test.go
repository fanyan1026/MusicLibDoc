package media

import (
	"bytes"
	"image"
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

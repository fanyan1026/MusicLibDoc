package media

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	if !coverImageBytesValid(validTestWebP(t)) {
		t.Fatal("合法 WebP 封面不应被判为损坏")
	}
	if coverImageBytesValid([]byte("not-an-image")) {
		t.Fatal("非图片数据仍应判为损坏")
	}
}

// 1x1 VP8L WebP；测试不依赖模块缓存或外部图片文件。
func validTestWebP(t *testing.T) []byte {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// 合法 JPEG 头 + EOI，但 20000×20000 的解压炸弹必须在 DecodeConfig 后被挡住。
func hugePixelJPEG() []byte {
	return []byte{
		0xFF, 0xD8,
		0xFF, 0xC0, 0x00, 0x11, 0x08, 0x4E, 0x20, 0x4E, 0x20, 0x03,
		0x01, 0x11, 0x00, 0x02, 0x11, 0x01, 0x03, 0x11, 0x01,
		0xFF, 0xDA, 0x00, 0x0C, 0x03, 0x01, 0x00, 0x02, 0x11, 0x03, 0x11, 0x00, 0x3F, 0x00,
		0x00,
		0xFF, 0xD9,
	}
}

func TestCoverValidationRejectsHugePixelHeader(t *testing.T) {
	huge := hugePixelJPEG()
	cfg, _, err := image.DecodeConfig(bytes.NewReader(huge))
	if err != nil || cfg.Width != 20000 || cfg.Height != 20000 {
		t.Fatalf("测试夹具应能解析出 20000x20000：cfg=%+v err=%v", cfg, err)
	}
	if _, _, err := NormalizeCoverForEmbedding(huge); err == nil || !strings.Contains(err.Error(), "超过解码像素上限") {
		t.Fatalf("绑定内嵌封面应因像素超限失败：%v", err)
	}
	if _, ok := NormalizeEmbeddedCoverForCache(huge); ok {
		t.Fatal("缓存归一化不应放行超大像素封面")
	}
	if coverImageBytesValid(huge) {
		t.Fatal("读时校验不应放行超大像素封面")
	}
}

func TestServeCoverRejectsAndRebuildsCorruptCacheThumb(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	srcDir := t.TempDir()
	src := filepath.Join(srcDir, "cover.jpg")
	writeValidTestCover(t, src, 640, 480)
	thumb := CoverThumbPath(src)
	if err := os.MkdirAll(filepath.Dir(thumb), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(thumb, []byte("corrupt-thumb"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	if !ServeCover(rec, httptest.NewRequest(http.MethodGet, "/api/cover", nil), src) {
		t.Fatal("坏缩略图应被删除并由有效源图重建")
	}
	if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
		t.Fatalf("重建后应返回有效响应：code=%d len=%d", rec.Code, rec.Body.Len())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private, max-age=86400" {
		t.Fatalf("重建后的缩略图应私有缓存 24h，实际 %q", cc)
	}
	got, err := os.ReadFile(thumb)
	if err != nil || !coverImageBytesValid(got) {
		t.Fatalf("缩略图应被重建为合法 JPEG：err=%v len=%d", err, len(got))
	}
}

func TestServeCoverRejectsCorruptAlbumSource(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	srcDir := t.TempDir()
	src := filepath.Join(srcDir, "cover.jpg")
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 64, 64)), nil); err != nil {
		t.Fatal(err)
	}
	corrupt := buf.Bytes()[:buf.Len()-2] // 截断 EOI
	if err := os.WriteFile(src, corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	if ServeCover(rec, httptest.NewRequest(http.MethodGet, "/api/cover", nil), src) {
		t.Fatal("损坏的专辑原图不应返回 true")
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("拒绝损坏原图时不应提前写响应体：%q", rec.Body.String())
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("专辑目录原图不属于缓存，不应被删除：%v", err)
	}
}

func TestServeCoverDeletesCorruptCacheFallback(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	if err := os.MkdirAll(CoverRoot(), 0o750); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(CoverRoot(), "embedded-corrupt.jpg")
	if err := os.WriteFile(src, []byte("not-a-jpeg"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	if ServeCover(rec, httptest.NewRequest(http.MethodGet, "/api/cover", nil), src) {
		t.Fatal("缓存目录内的损坏回退图不应被返回")
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("缓存目录内的损坏回退图应被删除：%v", err)
	}
}

func TestDeleteCorruptCoverFileSkipsRebuiltFile(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	if err := os.MkdirAll(CoverRoot(), 0o750); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(CoverRoot(), "rebuild-race.jpg")
	if err := os.WriteFile(p, []byte("old-corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldSt, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	var good bytes.Buffer
	if err := jpeg.Encode(&good, image.NewRGBA(image.Rect(0, 0, 64, 64)), nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, good.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	newTime := oldSt.ModTime().Add(2 * time.Second)
	if err := os.Chtimes(p, newTime, newTime); err != nil {
		t.Fatal(err)
	}
	// 模拟另一个请求在释放读锁后重建了同一路径：旧判定不能删掉新文件。
	deleteCorruptCoverFile(p, oldSt)
	got, err := os.ReadFile(p)
	if err != nil || !bytes.Equal(got, good.Bytes()) {
		t.Fatalf("复核发现文件已重建时不应删除：err=%v len=%d", err, len(got))
	}
}

func TestDeleteCorruptCoverFileDeletesUnchanged(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	if err := os.MkdirAll(CoverRoot(), 0o750); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(CoverRoot(), "corrupt.jpg")
	if err := os.WriteFile(p, []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	deleteCorruptCoverFile(p, st)
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("未变化的确坏文件应被删除：%v", err)
	}
}

func TestReadValidCoverFileRejectsOversizedCache(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	if err := os.MkdirAll(CoverRoot(), 0o750); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(CoverRoot(), "oversized.jpg")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(coverValidateMaxBytes + 1); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()
	if _, _, ok := readValidCoverFile(p); ok {
		t.Fatal("超过校验上限的缓存文件必须 fail-closed")
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("超过校验上限的缓存文件应被删除：%v", err)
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

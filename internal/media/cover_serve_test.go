package media

import (
	"bytes"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// /api/cover、/api/track/cover 的兜底链依赖 ServeCover 的返回值：源图在
// FindCover 之后被删或读不出时必须返回 false 且不写响应，调用方才能继续尝试
// cover_hash / 内嵌封面；旧实现直接 404，用户看到的就是「封面加载失败」。
func TestServeCoverReportsUnusableSource(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	missing := filepath.Join(t.TempDir(), "missing.jpg")
	rec := httptest.NewRecorder()
	if ServeCover(rec, httptest.NewRequest(http.MethodGet, "/api/cover", nil), missing) {
		t.Fatal("源图不存在时应返回 false")
	}
	if rec.Body.Len() != 0 || rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "" {
		t.Fatalf("失败时不应提前写出响应：code=%d body=%q", rec.Code, rec.Body.String())
	}

	// 可用源图：写出 200 并返回 true。
	src := filepath.Join(t.TempDir(), "cover.jpg")
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 8, 8)), nil); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	if !ServeCover(rec, httptest.NewRequest(http.MethodGet, "/api/cover", nil), src) {
		t.Fatal("可用源图应返回 true")
	}
	if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
		t.Fatalf("应写出封面内容：code=%d bytes=%d", rec.Code, rec.Body.Len())
	}
}

package httpapi

// 播放缓存的两条「修复型」缓存链：去封面 FLAC 与 faststart M4A。
// 这两条都在真实播放路径上，以前整段 0%：一旦缓存键或命中判断错，
// 用户看到的就是「每次点播放都重新转码」或「进度条一直 0/0」。

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func tempDataDir(t *testing.T) {
	t.Helper()
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
}

// writeFlacWithCover 造一份「带 PICTURE 块」的最小 FLAC，音频段足够长以过完整性门槛。
func writeFlacWithCover(t *testing.T, dir string) string {
	t.Helper()
	block := func(last bool, typ byte, body []byte) []byte {
		h := byte(typ & 0x7F)
		if last {
			h |= 0x80
		}
		n := len(body)
		return append([]byte{h, byte(n >> 16), byte(n >> 8), byte(n)}, body...)
	}
	streaminfo := block(false, 0, bytes.Repeat([]byte{1}, 34))
	picture := block(true, 6, bytes.Repeat([]byte{7}, 64))
	audio := bytes.Repeat([]byte{0x5A}, 3000)
	raw := append(append(append([]byte("fLaC"), streaminfo...), picture...), audio...)
	p := filepath.Join(dir, "withcover.flac")
	if err := os.WriteFile(p, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFlacFixCacheBuildsAndHits(t *testing.T) {
	tempDataDir(t)
	src := writeFlacWithCover(t, t.TempDir())

	out := playCache.FlacFix(src)
	if out == "" {
		t.Fatal("带封面的 FLAC 应产出 .nopic.flac 缓存")
	}
	if filepath.Ext(out) != ".flac" {
		t.Fatalf("缓存名应以 .flac 结尾：%s", out)
	}
	st, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if st.Size() > 1024 == false {
		t.Fatalf("缓存文件过小：%d", st.Size())
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(got, bytes.Repeat([]byte{7}, 64)) {
		t.Fatal("封面块必须被剥掉")
	}

	// 第二次必须命中同一路径（键锚定源文件，不是缓存文件）
	if again := playCache.FlacFix(src); again != out {
		t.Fatalf("缓存应命中同一路径：%s vs %s", out, again)
	}

	// 源文件换内容（纳秒 mtime 变）→ 键必须换，不能复用旧缓存
	if err := os.WriteFile(src, []byte("not a flac at all"), 0o600); err != nil {
		t.Fatal(err)
	}
	if stale := playCache.FlacFix(src); stale == out {
		t.Fatal("源文件变了不应复用旧缓存键")
	}
}

func TestFlacFixCacheRejectsBadSource(t *testing.T) {
	tempDataDir(t)
	if out := playCache.FlacFix(filepath.Join(t.TempDir(), "missing.flac")); out != "" {
		t.Fatalf("源不存在应返回空：%q", out)
	}
	bad := filepath.Join(t.TempDir(), "x.flac")
	if err := os.WriteFile(bad, []byte("NOPE"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := playCache.FlacFix(bad); out != "" {
		t.Fatalf("非 FLAC 应返回空：%q", out)
	}
}

func TestM4AFaststartCacheBuildsAndHits(t *testing.T) {
	tempDataDir(t)
	box := func(typ string, payload []byte) []byte {
		n := 8 + len(payload)
		b := []byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}
		b = append(b, []byte(typ)...)
		return append(b, payload...)
	}
	// moov 放在文件尾，正是 ffmpeg 默认产出的形态
	raw := append(append(box("ftyp", []byte("isom0000")), box("mdat", bytes.Repeat([]byte{0x11}, 2000))...), box("moov", []byte("MVHD"))...)
	src := filepath.Join(t.TempDir(), "a.m4a")
	if err := os.WriteFile(src, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	out := playCache.M4AFaststart(src)
	if out == "" {
		t.Fatal("moov 在尾部的 M4A 应产出 faststart 缓存")
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(raw) {
		t.Fatalf("重排不应改变长度：%d vs %d", len(got), len(raw))
	}
	if !bytes.Contains(got, []byte("moov")) || !bytes.Contains(got, []byte("mdat")) {
		t.Fatalf("输出缺少 moov/mdat：%s", got[:16])
	}
	idxMoov, idxMdat := bytes.Index(got, []byte("moov")), bytes.Index(got, []byte("mdat"))
	if idxMoov > idxMdat {
		t.Fatalf("moov 应前移到 mdat 之前：moov=%d mdat=%d", idxMoov, idxMdat)
	}

	if again := playCache.M4AFaststart(src); again != out {
		t.Fatalf("第二次应命中缓存：%s vs %s", out, again)
	}

	// 本来就 faststart 的文件不该产出缓存
	good := filepath.Join(t.TempDir(), "good.m4a")
	fine := append(append(box("ftyp", []byte("isom0000")), box("moov", []byte("MVHD"))...), box("mdat", bytes.Repeat([]byte{0x11}, 2000))...)
	if err := os.WriteFile(good, fine, 0o600); err != nil {
		t.Fatal(err)
	}
	if out := playCache.M4AFaststart(good); out != "" {
		t.Fatalf("已 faststart 的文件不该再产缓存：%q", out)
	}
}

func TestGatewayWriterUnwrap(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &gatewayLocationWriter{ResponseWriter: rec, prefix: "/app/music"}
	if got := w.Unwrap(); got != http.ResponseWriter(rec) {
		t.Fatalf("Unwrap 必须返回底层 writer：%T", got)
	}
	// 顺带确认 Unwrap 后写进 recorder 的内容能落到原 writer
	_, _ = w.Unwrap().Write([]byte("x"))
	if rec.Body.Len() != 1 {
		t.Fatalf("底层 writer 未被写入：%q", rec.Body.String())
	}
}

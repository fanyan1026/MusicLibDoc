package media

// media 包 74% 里剩下的缺口，一半是「导出包装层」（ThumbGC / CoverHash /
// PreviewJPEG / EstimateMP3Duration / TextFrame 这类只有一两行，
// 但真正被其它包调用的是它们），一半是 ID3 与 M4A 的解析细节：
// SYLT 歌词、Xing 帧数、顶层 box 扫描。这些错了不会崩，只会让时长算错、
// 歌词时间轴对不上、封面塞不进去。

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func mediaEnv(t *testing.T) {
	t.Helper()
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
}

// tinyPNG 生成一张真的能被解码的 PNG（伪造魔数过不了 image.Decode）。
func tinyPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 128, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("生成 PNG 失败：%v", err)
	}
	return buf.Bytes()
}

// ThumbGCBefore 只删 cutoff 之前的「缩略图命名」文件，内嵌封面落地文件不动；
// 版本标记写上之后，后续调用不再清理。
func TestThumbGCRemovesOnlyOldThumbs(t *testing.T) {
	mediaEnv(t)
	dir := filepath.Join(store.DataDir(), "covers")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	oldThumb := filepath.Join(dir, strings.Repeat("ab", 32)+".jpg")
	embedded := filepath.Join(dir, "embedded-album.jpg")
	for _, p := range []string{oldThumb, embedded} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-48 * time.Hour)
	for _, p := range []string{oldThumb, embedded} {
		if err := os.Chtimes(p, past, past); err != nil {
			t.Fatal(err)
		}
	}

	ThumbGCBefore(time.Now())

	if _, err := os.Stat(oldThumb); !os.IsNotExist(err) {
		t.Fatalf("旧缩略图应被清掉：%v", err)
	}
	if _, err := os.Stat(embedded); err != nil {
		t.Fatalf("内嵌封面落地文件不该被清：%v", err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, ".thumb-version")); err != nil ||
		strings.TrimSpace(string(b)) != CoverThumbVersion {
		t.Fatalf("应写出版本标记：%v %q", err, string(b))
	}

	// 标记已是最新版本：再调用时哪怕又出现旧文件也不删。
	late := filepath.Join(dir, strings.Repeat("cd", 32)+".jpg")
	if err := os.WriteFile(late, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(late, past, past); err != nil {
		t.Fatal(err)
	}
	ThumbGCBefore(time.Now())
	if _, err := os.Stat(late); err != nil {
		t.Fatalf("版本标记一致时不该再清理：%v", err)
	}
}

// CoverHash 是封面去重与命名的唯一依据，必须等价于 sha256 hex。
func TestCoverHashMatchesSHA256(t *testing.T) {
	data := []byte("封面字节")
	sum := sha256.Sum256(data)
	want := hex.EncodeToString(sum[:8])
	if got := CoverHash(data); got != want {
		t.Fatalf("CoverHash=%q，应为 sha256 前 8 字节的 hex（%q）", got, want)
	}
	if !IsCoverHash(CoverHash(data)) {
		t.Fatal("CoverHash 的输出必须能通过 IsCoverHash")
	}
	if CoverHash(nil) == "" {
		t.Fatal("空内容也要给出确定的哈希")
	}
}

// PreviewJPEG 对大图缩到 1000px 宽的 JPEG；解不出来的字节直接返回 nil。
func TestPreviewJPEGOnRealPNG(t *testing.T) {
	pngBytes := tinyPNG(t, 40, 40)
	out := PreviewJPEG(pngBytes)
	if len(out) == 0 {
		t.Fatal("合法 PNG 应能出预览 JPEG")
	}
	if !bytes.HasPrefix(out, []byte{0xFF, 0xD8}) {
		t.Fatalf("预览必须是 JPEG 魔数：% x", out[:minInt(8, len(out))])
	}
	if got := PreviewJPEG([]byte("不是图片")); got != nil {
		t.Fatalf("无法解码必须返回 nil，实际 %d 字节", len(got))
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// M4ATopLevelBoxes 读顶层 box：ftyp + moov 各一个，位置与长度要对上。
func TestM4ATopLevelBoxes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sample.m4a")
	var buf bytes.Buffer
	for _, box := range []struct {
		typ  string
		body uint32
	}{{"ftyp", 8}, {"moov", 30}, {"mdat", 4}} {
		_ = binary.Write(&buf, binary.BigEndian, box.body+8)
		buf.WriteString(box.typ)
		buf.Write(make([]byte, box.body))
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	refs := M4ATopLevelBoxes(f, int64(buf.Len()))
	if len(refs) != 3 {
		t.Fatalf("应读出 3 个 box，实际 %d：%+v", len(refs), refs)
	}
	if refs[0].Typ != "ftyp" || refs[1].Typ != "moov" || refs[2].Typ != "mdat" {
		t.Fatalf("box 类型顺序不对：%+v", refs)
	}
	if refs[0].Start != 0 || refs[0].Body != 8 || refs[0].End != 16 {
		t.Fatalf("ftyp 偏移不对：%+v", refs[0])
	}
}

// BuildM4ACoverItem 产出 covr atom；不是图片的字节必须放弃，不能塞进容器。
func TestBuildM4ACoverItem(t *testing.T) {
	pngBytes := tinyPNG(t, 8, 8)
	item := BuildM4ACoverItem(pngBytes)
	if len(item) == 0 {
		t.Fatal("合法图片应产出 covr atom")
	}
	if !bytes.Contains(item, []byte("covr")) {
		t.Fatalf("应包含 covr：% x", item[:minInt(64, len(item))])
	}
	if got := BuildM4ACoverItem([]byte("不是图片")); got != nil {
		t.Fatalf("无法识别的封面应返回 nil，实际 %d 字节", len(got))
	}
}

// DecodeSYLT：UTF-8 同步歌词还原成 LRC 行；缺终止符或长度不足时返回空。
func TestDecodeSYLTUTF8(t *testing.T) {
	build := func(enc byte) []byte {
		body := []byte{enc, 'e', 'n', 'g', 2, 1}
		body = append(body, 0) // 空 content descriptor，UTF-8 用单字节终止符
		for i, line := range []struct {
			text string
			ms   uint32
		}{{"第一行", 0}, {"第二行", 20000}} {
			body = append(body, []byte(line.text)...)
			body = append(body, 0)
			var ts [4]byte
			binary.BigEndian.PutUint32(ts[:], line.ms)
			body = append(body, ts[:]...)
			_ = i
		}
		return body
	}

	got := DecodeSYLT(build(3))
	if !strings.Contains(got, "第一行") || !strings.Contains(got, "第二行") {
		t.Fatalf("应还原两行歌词，实际 %q", got)
	}
	if !strings.Contains(got, "[00:00.00]") || !strings.Contains(got, "[00:20.00]") {
		t.Fatalf("时间轴格式应带毫秒：%q", got)
	}

	if DecodeSYLT([]byte{3, 1}) != "" {
		t.Fatal("长度不足应返回空")
	}
	if DecodeSYLT([]byte{3, 'e', 'n', 'g', 2, 1, 'a', 'b'}) != "" {
		t.Fatal("没有终止符应返回空")
	}
}

// SYLT 时间戳格式=1 是 MPEG 帧号，不能直接当毫秒；格式=2 才是毫秒。
func TestDecodeSYLTMPEGFrameTimestamps(t *testing.T) {
	build := func(format byte, stamp uint32) []byte {
		body := []byte{3, 'e', 'n', 'g', format, 1, 0}
		body = append(body, []byte("line")...)
		body = append(body, 0)
		var ts [4]byte
		binary.BigEndian.PutUint32(ts[:], stamp)
		return append(body, ts[:]...)
	}
	// 1000 帧 × 1152 / 44100 ≈ 26.122 秒；若误当毫秒只有 1 秒。
	got := DecodeSYLT(build(1, 1000))
	if !strings.Contains(got, "[00:26.12]line") {
		t.Fatalf("MPEG 帧号换算错误：%q", got)
	}
	if got := DecodeSYLT(build(2, 1000)); !strings.Contains(got, "[00:01.00]line") {
		t.Fatalf("毫秒模式被误换算：%q", got)
	}
}

// id3TerminatedText：单字节与双字节终止符都要落在编码单元边界上。
func TestID3TerminatedText(t *testing.T) {
	if got, next, ok := id3TerminatedText([]byte{'a', 0, 'b'}, 0, 1); !ok || string(got) != "a" || next != 2 {
		t.Fatalf("单字节终止符：%q %d %v", got, next, ok)
	}
	if got, next, ok := id3TerminatedText([]byte{'a', 'b', 0, 0, 'c'}, 0, 2); !ok || string(got) != "ab" || next != 4 {
		t.Fatalf("双字节终止符：%q %d %v", got, next, ok)
	}
	// 双零被字符内零字节错开（A,0 | B,0）：不是终止符。
	if _, _, ok := id3TerminatedText([]byte{'A', 0, 'B', 0}, 0, 2); ok {
		t.Fatal("非边界的双零不该当终止符")
	}
	if _, _, ok := id3TerminatedText([]byte{'a'}, 5, 1); ok {
		t.Fatal("越界 start 应返回 false")
	}
}

// EstimateMP3Duration：有 Xing 帧数按声明值算，没有就按真实音频字节数估。
func TestEstimateMP3Duration(t *testing.T) {
	// MPEG1 Layer III、128kbps、44.1kHz、立体声；side info 32 字节，
	// Xing 头落在 4+32=36 处。
	head := make([]byte, 36+12)
	head[0], head[1], head[2], head[3] = 0xFF, 0xFB, 0x90, 0x00
	copy(head[36:], []byte("Xing"))
	binary.BigEndian.PutUint32(head[40:], 1)    // flags: 有帧数
	binary.BigEndian.PutUint32(head[44:], 1000) // 帧数
	want := 1000.0 * 1152.0 / 44100.0

	if got := EstimateMP3Duration(head, 0); got < want-0.01 || got > want+0.01 {
		t.Fatalf("Xing 帧数时长应为 %.3f，实际 %.3f", want, got)
	}

	noXing := []byte{0xFF, 0xFB, 0x90, 0x00, 0, 0, 0, 0}
	if got := EstimateMP3Duration(noXing, 128000); got != 8.0 {
		t.Fatalf("128kbps × 128000 字节应 8 秒，实际 %.3f", got)
	}
	if got := EstimateMP3Duration([]byte{0, 1, 2, 3}, 100); got != 0 {
		t.Fatalf("没有合法帧头应返回 0，实际 %.3f", got)
	}
}

// TextFrame / TXXXFrame / APICFrameVersion 是其它包拼标签时的出口。
func TestID3FrameBuilders(t *testing.T) {
	title := TextFrameVersion(3, "TIT2", "晴天")
	if !bytes.HasPrefix(title, []byte("TIT2")) {
		t.Fatalf("文本帧应以 frame id 开头：% x", title[:minInt(8, len(title))])
	}
	txxx := TXXXFrame("MusicBrainz Album Id", "abc")
	if !bytes.HasPrefix(txxx, []byte("TXXX")) {
		t.Fatalf("TXXX 帧应以 TXXX 开头：% x", txxx[:minInt(8, len(txxx))])
	}
	apic := APICFrameVersion(3, tinyPNG(t, 4, 4))
	if len(apic) == 0 || !bytes.HasPrefix(apic, []byte("APIC")) {
		t.Fatalf("APIC 帧应带图片：% x", apic[:minInt(8, len(apic))])
	}
}

// usltFrameVersion 写出的 USLT 帧要能被自家解析器读回（歌词写入的主路径）。
func TestUsltFrameRoundTrips(t *testing.T) {
	for _, ver := range []byte{3, 4} {
		frame := usltFrameVersion(ver, "第一行词\n第二行词")
		if !bytes.HasPrefix(frame, []byte("USLT")) {
			t.Fatalf("v2.%d 帧应以 USLT 开头：% x", ver, frame[:minInt(8, len(frame))])
		}
		// 拆出来的帧体交给解码器，歌词文本必须回来。
		frames := SplitFrames(frame, ver)
		if len(frames) == 0 {
			t.Fatalf("v2.%d 拆帧失败", ver)
		}
		body := frames[0].Body
		if !bytes.Contains(body, []byte("eng")) {
			t.Fatalf("v2.%d 帧体应带语言码 eng：% x", ver, body)
		}
		if ver == 4 {
			// v2.4 用 UTF-8，歌词原文可直接比对。
			if !bytes.Contains(body, []byte("第一行词")) {
				t.Fatalf("v2.4 帧体应包含歌词原文：% x", body)
			}
		} else {
			// v2.3 是 UTF-16LE：只校验首个汉字的码点字节（第 = U+7B2C）。
			if !bytes.Contains(body, []byte{0x2c, 0x7b}) {
				t.Fatalf("v2.3 帧体应是 UTF-16LE 歌词：% x", body)
			}
		}
	}
}

// apicReplaceable：只有「front cover / other」可被新封面替换，
// 封底、内页、艺人照必须原样保留（否则用户手选的封底会被刮削顶掉）。
func TestAPICReplaceable(t *testing.T) {
	build := func(pictureType byte) []byte {
		body := []byte{3, 'i', 'm', 'a', 'g', 'e', '/', 'j', 'p', 'e', 'g', 0, pictureType, 0}
		return append(body, 0xFF, 0xD8)
	}
	cases := []struct {
		pt   byte
		want bool
	}{
		{3, true},  // 正面封面
		{0, true},  // 未指定
		{4, false}, // 封底
		{5, false}, // 内页
		{8, false}, // 艺人照
	}
	for _, c := range cases {
		if got := apicReplaceable(build(c.pt)); got != c.want {
			t.Errorf("pictureType=%d 应 %v，实际 %v", c.pt, c.want, got)
		}
	}
	// 体太短或结构不全：按可替换处理（让新封面覆盖掉坏帧）。
	if !apicReplaceable([]byte{3}) {
		t.Fatal("过短的 APIC 体应判可替换")
	}
	if !apicReplaceable([]byte{3, 'a'}) {
		t.Fatal("缺终止符的 APIC 体应判可替换")
	}
}

var _ = fmt.Sprintf

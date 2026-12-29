package jobs

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
)

// integrityConfigFromOrg 解析 organize 配置段里的完整性校验开关，仅测试夹具使用。
func integrityConfigFromOrg(org map[string]any) intake.IntegrityConfig {
	cfg := intake.IntegrityConfig{FFmpegPath: core.Str(org["ffmpeg_path"])}
	if v, ok := org["verify_integrity"].(bool); ok {
		cfg.Verify = &v
	}
	return cfg
}

func syncsafe(n int) []byte {
	return []byte{byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}
}

func mkTLENMP3(t *testing.T, tlen string, withXing bool) string {
	t.Helper()
	body := make([]byte, 10+1+len(tlen))
	copy(body, "TLEN")
	binary.BigEndian.PutUint32(body[4:], uint32(1+len(tlen)))
	body[9] = 0
	copy(body[10:], "\x00"+tlen)
	tag := []byte{'I', 'D', '3', 3, 0, 0}
	tag = append(tag, syncsafe(len(body))...)
	tag = append(tag, body...)

	audio := make([]byte, 400000)
	copy(audio, []byte{0xFF, 0xFB, 0x90, 0x64}) // MPEG1 Layer III / 128kbps / 44.1kHz
	if withXing {
		const xing = 4 + 32
		copy(audio[xing:], []byte("Xing"))
		binary.BigEndian.PutUint32(audio[xing+4:], 1)    // flags: 有帧数字段
		binary.BigEndian.PutUint32(audio[xing+8:], 1000) // 1000 帧
	}
	path := filepath.Join(t.TempDir(), "tlen.mp3")
	if err := os.WriteFile(path, append(tag, audio...), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// 标准 ID3 TLEN 必须能作为 MP3 的声明时长；Xing 存在时 Xing 优先。
func TestDeclaredDurationMP3TLEN(t *testing.T) {
	p := mkTLENMP3(t, "20036", false)
	exp := declaredDuration(p)
	if !exp.Known || exp.Seconds < 20.035 || exp.Seconds > 20.037 {
		t.Fatalf("标准 TLEN 应得到 20.036 秒，实际 %+v", exp)
	}

	p = mkTLENMP3(t, "20036", true)
	exp = declaredDuration(p)
	want := float64(1000) * 1152 / 44100
	if !exp.Known || exp.Seconds < want-0.1 || exp.Seconds > want+0.1 {
		t.Fatalf("Xing 应优先于 TLEN，期望约 %.3f 秒，实际 %+v", want, exp)
	}
}

func TestCheckIntegrityForIngestMissingFFmpegWarns(t *testing.T) {
	org := map[string]any{
		"verify_integrity": true,
		"ffmpeg_path":      filepath.Join(t.TempDir(), "no-such-ffmpeg"),
	}
	ok, issue, warning := CheckIntegrityForIngestDetail(integrityConfigFromOrg(org), "missing.flac")
	if !ok || issue.Text != "" {
		t.Fatalf("手动入库缺 ffmpeg 时应降级放行，实际 ok=%v issue=%+v", ok, issue)
	}
	if warning == nil || !strings.Contains(warning.Text, "无法判定文件是否完整") {
		t.Fatalf("降级时必须给出明确警告，实际 %+v", warning)
	}
	// 自动入库走严格版：自己解析 ffmpeg，解析失败就不放行。
	if _, err := resolveFFmpeg(core.Str(org["ffmpeg_path"])); err == nil {
		t.Fatal("缺 ffmpeg 时 resolveFFmpeg 必须报错，自动入库据此拒绝")
	}
}

func TestPruneIntegrityFailures(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "gone.mp3")
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(p)
	autoIngestIntegrityFailures.Store(p, integrityMemo{Sig: integritySigOf(st.Size(), st.ModTime().Unix()), Status: integrityBad})
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	pruneIntegrityFailures()
	if _, ok := autoIngestIntegrityFailures.Load(p); ok {
		t.Fatal("文件已删除后失败缓存应被清掉")
	}
}

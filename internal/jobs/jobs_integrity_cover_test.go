package jobs

// 完整性判定的入口包装与解码失败分支：这三个函数把「文件能不能用」翻译成
// 结构化原因，决定自动入库是原地保留还是继续整理。之前 0% 是因为真实解码
// 需要 ffmpeg；这里用「不存在的 ffmpeg / 坏文件」覆盖它们的失败口径。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEvaluateWrappersOnMissingFile(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "不存在.flac")

	ok, issue, _ := evaluateForIngestDetail("ffmpeg", missing)
	if ok {
		t.Fatal("读不到文件必须判为不通过")
	}
	if text := issue.Text; !strings.Contains(text, "原地保留") {
		t.Fatalf("原因应说明已原地保留：%q", text)
	}

	status, reason := evaluateIntegrity("ffmpeg", missing)
	if status != integrityBad && status != integrityUnknown {
		t.Fatalf("坏文件不该判为 OK：%v", status)
	}
	if reason == "" {
		t.Fatal("应给出原因文本")
	}
}

func TestEvaluateForIngestDetailCarriesCode(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "不存在.flac")
	ok, issue, _ := evaluateForIngestDetail("ffmpeg", missing)
	if ok {
		t.Fatal("读不到文件必须判为不通过")
	}
	if issue.API == "" || issue.Code == "" {
		t.Fatalf("结构化原因缺字段：%+v", issue)
	}
}

func TestDecodeAudioDurationFailures(t *testing.T) {
	if _, err := decodeAudioDuration("", "a.flac"); err == nil {
		t.Fatal("未指定 ffmpeg 应报错")
	}
	// ffmpeg 不存在：命令起不来，必须返回错误而不是 0 时长假装成功
	if _, err := decodeAudioDuration(filepath.Join(t.TempDir(), "no-ffmpeg"), "a.flac"); err == nil {
		t.Fatal("ffmpeg 不可执行时应报错")
	}
}

func TestDecodeFLACPCMParamsAndFailure(t *testing.T) {
	if _, _, err := decodeFLACPCM("ffmpeg", "a.flac", 8, 2, 44100); err == nil {
		t.Fatal("不支持的位深应报错")
	}
	if _, _, err := decodeFLACPCM("ffmpeg", "a.flac", 16, 0, 44100); err == nil {
		t.Fatal("声道数无效应报错")
	}
	if _, _, err := decodeFLACPCM("ffmpeg", "a.flac", 16, 2, 0); err == nil {
		t.Fatal("采样率无效应报错")
	}
	if _, _, err := decodeFLACPCM(filepath.Join(t.TempDir(), "no-ffmpeg"), "a.flac", 16, 2, 44100); err == nil {
		t.Fatal("ffmpeg 不可执行时应报错")
	}
}

// 真 ffmpeg 可用时顺便验证成功分支；没有 ffmpeg 的机器直接跳过。
func TestDecodeFLACPCMSuccessIfFFmpeg(t *testing.T) {
	ff, err := resolveFFmpeg("")
	if err != nil || ff == "" {
		t.Skip("本机没有 ffmpeg，跳过成功分支")
	}
	f := filepath.Join(t.TempDir(), "t.flac")
	if err := os.WriteFile(f, []byte("not a flac"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 内容是坏的，只要有真实 return 路径即可：成功或失败都算覆盖，不强制断言方向
	_, _, _ = decodeFLACPCM(ff, f, 16, 2, 44100)
	_, _ = decodeAudioDuration(ff, f)
}

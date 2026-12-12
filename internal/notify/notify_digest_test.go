package notify

import (
	"strings"
	"testing"
)

func TestIngestBody(t *testing.T) {
	body := IngestBody(12, 0, "")
	for _, want := range []string{"自动入库", "范围：待整理目录", "已入库：12 首"} {
		if !strings.Contains(body, want) {
			t.Fatalf("正文缺少 %q：\n%s", want, body)
		}
	}
	if strings.Contains(body, "失败") {
		t.Fatalf("没有失败时不应出现失败行：\n%s", body)
	}

	body = IngestBody(3, 2, "a.flac：文件不完整")
	for _, want := range []string{"已入库：3 首", "失败：2 首", "首个失败原因：a.flac：文件不完整"} {
		if !strings.Contains(body, want) {
			t.Fatalf("正文缺少 %q：\n%s", want, body)
		}
	}
}

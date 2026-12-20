package notify

// 企业微信 text 的 content 上限是 2048 字节（r22 修复轮）。原先按 3500 个字符
// 截断，中文摘要实际 6000+ 字节，平台拒收后用户只会觉得“通知没发出来”。

import (
	"strings"
	"testing"
)

func TestTruncateUTF8Bytes(t *testing.T) {
	short := "短内容"
	if got := truncateUTF8Bytes(short, 10); got != short {
		t.Fatalf("未超限不应改动：%q", got)
	}
	long := strings.Repeat("中文摘要", 600) // 2400 个汉字 = 7200 字节
	got := truncateUTF8Bytes(long, wecomTextMaxBytes)
	if len(got) > wecomTextMaxBytes+len("…") {
		t.Fatalf("截断后 %d 字节，仍超 2048", len(got))
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatal("超限截断应补省略号")
	}
	if strings.ContainsRune(got, '\uFFFD') {
		t.Fatal("截断切在 rune 中间")
	}
	if !strings.HasPrefix(long, strings.TrimSuffix(got, "…")) {
		t.Fatal("截断结果必须是原文前缀")
	}
}

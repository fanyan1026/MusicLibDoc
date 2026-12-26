package media

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// ID3v2 文本编码 0 名义上是 ISO-8859-1，但实际文件混用 GB18030/UTF-8；
// 解码应按内容判断，不能把西欧重音字符固定按 GB18030 解成乱码。
func TestDecodeID3EncodingZeroHeuristic(t *testing.T) {
	if got := DecodePayload(0, []byte{0xDC, 'b', 'e', 'r'}); got != "Über" {
		t.Fatalf("Latin-1 应正确解码：%q", got)
	}
	gb, ok := core.EncodeWith([]byte("中文标题"), "gb18030")
	if !ok {
		t.Fatal("构造 GB18030 测试字节失败")
	}
	if got := DecodePayload(0, gb); got != "中文标题" {
		t.Fatalf("GB18030 中文应正确解码：%q", got)
	}
	if got := DecodePayload(0, []byte("Björk 日本語")); got != "Björk 日本語" {
		t.Fatalf("合法 UTF-8 标签应优先按 UTF-8 解码：%q", got)
	}
}

package media

import "testing"

func TestEncodeDecodeID3Text(t *testing.T) {
	for _, ver := range []byte{3, 4} {
		enc, body := EncodeID3Text(ver, "晴天")
		got := DecodeTextFrame(append([]byte{enc}, body...))
		if got != "晴天" {
			t.Fatalf("v%d 往返=%q", ver, got)
		}
	}
}

func TestDecodeUSLTSkipsDescriptor(t *testing.T) {
	body := append([]byte{3, 'e', 'n', 'g', 0}, []byte("第一句\n第二句")...)
	if got := DecodeUSLT(body); got != "第一句\n第二句" {
		t.Fatalf("USLT=%q", got)
	}
}

func TestDecodeTextFrameEmpty(t *testing.T) {
	if DecodeTextFrame(nil) != "" {
		t.Fatal("空帧应返回空串")
	}
}

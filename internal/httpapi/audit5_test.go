package httpapi

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/trimapi"
)

// checkUserACL 返回多条/乱序结果时，必须按 path 匹配到请求路径（审计第五份 minor 3）。
func TestACLForRequestPath(t *testing.T) {
	acls := []trimapi.ACL{
		{Path: "/music/b.flac", Readable: true},
		{Path: "/music/a.flac", Readable: false},
	}
	if e, ok := aclForRequestPath("/music/a.flac", acls); !ok || e.Readable {
		t.Fatalf("应按 path 匹配 a.flac 且得到不可读: %+v ok=%v", e, ok)
	}
	if e, ok := aclForRequestPath("/music/b.flac", acls); !ok || !e.Readable {
		t.Fatalf("应按 path 匹配 b.flac 且得到可读: %+v ok=%v", e, ok)
	}
	if _, ok := aclForRequestPath("/music/c.flac", acls); ok {
		t.Fatal("没有对应条目时必须拒绝，不能拿第一条顶替")
	}
	// 老网关不回 path：单条结果可以直接采用
	if e, ok := aclForRequestPath("/music/a.flac", []trimapi.ACL{{Readable: true}}); !ok || !e.Readable {
		t.Fatalf("单条无 path 结果应直接采用: %+v ok=%v", e, ok)
	}
	if _, ok := aclForRequestPath("/music/a.flac", []trimapi.ACL{{Readable: true}, {Readable: false}}); ok {
		t.Fatal("多条且都没有 path 时无法对应，必须拒绝")
	}
}

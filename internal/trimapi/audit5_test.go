package trimapi

import "testing"

// 所有调用共用一个 client，否则每次 ACL 校验都新建 Transport 泄漏 unix socket。
func TestClientIsSingleton(t *testing.T) {
	c1, c2 := client(), client()
	if c1 != c2 {
		t.Fatal("client() 应返回同一个实例")
	}
	if client().Transport == nil || client().Timeout <= 0 {
		t.Fatal("client 必须带 transport 与超时")
	}
}

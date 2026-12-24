package provider

import (
	"errors"
	"net/http"
	"net/url"
	"testing"
)

// 封面下载是否替换 DialContext 必须按「实际请求是否走代理」判断：
// 配置没填代理、但环境变量 HTTP_PROXY/HTTPS_PROXY 生效时也算走代理。
func TestTransportUsesProxy(t *testing.T) {
	req, err := http.NewRequest("GET", "https://example.com/a.jpg", nil)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := url.Parse("http://127.0.0.1:7890")

	envProxy := &http.Transport{Proxy: func(*http.Request) (*url.URL, error) { return p, nil }}
	if !transportUsesProxy(envProxy, req) {
		t.Fatal("Proxy 返回代理地址（环境变量代理场景）时应判定走代理")
	}
	direct := &http.Transport{Proxy: func(*http.Request) (*url.URL, error) { return nil, nil }}
	if transportUsesProxy(direct, req) {
		t.Fatal("Proxy 返回 nil 时应判定直连")
	}
	if transportUsesProxy(&http.Transport{}, req) {
		t.Fatal("未设置 Proxy 时应判定直连")
	}
	if transportUsesProxy(nil, req) {
		t.Fatal("nil Transport 应按直连处理")
	}
	broken := &http.Transport{Proxy: func(*http.Request) (*url.URL, error) { return nil, errors.New("bad proxy") }}
	if transportUsesProxy(broken, req) {
		t.Fatal("Proxy 出错时标准库会直连，这里不能当成走代理")
	}
	if !transportUsesProxy(ProviderTransport(false, p), req) {
		t.Fatal("配置了 net.proxy 的 Transport 应判定走代理")
	}
}

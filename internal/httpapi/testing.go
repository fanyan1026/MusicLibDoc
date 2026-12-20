package httpapi

import (
	"net/http"
)

// 本文件只放「跨包测试需要、但生产路径不调用」的入口。
//
// 为什么不放 export_test.go：cmd/musiclibdoc 的集成测试在别的包，_test.go 里的
// 符号对外不可见。这里的函数没有任何生产调用点，链接器会把它们丢掉，不进二进制。
// 同包测试专用的入口仍然放 export_test.go，不要往这里加。
// 生产代码真的需要的入口在定义处直接导出（例如字段校验用 CredentialLengthErrorC），
// 不要在这里做转发壳。

// GatewayUser 返回网关注入的请求用户 ID，供网关鉴权测试断言身份解析结果。
func GatewayUser(r *http.Request) string {
	id, _ := gatewayIdentity(r)
	return id.UserID
}

package provider

import (
	"context"
	"net"
	"net/http"
	"regexp"
	"strconv"
)

// 本文件只放「跨包测试需要、但生产路径不调用」的入口。
//
// 为什么不放 export_test.go：cmd/musiclibdoc 的集成测试在别的包，_test.go 里的
// 符号对外不可见。这里的函数没有任何生产调用点，链接器会把它们丢掉，不进二进制。
// 同包测试专用的入口仍然放 export_test.go，不要往这里加。
// 生产代码真的需要的变量/常量在定义处直接导出（见 provider_qq.go 的
// QQMusicu 等入口与 provider_infra.go 的 ClientCacheMax），不要在这里做别名拷贝。

// SetQQEntrypointsForTest 把 QQ 三个入口指到本地测试服务器，返回还原函数。
// 空串表示该项不改。跨包测试必须走这里：直接改单个导出变量会漏掉同组的另两项，
// 导致解析路径还打线上接口。
func SetQQEntrypointsForTest(musicu, singleSong, smartbox string) func() {
	oldMusicu, oldSingle, oldSmartbox := QQMusicu, QQSingleSong, QQSmartbox
	if musicu != "" {
		QQMusicu = musicu
	}
	if singleSong != "" {
		QQSingleSong = singleSong
	}
	if smartbox != "" {
		QQSmartbox = smartbox
	}
	return func() { QQMusicu, QQSingleSong, QQSmartbox = oldMusicu, oldSingle, oldSmartbox }
}

// 以下辅助函数仅用于回归测试，避免测试直接触碰包内缓存变量。
func ResetClientCache() {
	clientMu.Lock()
	defer clientMu.Unlock()
	for _, c := range clientCache {
		c.CloseIdleConnections()
	}
	clientCache = map[string]*http.Client{}
	clientOrder = nil
}

func ClientCacheLen() int {
	clientMu.Lock()
	defer clientMu.Unlock()
	return len(clientCache)
}

func ClientCacheGet(key string) *http.Client {
	clientMu.Lock()
	defer clientMu.Unlock()
	return clientCache[key]
}

func DialIPv4Ref() func(context.Context, string, string) (net.Conn, error) { return dialIPv4 }

// QqMusicKeyCreatedAt 从 Cookie 里读 QQ 音乐登录密钥的创建时间（秒）。
// 只服务 Cookie 健康度回归测试，生产路径不做这层解析。
func QqMusicKeyCreatedAt(ck string) int64 {
	m := regexp.MustCompile(`(?:^|;\s*)psrf_musickey_createtime=(\d+)`).FindStringSubmatch(ck)
	if len(m) < 2 {
		return 0
	}
	v, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0
	}
	return v
}

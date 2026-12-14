package provider

import (
	"context"
	"net"
	"net/http"
)

// 手工维护：本文件只保留必须导出的别名与真实现，勿由迁移脚本覆盖。
// 常量经导出别名暴露包内小写常量；下列函数均为真实现而非薄包装。

// 这些入口是变量（不是常量）：单测会把它们指到本地测试服务器。
// 导出别名按值拷贝，保持既有调用方读到的默认地址不变。
var (
	QQMusicu     = qqMusicu
	QQSingleSong = qqSingleSong
	QQSmartbox   = qqSmartbox
)

const ClientCacheMax = providerClientCacheMax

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

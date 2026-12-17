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

// SetQQEntrypointsForTest 把 QQ 三个入口指到本地测试服务器，返回还原函数。
// 包内 QqSmartboxItems 读的是小写变量 qqSmartbox，而导出别名 QQSmartbox 只是
// 值拷贝：外部包（如 albummeta）只改别名时，smartbox 仍然会打线上接口。
// 因此跨包注入必须走这里，空串表示该项不改。
func SetQQEntrypointsForTest(musicu, singleSong, smartbox string) func() {
	oldMusicu, oldSingle, oldSmartbox := qqMusicu, qqSingleSong, qqSmartbox
	if musicu != "" {
		qqMusicu = musicu
	}
	if singleSong != "" {
		qqSingleSong = singleSong
	}
	if smartbox != "" {
		qqSmartbox = smartbox
	}
	return func() { qqMusicu, qqSingleSong, qqSmartbox = oldMusicu, oldSingle, oldSmartbox }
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

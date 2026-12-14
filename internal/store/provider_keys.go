package store

// 平台清单（配置键）由 bootstrap 从 provider 注册表注入。
//
// 为什么是注入而不是 import：provider 依赖 store 的日志（store.Logf），store 再
// import provider 就成环。所以依赖方向定为 store ← 注入 ← cmd，注册表仍然是唯一
// 事实来源；未注入时（库单测、老配置迁移）退到下面这份与当前三个平台一致的兜底值。
//
// 有了它，「providers / cookies 的默认键」「设置页的 Cookie 白名单」「预览缓存键」
// 都不必再写死平台名：新增平台只改注册表，配置层自动跟上。

import (
	"strings"
	"sync"
)

var (
	providerKeysMu sync.RWMutex
	// 兜底值与 provider 注册表当前一致（lrclib / netease / qq）。
	providerKeys = []string{"lrclib", "netease", "qq"}
	cookieKeys   = []string{"netease", "qq"}
)

// SetProviderKeys 由 bootstrap 调用：all 是全部平台配置键（含不需要 Cookie 的），
// withCookie 是其中需要 Cookie 的那些。空串会被丢弃，空切片视为「不注入」，
// 保持兜底值，避免测试里漏调导致配置凭空少键。
func SetProviderKeys(all, withCookie []string) {
	clean := func(in []string) []string {
		var out []string
		for _, k := range in {
			if k = strings.TrimSpace(k); k != "" {
				out = append(out, k)
			}
		}
		return out
	}
	a := clean(all)
	c := clean(withCookie)
	if len(a) == 0 {
		return
	}
	providerKeysMu.Lock()
	providerKeys = a
	cookieKeys = c
	providerKeysMu.Unlock()
}

// ProviderKeys 返回全部平台配置键的副本（顺序即检索顺序）。
func ProviderKeys() []string {
	providerKeysMu.RLock()
	defer providerKeysMu.RUnlock()
	out := make([]string, len(providerKeys))
	copy(out, providerKeys)
	return out
}

// CookieKeys 返回需要 Cookie 的平台配置键的副本。
func CookieKeys() []string {
	providerKeysMu.RLock()
	defer providerKeysMu.RUnlock()
	out := make([]string, len(cookieKeys))
	copy(out, cookieKeys)
	return out
}

// hasProviderKey / hasCookieKey 用于配置补丁校验（只接受注册表里存在的键）。
func hasProviderKey(k string) bool {
	for _, x := range ProviderKeys() {
		if x == k {
			return true
		}
	}
	return false
}

func hasCookieKey(k string) bool {
	for _, x := range CookieKeys() {
		if x == k {
			return true
		}
	}
	return false
}

// defaultProviders 生成「全部平台默认开启」的 providers 配置。
func defaultProviders() Obj {
	p := Obj{}
	for _, k := range ProviderKeys() {
		p[k] = true
	}
	return p
}

// defaultCookies 生成「全部需要 Cookie 的平台默认为空」的 cookies 配置。
func defaultCookies() Obj {
	c := Obj{}
	for _, k := range CookieKeys() {
		c[k] = ""
	}
	return c
}

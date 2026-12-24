package store

// 平台清单（配置键）由 bootstrap 从 provider 注册表注入。
//
// 为什么是注入而不是 import：provider 依赖 store 的日志（store.Logf），store 再
// import provider 就成环。所以依赖方向定为 store ← 注入 ← cmd，注册表仍然是唯一
// 事实来源；未注入时（库单测、老配置迁移）退到下面这份基础三平台兜底值，
// 生产启动由 bootstrap 注入完整注册表。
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
	// 与 provider.Source.OptIn 对应：老配置缺失这些键时必须补成 false，
	// 不能按 defaultProviders 的 true 静默开启。
	optInKeys = []string{"kuwo", "kugou"}
)

// SetProviderKeys 由 bootstrap 调用：all 是全部平台配置键（含不需要 Cookie 的），
// withCookie 是其中需要 Cookie 的那些，optIn 是缺键即关的新平台键。空串会被
// 丢弃，空切片视为「不注入」，保持兜底值，避免测试里漏调导致配置凭空少键。
func SetProviderKeys(all, withCookie []string, optIn ...string) {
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
	o := clean(optIn)
	if len(a) == 0 {
		return
	}
	providerKeysMu.Lock()
	providerKeys = a
	// 空 withCookie 视为“未注入”，保留现有 Cookie 平台列表（与注释一致），
	// 不能把 Cookie 白名单/设置页直接清空。
	if len(c) > 0 {
		cookieKeys = c
	}
	if len(o) > 0 {
		optInKeys = o
	} else {
		optInKeys = []string{"kuwo", "kugou"}
	}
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

// ProviderOptInKeys 返回注册表里「缺键即关」且确实存在的平台键。
func ProviderOptInKeys() []string {
	providerKeysMu.RLock()
	defer providerKeysMu.RUnlock()
	inAll := make(map[string]bool, len(providerKeys))
	for _, k := range providerKeys {
		inAll[k] = true
	}
	var out []string
	for _, k := range optInKeys {
		if inAll[k] {
			out = append(out, k)
		}
	}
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

// hasCookieKey 用于配置补丁校验（只接受注册表里存在的键）。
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

// injectOptInDefaults 给老配置迁移缺键即关平台的默认值：磁盘上没有该键时
// 补 false，不能让它被 MergeObj 合并成 defaultConfig 的 true；已经显式写过
// true/false 的配置保持不变。完全没有 providers 对象的老配置同样补一份。
func injectOptInDefaults(stored Obj) {
	keys := ProviderOptInKeys()
	if len(keys) == 0 {
		return
	}
	if raw, exists := stored["providers"]; exists && raw != nil {
		if p, ok := raw.(Obj); ok {
			for _, k := range keys {
				if _, exists := p[k]; !exists {
					p[k] = false
				}
			}
		}
		return
	}
	p := Obj{}
	for _, k := range keys {
		p[k] = false
	}
	stored["providers"] = p
}

// defaultCookies 生成「全部需要 Cookie 的平台默认为空」的 cookies 配置。
func defaultCookies() Obj {
	c := Obj{}
	for _, k := range CookieKeys() {
		c[k] = ""
	}
	return c
}

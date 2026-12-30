package store

// 平台清单（配置键）来自静态目录 internal/providerkeys；provider 与 store 共用
// 同一份数据，避免 store 反向 import provider（provider 依赖 store 的日志）成环。
//
// 「providers / cookies 的默认键」「设置页的 Cookie 白名单」「预览缓存键」
// 都不必再写死平台名：新增平台时同步注册表与目录即可，配置层自动跟上。

import "github.com/fanyan1026/MusicLibDoc/internal/providerkeys"

// ProviderKeys 返回全部平台配置键的副本（顺序即检索顺序）。
func ProviderKeys() []string { return providerkeys.Names() }

// ProviderOptInKeys 返回注册表里「缺键即关」的平台键。
func ProviderOptInKeys() []string { return providerkeys.OptInKeys() }

// CookieKeys 返回需要 Cookie 的平台配置键的副本。
func CookieKeys() []string { return providerkeys.CookieKeys() }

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

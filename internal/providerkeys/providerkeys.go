// Package providerkeys 保存在线平台配置键的静态目录（顺序即检索顺序）。
//
// 它不依赖 provider/store，避免二者互相 import 成环：
//   - store 从这里生成 providers/cookies 默认值与配置补丁白名单；
//   - provider 的 Names/CookieKeys/OptInKeys 与此保持一致，并由 provider 包测试钉住。
//
// 这样配置层不再需要 bootstrap 在运行时向 store 注入平台清单，也没有可变的全局状态。
package providerkeys

// Platform 是一个平台的配置键元数据。
type Platform struct {
	Name      string // 配置键，也是检索顺序
	CookieKey string // cookies 下的键；空表示不需要 Cookie
	OptIn     bool   // 缺键即关的新平台
}

var platforms = []Platform{
	{Name: "netease", CookieKey: "netease"},
	{Name: "qq", CookieKey: "qq"},
	{Name: "kuwo", OptIn: true},
	{Name: "kugou", OptIn: true},
	{Name: "lrclib"},
}

// Names 返回全部平台配置键的副本（顺序即检索顺序）。
func Names() []string {
	out := make([]string, 0, len(platforms))
	for _, p := range platforms {
		out = append(out, p.Name)
	}
	return out
}

// CookieKeys 返回需要 Cookie 的平台配置键副本。
func CookieKeys() []string {
	var out []string
	for _, p := range platforms {
		if p.CookieKey != "" {
			out = append(out, p.CookieKey)
		}
	}
	return out
}

// OptInKeys 返回「缺键即关」平台的配置键副本。
func OptInKeys() []string {
	var out []string
	for _, p := range platforms {
		if p.OptIn {
			out = append(out, p.Name)
		}
	}
	return out
}

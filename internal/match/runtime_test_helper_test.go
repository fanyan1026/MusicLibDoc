package match

import (
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// testRuntime 从测试用的原始配置 map 构造 provider 运行时。
// store.ConfigFromObj 会补齐默认值，覆盖旧测试直接传空 map / nil 的语义。
func testRuntime(cfg map[string]any) *provider.Runtime {
	return provider.NewRuntime(store.ConfigFromObj(cfg))
}

package albummeta

import (
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// testRuntime 从测试用原始配置 map 构造 provider 运行时；store 负责补齐默认值。
func testRuntime(cfg map[string]any) *provider.Runtime {
	return provider.NewRuntime(store.ConfigFromObj(cfg))
}

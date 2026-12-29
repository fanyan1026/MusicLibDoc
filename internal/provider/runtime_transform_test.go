package provider

import "github.com/fanyan1026/MusicLibDoc/internal/store"

// runtimeFromObj 仅供测试把旧式配置 map 转成类型化运行时；生产代码不允许走 map 配置入口。
func runtimeFromObj(o map[string]any) *Runtime {
	return NewRuntime(store.ConfigFromObj(o))
}

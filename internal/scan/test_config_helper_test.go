package scan

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// testScanConfig 把测试里的旧式配置 map 经生产类型化边界转换成 scan.Config，
// 只用于单测构造输入，生产代码不保留 map 兼容入口。
func testScanConfig(m map[string]any) Config {
	c := ConfigFromSnapshot(store.ConfigFromObj(m))
	if v, ok := m["bi"]; ok {
		c.BiMode = core.Str(v)
	}
	return c
}

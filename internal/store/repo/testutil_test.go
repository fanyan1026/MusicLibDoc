package repo

import (
	"os"
	"testing"
)

// dbFile 是仓储子包单测使用的曲库 JSON 路径；生产路径通过 Hooks.LibraryPath
// 由 store 注入，测试里把钩子指向这个可覆盖的变量，保持原有用例写法。
var dbFile string

func TestMain(m *testing.M) {
	Configure(Hooks{LibraryPath: func() string { return dbFile }})
	os.Exit(m.Run())
}

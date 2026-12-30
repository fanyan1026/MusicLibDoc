package main

import (
	"os"
	"testing"
)

// TestMain 显式完成生产入口在 main() 里做的钩子装配，测试不再依赖 init() 的隐式副作用。
func TestMain(m *testing.M) {
	wireBootstrapHooks()
	os.Exit(m.Run())
}

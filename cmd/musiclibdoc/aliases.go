package main

// main 包内部用的短名：只放生产代码真要用的，测试专用别名在 aliases_test.go。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// Obj 是 core.Obj 的别名，供本包装配代码写字面量时少一层包名。
type Obj = core.Obj

const VERSION = core.Version

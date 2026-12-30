package scan

import (
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

// 本文件只在测试编译时存在（文件名以 _test.go 结尾），生产构建完全不含。
// 这里的东西是本包测试要碰的私有实现，生产路径不需要导出。

// prevLib 把测试里现拼的整库 map 转成 typed 快照，供 ScanLibraryIn 调用。
func prevLib(o map[string]any) *model.Library { return codec.LibraryFromObj(o) }

// embeddedCoverPath 只算路径、不写盘。内容寻址：同一张图全库共用一份文件，
// 换封面自然换哈希，不会再命中旧图。不带目录时不做同专辑复用。
func embeddedCoverPath(data []byte) string {
	return embeddedCoverPathIn("", data)
}

// ScanLibraryIn 只遍历 roots 指定的目录，并在返回前按旧约定处理封面。
func ScanLibraryIn(cfg Config, prev *model.Library, full bool, roots []string, progress ProgressFunc, shouldStop func() bool) ScanResult {
	return scanLibraryIn(cfg, prev, full, roots, progress, shouldStop, false, false, logFallback)
}

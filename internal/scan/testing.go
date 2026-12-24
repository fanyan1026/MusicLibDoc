package scan

import (
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 本文件只放「跨包测试需要、但生产路径不调用」的入口。
//
// 为什么不放 export_test.go：cmd/musiclibdoc 的集成测试在别的包，_test.go 里的
// 符号对外不可见。这里的函数没有任何生产调用点，链接器会把它们丢掉，不进二进制。
// 同包测试专用的入口仍然放 export_test.go，不要往这里加。
// 生产代码真的需要的入口在定义处直接导出（例如单曲解析用 InspectTrackWithHint），
// 不要在这里做转发壳。

// FlushEmbeddedCovers 落盘 InspectTrackWithHint 单曲调用登记的全局暂存。
// 全库扫描走 ScanResult.FlushEmbeddedCovers，使用本次扫描独立的暂存与 pin。
func FlushEmbeddedCovers() (failed int, failedPaths map[string]bool) {
	return flushEmbeddedCoverWork(&EmbeddedCoverWork, nil)
}

// ScanLibrary 保持「返回前已 flush 内嵌封面」的同步约定，供集成测试断言扫描
// 完就能读到封面文件。生产扫描走 ScanLibraryDeferred，flush 延后到写锁外。
func ScanLibrary(cfg Obj, prev *model.Library, full bool, progress ProgressFunc, shouldStop func() bool, logf ...func(level, msg string)) ScanResult {
	return scanLibraryIn(cfg, prev, full, store.MusicDirs(cfg), progress, shouldStop, false, false, pickScanLogf(logf))
}

// IsVariousArtist 识别「群星 / Various Artists」这类合辑占位歌手。
// 合辑里单曲标签写群星是常态，不应用文件夹名去判它「不符」。
func IsVariousArtist(name string) bool {
	return parseArtist(name).Kind == "various"
}

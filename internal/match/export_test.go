package match

import ()

// 本文件只在测试编译时存在（文件名以 _test.go 结尾），生产构建完全不含。
// 这里的东西是本包测试要碰的私有实现，生产路径不需要导出。

// AlbumCalcCacheReset 手动清空专辑计算缓存（曲库被外部整体替换时用）。
func AlbumCalcCacheReset() {
	albumCalcMu.Lock()
	albumCalcMap = map[string]*albumCalc{}
	albumCalcFlys = map[string]*albumCalcFlight{}
	albumCalcGen = 0
	albumCalcMu.Unlock()
}

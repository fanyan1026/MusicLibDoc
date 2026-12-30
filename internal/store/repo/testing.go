package repo

// 本文件只放「跨包测试需要、但生产路径不调用」的入口；store/testing.go 与
// 仓储子包单测通过它重置内存曲库状态或构造空变更集。

// ResetDBForTest 丢弃内存里的曲库快照（连同损坏保护标记与数据版本），
// 让测试改写路径之后从新位置重新加载。数据版本保持单调递增，避免派生缓存
// 的版本键与上一个临时库重合。
func ResetDBForTest() {
	dbMu.Lock()
	defer dbMu.Unlock()
	currentDB = nil
	dataVersion.Add(1)
	dbCorrupt.Store(false)
}

// NewChange 创建一个空的显式变更集，供跨包测试直接构造变更。
func NewChange() *Change { return newChange() }

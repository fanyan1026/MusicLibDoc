package jobs

import "testing"

// claimScanSlotForTest 用真实 lease 占住扫描槽位，返回 token 便于调用方释放。
func claimScanSlotForTest(owner string) (uint64, bool) {
	return ClaimScanSlot(owner)
}

// occupyScanSlotForTest 模拟“别的任务/请求正在占用扫描槽位”，用例结束自动释放。
// 比直接写布尔标记更贴近生产语义：释放时也必须走 token 校验。
func occupyScanSlotForTest(t *testing.T, owner string) uint64 {
	t.Helper()
	token, ok := claimScanSlotForTest(owner)
	if !ok {
		t.Fatal("测试前置：扫描槽位应空闲")
	}
	t.Cleanup(func() { ReleaseScanSlot(owner, token) })
	return token
}

package httpapi

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
)

// occupyScanSlotForHTTPTest 用真实 lease 占住扫描槽位，模拟后台任务占用，
// 用例结束自动释放；避免直接写布尔标记绕过 fencing/租约语义。
func occupyScanSlotForHTTPTest(t *testing.T, owner string) uint64 {
	t.Helper()
	token, ok := jobs.ClaimScanSlot(owner)
	if !ok {
		t.Fatal("测试前置：扫描槽位应空闲")
	}
	t.Cleanup(func() { jobs.ReleaseScanSlot(owner, token) })
	return token
}

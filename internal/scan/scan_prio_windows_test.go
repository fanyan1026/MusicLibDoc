//go:build windows

package scan

import (
	"testing"

	"golang.org/x/sys/windows"
)

func TestLowerScanPriorityWindowsRoundTrip(t *testing.T) {
	h := windows.CurrentProcess()
	before, err := windows.GetPriorityClass(h)
	if err != nil {
		t.Skipf("读取进程优先级失败：%v", err)
	}
	restore := lowerScanPriority(10)
	restore()
	after, err := windows.GetPriorityClass(h)
	if err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatalf("扫描结束应恢复原优先级：before=%#x after=%#x", before, after)
	}
	if restore := lowerScanPriority(0); restore == nil {
		t.Fatal("零 nice 也应返回可调用的恢复函数")
	}
}

//go:build linux

package scan

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

// threadNices 读出本进程每个线程的 nice，用来确认降权真的落到了所有线程上。
func threadNices(t *testing.T) []int {
	t.Helper()
	tasks, err := os.ReadDir("/proc/self/task")
	if err != nil {
		t.Skipf("读不到 /proc/self/task：%v", err)
	}
	out := make([]int, 0, len(tasks))
	for _, e := range tasks {
		raw, err := os.ReadFile("/proc/self/task/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		// comm 里可能有空格，先跳过括号，再从 state（第 3 字段）数到 nice（第 19 字段）。
		line := string(raw)
		i := strings.LastIndex(line, ")")
		if i < 0 {
			continue
		}
		fields := strings.Fields(line[i+1:])
		if len(fields) < 17 {
			continue
		}
		if v, err := strconv.Atoi(fields[16]); err == nil {
			out = append(out, v)
		}
	}
	if len(out) == 0 {
		t.Skip("没读到线程 nice")
	}
	return out
}

// TestStartScanPriorityRestores 锁住降权窗口的两端：进去时所有线程都降了，
// 恢复后都回到原来的值。Linux 的 nice 是每线程的，只降一个线程等于没降，
// 这条断言正是为了防止那个坑回归。
//
// 注意：把 nice 从 10/15 调回 0 是「提升优先级」，非 root 必然 EPERM（生产环境
// 就是以应用账号降权运行的）。所以「恢复」只能在 root 下断言，其他身份跳过。
func TestStartScanPriorityRestores(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("非 root 无法把 nice 调回基线（EPERM），恢复断言只在 root 下有效")
	}
	t.Setenv("MUSICLIB_SCAN_PACE", PaceGentle)
	before := threadNices(t)
	restore := StartScanPriority(Config{})
	lowered := threadNices(t)
	restore()
	back := threadNices(t)

	for _, v := range lowered {
		if v <= before[0] {
			t.Fatalf("温和档应当降权：before=%v after=%v", before, lowered)
		}
	}
	for _, v := range back {
		if v != before[0] {
			t.Fatalf("恢复后应回到 %d，实际 %v", before[0], back)
		}
	}
}

// TestNestedPriorityKeepsOuterLevel 锁住引用计数：全自动里嵌套一次扫描时，
// 内层结束不能把外层的降权提前恢复，否则外层剩下的扫描全程在正常优先级上跑。
func TestNestedPriorityKeepsOuterLevel(t *testing.T) {
	t.Setenv("MUSICLIB_SCAN_PACE", PaceGentle)
	outer := StartScanPriority(Config{})
	defer outer()
	lowered := threadNices(t)

	inner := StartScanPriority(Config{})
	inner()
	for _, v := range threadNices(t) {
		if v != lowered[0] {
			t.Fatalf("内层恢复不应改变优先级：外层 %d，内层退出后 %d", lowered[0], v)
		}
	}
}

func TestNiceFromKernelPriority(t *testing.T) {
	cases := []struct {
		raw  int
		want int
	}{
		{raw: 40, want: -20},
		{raw: 20, want: 0},
		{raw: 10, want: 10},
		{raw: 1, want: 19},
	}
	for _, c := range cases {
		if got := niceFromKernelPriority(c.raw); got != c.want {
			t.Fatalf("raw=%d 应换算为 nice %d，实际 %d", c.raw, c.want, got)
		}
	}
}

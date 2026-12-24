package scan

// stat 复用的门禁：缓存只属于单次扫描，并发扫描之间不能共享过期结果。

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestStatMemoOnlyCachesInsideItsScan(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.mp3")
	write := func(n int) {
		if err := os.WriteFile(p, bytes.Repeat([]byte("x"), n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(1)
	// 扫描之外必须直查：改写后立刻能看到新大小。
	if fi, err := statScan(p); err != nil || fi.Size() != 1 {
		t.Fatalf("扫描之外首次查询异常：%v %v", fi, err)
	}
	write(5)
	if fi, err := statScan(p); err != nil || fi.Size() != 5 {
		t.Fatalf("扫描之外应直查，读到大小 %d（err=%v）", fi.Size(), err)
	}
	// 本次扫描内同一路径复用同一份结果。
	memo := newStatMemo(4096)
	if fi, _ := statWithMemo(p, memo); fi.Size() != 5 {
		t.Fatalf("扫描开始时应读到 5，得到 %d", fi.Size())
	}
	write(9)
	if fi, _ := statWithMemo(p, memo); fi.Size() != 5 {
		t.Fatalf("扫描期间应复用结果，得到 %d", fi.Size())
	}
	// 另一次扫描拿到的是新缓存，不能复用上一轮结果，扫描外也直查。
	if fi, _ := statWithMemo(p, newStatMemo(4096)); fi.Size() != 9 {
		t.Fatalf("新扫描应读到最新大小 9，得到 %d", fi.Size())
	}
	if fi, err := statScan(p); err != nil || fi.Size() != 9 {
		t.Fatalf("扫描结束后应直查到 9，得到 %d（err=%v）", fi.Size(), err)
	}
}

// 监控扫描与全量扫描并发：A 先缓存旧状态，文件随后变化，B 必须看到新状态。
func TestStatMemosIsolatedBetweenConcurrentScans(t *testing.T) {
	p := filepath.Join(t.TempDir(), "b.mp3")
	write := func(n int) {
		if err := os.WriteFile(p, bytes.Repeat([]byte("x"), n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(1)
	memoA := newStatMemo(4096)
	if fi, _ := statWithMemo(p, memoA); fi.Size() != 1 {
		t.Fatalf("扫描 A 首次查询应为 1，得到 %d", fi.Size())
	}
	write(7)
	memoB := newStatMemo(4096)
	if fi, _ := statWithMemo(p, memoB); fi.Size() != 7 {
		t.Fatalf("扫描 B 应看到新大小 7，得到 %d（复用了其它扫描缓存）", fi.Size())
	}
	if fi, _ := statWithMemo(p, memoA); fi.Size() != 1 {
		t.Fatalf("扫描 A 在本轮内仍应稳定复用 1，得到 %d", fi.Size())
	}
}

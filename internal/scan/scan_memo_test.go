package scan

// stat 复用的门禁：只在扫描期间生效，扫描之外必须直查。

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestStatScanOnlyCachesDuringScan(t *testing.T) {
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
	// 扫描期间同一路径复用同一份结果。
	beginStatMemo()
	defer endStatMemo()
	if fi, _ := statScan(p); fi.Size() != 5 {
		t.Fatalf("扫描开始时应读到 5，得到 %d", fi.Size())
	}
	write(9)
	if fi, _ := statScan(p); fi.Size() != 5 {
		t.Fatalf("扫描期间应复用结果，得到 %d", fi.Size())
	}
	// 结束后恢复直查，不能留下过期状态。
	endStatMemo()
	if fi, err := statScan(p); err != nil || fi.Size() != 9 {
		t.Fatalf("扫描结束后应直查到 9，得到 %d（err=%v）", fi.Size(), err)
	}
}

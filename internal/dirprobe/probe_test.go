package dirprobe

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProbeRootFullCountsVisibleSubdirsAndSkipsExcluded(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"visible", "skipme", ".hidden", filepath.Join("visible", "nested")} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var checked int
	res := ProbeRootFull(Options{
		Root:      dir,
		Excludes:  map[string]bool{"skipme": true},
		OnChecked: func() { checked++ },
	})
	if !res.Readable || !res.Writable {
		t.Fatalf("可写临时目录应探测通过: %+v", res)
	}
	if len(res.Failed) != 0 {
		t.Fatalf("不应有失败目录: %+v", res.Failed)
	}
	// 根 + visible + visible/nested；skipme 与 .hidden 均跳过。
	if res.Checked != 3 || res.SubTotal != 2 || checked != 3 {
		t.Fatalf("Checked=%d SubTotal=%d onChecked=%d，期望 3/2/3", res.Checked, res.SubTotal, checked)
	}
}

func TestProbeRootFullMissingRootFails(t *testing.T) {
	root := filepath.Join(t.TempDir(), "missing")
	res := ProbeRootFull(Options{Root: root})
	if res.Readable || res.Writable || res.Checked != 0 {
		t.Fatalf("不存在根不应通过: %+v", res)
	}
	if len(res.Failed) != 1 || res.Failed[0].Dir != root || res.Failed[0].Reason == "" {
		t.Fatalf("应记录根失败: %+v", res.Failed)
	}
}

func TestProbeRootFullCancelledStopsSubdirProbe(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	cancelled := false
	res := ProbeRootFull(Options{
		Root:      dir,
		Cancelled: func() bool { return cancelled },
		OnChecked: func() { cancelled = true },
	})
	if res.Checked != 1 || res.SubTotal != 0 {
		t.Fatalf("取消后不应继续探测子目录: Checked=%d SubTotal=%d", res.Checked, res.SubTotal)
	}
}

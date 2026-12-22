package scan

// 断点指纹的稳定性守卫（r22 审核轮 P2-01）。
// 生产扫描的 cfg 来自 jobConfig → provider.WithCtx，里面带一个每次任务唯一的
// __mld_request_ctx。指纹如果把这个键算进去，同一份配置两次任务指纹就不同，
// BeginScanCheckpoint 判定指纹变化 → 清表 → 续扫等于不存在。测试原先传裸 cfg，
// 所以一直全绿掩盖了这个 bug。

import (
	"testing"
)

func TestScanCheckpointFingerprintIgnoresRuntimeKeys(t *testing.T) {
	base := Obj{"scan_workers": 4, "lyric": Obj{"enabled": true}}
	a := newScanCheckpoint(Obj{"scan_workers": 4, "lyric": Obj{"enabled": true},
		"__mld_request_ctx": "ctx-1-1700000000000000000"}, true, []string{"/music"})
	b := newScanCheckpoint(Obj{"scan_workers": 4, "lyric": Obj{"enabled": true},
		"__mld_request_ctx": "ctx-2-1700000000000000001"}, true, []string{"/music"})
	if a.disabled || b.disabled {
		t.Fatal("断点不应被禁用")
	}
	if a.fingerprint != b.fingerprint {
		t.Fatalf("运行时注入键不应影响指纹：%s != %s", a.fingerprint, b.fingerprint)
	}
	plain := newScanCheckpoint(base, true, []string{"/music"})
	if plain.fingerprint != a.fingerprint {
		t.Fatalf("带注入键与不带注入键的指纹必须一致：%s != %s", plain.fingerprint, a.fingerprint)
	}
}

func TestScanCheckpointFingerprintTracksRealConfig(t *testing.T) {
	a := newScanCheckpoint(Obj{"scan_workers": 4}, true, []string{"/music"})
	cases := []struct {
		name string
		cp   *scanCheckpoint
	}{
		{"配置变化", newScanCheckpoint(Obj{"scan_workers": 8}, true, []string{"/music"})},
		{"模式变化", newScanCheckpoint(Obj{"scan_workers": 4}, false, []string{"/music"})},
		{"根目录变化", newScanCheckpoint(Obj{"scan_workers": 4}, true, []string{"/music2"})},
	}
	for _, c := range cases {
		if c.cp.fingerprint == a.fingerprint {
			t.Errorf("%s 必须改变指纹", c.name)
		}
	}
}

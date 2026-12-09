package store

import "testing"

// DirProbeResults 必须深拷贝 Failed，调用方改动不能污染缓存。
func TestDirProbeResultsDeepCopy(t *testing.T) {
	dirProbeMu.Lock()
	dirProbeResults = []DirProbe{{Dir: "/music", Failed: []string{"/music/a", "/music/b"}}}
	dirProbeMu.Unlock()
	defer func() {
		dirProbeMu.Lock()
		dirProbeResults = nil
		dirProbeMu.Unlock()
	}()

	out := DirProbeResults()
	if len(out) != 1 {
		t.Fatalf("结果数量不对：%d", len(out))
	}
	out[0].Failed[0] = "changed"
	again := DirProbeResults()
	if again[0].Failed[0] != "/music/a" {
		t.Fatalf("缓存被调用方污染：%v", again[0].Failed)
	}
}

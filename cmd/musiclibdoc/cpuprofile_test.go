package main

// 现场排障开关（MLD_CPUPROF）的回归测试。
//
// 这个开关只在环境变量存在时才介入，写错一行就会「profile 永远是空文件」或
// 「采集永远不停」，而它在正常路径上零覆盖——所以三条分支各测一遍。
// 采集窗口取最短的 1 秒：启用这条分支的同时把 cmd/musiclibdoc 的语句覆盖率
// 拉回基线以上（r23 P1-01）。

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
)

func TestStartCPUProfileNoopWithoutEnv(t *testing.T) {
	t.Setenv(envkeys.MLDCPUProfile, "")
	startCPUProfile() // 未设置环境变量：零开销、不建文件、不启动 pprof
}

func TestStartCPUProfileBadPath(t *testing.T) {
	// 父目录不存在：os.Create 失败必须安静返回，不能 panic，也不能让进程起不来。
	t.Setenv(envkeys.MLDCPUProfile, filepath.Join(t.TempDir(), "不存在", "cpu.prof"))
	startCPUProfile()
}

func TestStartCPUProfileWritesFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cpu.prof")
	t.Setenv(envkeys.MLDCPUProfile, path)
	t.Setenv(envkeys.MLDCPUProfileSecs, "1")
	startCPUProfile()
	// 1 秒窗口结束后才 Stop 并落盘；这里只等结果，不量耗时。
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if st, err := os.Stat(path); err == nil && st.Size() > 0 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("cpu profile 没有落盘：%s", path)
}

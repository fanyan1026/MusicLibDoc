package main

// 现场排障工具（有意保留，不是残留代码）：
// 扫描期 CPU 热点只能在实际曲库上定位，事后补日志没用，所以留一个常驻开关。
// MLD_CPUPROF=/path/cpu.prof 时采集 CPU profile，默认 90 秒后自动停止并落盘；
// MLD_CPUPROF_SECS 可改采集时长。未设置环境变量时零开销、完全不介入。

import (
	"os"
	"runtime/pprof"
	"strconv"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
)

func startCPUProfile() {
	path := os.Getenv(envkeys.MLDCPUProfile)
	if path == "" {
		return
	}
	f, err := os.Create(path) // #nosec G304 G703 -- 路径只来自本机运维设置的环境变量，非外部输入
	if err != nil {
		return
	}
	if err := pprof.StartCPUProfile(f); err != nil {
		_ = f.Close()
		return
	}
	secs := 90
	if v, err := strconv.Atoi(os.Getenv(envkeys.MLDCPUProfileSecs)); err == nil && v > 0 {
		secs = v
	}
	go func() {
		time.Sleep(time.Duration(secs) * time.Second)
		pprof.StopCPUProfile()
		_ = f.Close()
	}()
}

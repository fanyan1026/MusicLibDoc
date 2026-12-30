package app

// 目录权限体检用例：读取最近一次快照、消费一次性告警、启动/取消体检与失败清单文本。

import (
	"fmt"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// dirProbeFailedJSONCap 是 /api/dirprobe 每个音乐根回传的失败目录上限。
// 整库只读时子目录可能上千，全量 JSON 会让设置页首屏明显变慢；
// 完整清单由 /api/dirprobe/failed 以纯文本提供。
const dirProbeFailedJSONCap = 200

type DirProbeResponse struct {
	Results  []store.DirProbe `json:"results"`
	At       string           `json:"at"`
	Probed   bool             `json:"probed"`
	Running  bool             `json:"running"`
	Checked  int64            `json:"checked"`
	Warnings []string         `json:"warnings"`
}

type DirProbeRefreshResponse struct {
	OK             bool `json:"ok"`
	AlreadyRunning bool `json:"already_running"`
}

// DirProbeSnapshot 一次拿到 results + at + running，并可按需消费 pending 告警。
func (s *DiagService) DirProbeSnapshot(consumeWarnings bool) DirProbeResponse {
	results, at, running := store.DirProbeSnapshot(dirProbeFailedJSONCap)
	var warns []string
	if consumeWarnings {
		warns = store.TakePendingDirWarnings()
	}
	return DirProbeResponse{
		Results: results, At: at.Format("2006-01-02 15:04:05"),
		Probed: !at.IsZero() || len(results) > 0, Running: running,
		Checked: store.DirProbeChecked(), Warnings: warns,
	}
}

// RefreshDirProbe 启动一轮全库目录体检；已有一轮在跑时返回 alreadyRunning=true。
func (s *DiagService) RefreshDirProbe() bool {
	return !store.StartDirProbe()
}

func (s *DiagService) CancelDirProbe() {
	store.CancelDirProbe()
}

// DirProbeFailedReport 生成失败目录清单的纯文本。
func (s *DiagService) DirProbeFailedReport() string {
	var b strings.Builder
	total := 0
	for _, p := range store.DirProbeResults() {
		if len(p.Failed) == 0 {
			continue
		}
		fmt.Fprintf(&b, "== %s（%d 个失败目录，体检时间 %s）==\n", p.Dir, len(p.Failed), p.At)
		for _, f := range p.Failed {
			b.WriteString(f.Dir)
			if f.Reason != "" {
				b.WriteString("  —  " + f.Reason)
			}
			b.WriteString("\n")
		}
		b.WriteString("\n")
		total += len(p.Failed)
	}
	if total == 0 {
		b.WriteString("没有失败目录。\n")
	}
	return b.String()
}

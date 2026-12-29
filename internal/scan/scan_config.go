package scan

// 扫描感知的配置子集。由 store 的类型化快照一次投影而来，扫描内部不再保存
// 或读取整份原始配置 map；任务请求带来的单次覆盖（双语模式、dry-run 不写
// 纯音乐占位）只修改副本。

import (
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// Config 是一次扫描实际会读取的全部配置字段。
type Config struct {
	MusicDirs            []string `json:"music_dirs,omitempty"`
	ExcludeDirs          []string `json:"exclude_dirs,omitempty"`
	SkipHidden           bool     `json:"skip_hidden"`
	Workers              int      `json:"scan_workers"`
	Pace                 string   `json:"scan_pace"`
	BiMode               string   `json:"bi,omitempty"`
	WriteInstrumentalLRC bool     `json:"write_instrumental_lrc"`
}

// ConfigFromSnapshot 把类型化全局配置投影为扫描配置。
func ConfigFromSnapshot(snap *store.Config) Config {
	if snap == nil {
		return Config{}
	}
	dirs := make([]string, 0, len(snap.MusicDirs))
	for _, s := range snap.MusicDirs {
		if strings.TrimSpace(s) != "" {
			dirs = append(dirs, s)
		}
	}
	return Config{
		MusicDirs:            dirs,
		ExcludeDirs:          append([]string(nil), snap.ExcludeDirs...),
		SkipHidden:           snap.SkipHidden,
		Workers:              snap.ScanWorkers,
		Pace:                 snap.ScanPace,
		WriteInstrumentalLRC: snap.WriteInstrumentalLRC,
	}
}

func (c Config) excludeSet() map[string]bool {
	m := make(map[string]bool, len(c.ExcludeDirs))
	for _, d := range c.ExcludeDirs {
		m[d] = true
	}
	return m
}

func (c Config) biMode() string {
	return core.NormalizeBiMode(c.BiMode)
}

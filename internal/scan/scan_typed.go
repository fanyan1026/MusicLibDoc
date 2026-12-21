package scan

import "github.com/fanyan1026/MusicLibDoc/internal/model"

// TypedTracks 返回本次扫描结果的类型化视图。
func (r ScanResult) TypedTracks() []model.Track { return r.Tracks }

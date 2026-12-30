package model

import "github.com/fanyan1026/MusicLibDoc/internal/model/state"

// NewTrackVerify 按联网核对的完整写入字段构造结论（保持旧 map 的字段集）。
func NewTrackVerify(status string, sim float64, source, detail string, at int64, rules, sig string) *TrackVerify {
	return state.NewVerify(status, sim, source, detail, at, rules, sig)
}

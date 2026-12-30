package model

import "github.com/fanyan1026/MusicLibDoc/internal/model/presence"

// TrackVerify 是单首曲目联网核对结论的固定字段集合。
// 历史库或插件写入的未识别键保留在 Extra，转回 map 时原样输出。
// 持久化/JSON 编解码收口在 internal/model/codec。
type TrackVerify struct {
	Status string
	Sim    float64
	Source string
	Detail string
	At     int64
	Rules  string
	Sig    string
	Extra  map[string]any

	// present 记录原始 map 中出现过的键（包括值为空串/0 的键），
	// 用于 TrackFromObj -> Obj 的往返保真；直接构造结构体时无需设置。
	// 过渡期仍由 model 保存，codec 通过 PresenceBits/SetPresenceBits 读取。
	present uint8
}

// NewTrackVerify 按联网核对的完整写入字段构造结论（保持旧 map 的字段集）。
func NewTrackVerify(status string, sim float64, source, detail string, at int64, rules, sig string) *TrackVerify {
	v := &TrackVerify{
		Status: status, Sim: sim, Source: source, Detail: detail,
		At: at, Rules: rules, Sig: sig,
	}
	v.SetPresenceBits(presence.VerifyStatus | presence.VerifySim | presence.VerifySource | presence.VerifyDetail |
		presence.VerifyAt | presence.VerifyRules | presence.VerifySig)
	return v
}

// Clone 深拷贝核对结论及 Extra，避免修改副本污染原记录。
func (v *TrackVerify) Clone() *TrackVerify {
	if v == nil {
		return nil
	}
	c := *v
	if v.Extra != nil {
		c.Extra = CloneValue(v.Extra).(map[string]any)
	}
	return &c
}

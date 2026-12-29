package model

import (
	"encoding/json"
)

// TrackVerify 是单首曲目联网核对结论的固定字段集合。
// 历史库或插件写入的未识别键保留在 Extra，转回 map 时原样输出。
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
	present uint8
}

const (
	trackVerifyStatus uint8 = 1 << iota
	trackVerifySim
	trackVerifySource
	trackVerifyDetail
	trackVerifyAt
	trackVerifyRules
	trackVerifySig
)

// trackJSON 是 Track 的序列化别名，避免 Track.MarshalJSON 递归调用自身。
type trackJSON Track

// MarshalJSON 统一归一空 verify：直接构造的零值结构体或 UnmarshalJSON 留下的
// 空指针都不输出空对象，保持旧 omitempty 协议。
func (t Track) MarshalJSON() ([]byte, error) {
	if t.Verify != nil && len(t.Verify.obj()) == 0 {
		t.Verify = nil
	}
	b, err := json.Marshal(trackJSON(t))
	if err != nil || len(t.Extra) == 0 {
		return b, err
	}
	// Track 的已知字段列表比曲库协议窄（sig、cover_url、auto_* 等放在 Extra），
	// 直接序列化结构体时把 Extra 补回去；已知字段优先，不被 Extra 覆盖。
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	for k, v := range t.Extra {
		if _, exists := m[k]; !exists {
			m[k] = v
		}
	}
	return json.Marshal(m)
}

// UnmarshalJSON 把自由形态 JSON 走 trackFromObj，空 verify:{} 直接归一成 nil，
// 未知字段保留在 Extra/raw，与曲库读取路径一致。
func (t *Track) UnmarshalJSON(data []byte) error {
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if raw == nil {
		*t = Track{}
		return nil
	}
	*t = trackFromObj(raw)
	return nil
}

// NewTrackVerify 按联网核对的完整写入字段构造结论（保持旧 map 的字段集）。
func NewTrackVerify(status string, sim float64, source, detail string, at int64, rules, sig string) *TrackVerify {
	return &TrackVerify{
		Status: status, Sim: sim, Source: source, Detail: detail,
		At: at, Rules: rules, Sig: sig,
		present: trackVerifyStatus | trackVerifySim | trackVerifySource | trackVerifyDetail |
			trackVerifyAt | trackVerifyRules | trackVerifySig,
	}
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

// MarshalJSON 保持旧 verify 对象的 JSON 形态，并带上 Extra 中的历史键。
func (v *TrackVerify) MarshalJSON() ([]byte, error) {
	return json.Marshal(v.obj())
}

// UnmarshalJSON 兼容直接反序列化到 Track.Verify 的场景。
func (v *TrackVerify) UnmarshalJSON(data []byte) error {
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	parsed := trackVerifyFromObj(raw)
	if parsed == nil {
		*v = TrackVerify{}
		return nil
	}
	*v = *parsed
	return nil
}

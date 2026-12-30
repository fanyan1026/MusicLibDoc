package model

import "github.com/fanyan1026/MusicLibDoc/internal/core"

// Manual 是曲目人工标记的固定字段集合（纯音乐 / 非双语 / 已处理）。
// 歌词指纹与时间戳随标记一起保存，歌词文件变化后由 fix.ApplyManual 判定失效。
// Extra 仅保存 unknown 历史键，保持旧对象 {} 的透传。
// typed-boundary: 未知扩展字段透传边界，Extra 仅保存未识别的历史/插件键
type Manual struct {
	Instrumental    bool
	InstrumentalAt  int64
	NotBilingual    bool
	NotBilingualSig string
	NotBilingualAt  int64
	Perfect         bool
	PerfectSig      string
	PerfectAt       int64
	Extra           map[string]any
	present         uint16
}

const (
	manualInstrumental uint16 = 1 << iota
	manualInstrumentalAt
	manualNotBilingual
	manualNotBilingualSig
	manualNotBilingualAt
	manualPerfect
	manualPerfectSig
	manualPerfectAt
)

// Empty 表示没有任何人工标记。
func (m *Manual) Empty() bool {
	return m == nil || (!m.Instrumental && !m.NotBilingual && !m.Perfect && len(m.Extra) == 0)
}

// Clone 深拷贝人工标记及未知扩展字段。
func (m *Manual) Clone() *Manual {
	if m == nil {
		return nil
	}
	c := *m
	if m.Extra != nil {
		c.Extra = CloneValue(m.Extra).(map[string]any)
	}
	return &c
}

// Flag 读取某个标记位（供旧对象透传键查询）。
func (m *Manual) Flag(key string) bool {
	if m == nil {
		return false
	}
	switch key {
	case "instrumental":
		return m.Instrumental
	case "notbilingual":
		return m.NotBilingual
	case "perfect":
		return m.Perfect
	default:
		return core.Truthy(m.Extra[key])
	}
}

func manualFromMap(src map[string]any) *Manual {
	if src == nil {
		return nil
	}
	m := &Manual{Extra: map[string]any{}}
	for k, v := range src {
		switch k {
		case "instrumental":
			m.Instrumental, m.present = core.Truthy(v), m.present|manualInstrumental
		case "instrumental_at":
			m.InstrumentalAt, m.present = int64(core.NumOr(v, 0)), m.present|manualInstrumentalAt
		case "notbilingual":
			m.NotBilingual, m.present = core.Truthy(v), m.present|manualNotBilingual
		case "notbilingual_sig":
			m.NotBilingualSig, m.present = core.Str(v), m.present|manualNotBilingualSig
		case "notbilingual_at":
			m.NotBilingualAt, m.present = int64(core.NumOr(v, 0)), m.present|manualNotBilingualAt
		case "perfect":
			m.Perfect, m.present = core.Truthy(v), m.present|manualPerfect
		case "perfect_sig":
			m.PerfectSig, m.present = core.Str(v), m.present|manualPerfectSig
		case "perfect_at":
			m.PerfectAt, m.present = int64(core.NumOr(v, 0)), m.present|manualPerfectAt
		default:
			m.Extra[k] = v
		}
	}
	return m
}

func (m *Manual) toMap() map[string]any {
	out := map[string]any{}
	if m == nil {
		return out
	}
	for k, v := range m.Extra {
		out[k] = v
	}
	putFlag := func(k string, val bool, bit uint16) {
		if val || m.present&bit != 0 {
			out[k] = val
		}
	}
	putFlag("instrumental", m.Instrumental, manualInstrumental)
	if m.InstrumentalAt != 0 || m.present&manualInstrumentalAt != 0 {
		out["instrumental_at"] = m.InstrumentalAt
	}
	putFlag("notbilingual", m.NotBilingual, manualNotBilingual)
	if m.NotBilingualSig != "" || m.present&manualNotBilingualSig != 0 {
		out["notbilingual_sig"] = m.NotBilingualSig
	}
	if m.NotBilingualAt != 0 || m.present&manualNotBilingualAt != 0 {
		out["notbilingual_at"] = m.NotBilingualAt
	}
	putFlag("perfect", m.Perfect, manualPerfect)
	if m.PerfectSig != "" || m.present&manualPerfectSig != 0 {
		out["perfect_sig"] = m.PerfectSig
	}
	if m.PerfectAt != 0 || m.present&manualPerfectAt != 0 {
		out["perfect_at"] = m.PerfectAt
	}
	return out
}

// LoadManual 读取曲目保存的人工标记对象；没有对象形态标记时返回 nil。
func (t Track) LoadManual() *Manual {
	if t.ManualState == nil {
		return nil
	}
	return t.ManualState.Clone()
}

// WriteTo 把人工标记写入曲目；同时维护供列表/兼容判断使用的布尔位。
func (m *Manual) WriteTo(t *Track) {
	if t == nil {
		return
	}
	if m == nil {
		t.ManualState = nil
		t.Manual = false
		return
	}
	cp := m.Clone()
	t.ManualState = cp
	t.Manual = len(cp.toMap()) > 0
}

// ClearInstrumental 清除纯音乐标记。
func (m *Manual) ClearInstrumental() {
	m.Instrumental = false
	m.InstrumentalAt = 0
	m.present &^= manualInstrumental | manualInstrumentalAt
}

// ClearNotBilingual 清除非双语标记。
func (m *Manual) ClearNotBilingual() {
	m.NotBilingual = false
	m.NotBilingualSig = ""
	m.NotBilingualAt = 0
	m.present &^= manualNotBilingual | manualNotBilingualSig | manualNotBilingualAt
}

// ClearPerfect 清除已处理标记。
func (m *Manual) ClearPerfect() {
	m.Perfect = false
	m.PerfectSig = ""
	m.PerfectAt = 0
	m.present &^= manualPerfect | manualPerfectSig | manualPerfectAt
}

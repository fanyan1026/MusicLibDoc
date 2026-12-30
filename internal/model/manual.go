package model

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model/presence"
)

// Manual 是曲目人工标记的固定字段集合（纯音乐 / 非双语 / 已处理）。
// 歌词指纹与时间戳随标记一起保存，歌词文件变化后由 fix.ApplyManual 判定失效。
// Extra 仅保存 unknown 历史键，保持旧对象 {} 的透传。
// 持久化/JSON 编解码收口在 internal/model/codec。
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
	manualInstrumental    = presence.ManualInstrumental
	manualInstrumentalAt  = presence.ManualInstrumentalAt
	manualNotBilingual    = presence.ManualNotBilingual
	manualNotBilingualSig = presence.ManualNotBilingualSig
	manualNotBilingualAt  = presence.ManualNotBilingualAt
	manualPerfect         = presence.ManualPerfect
	manualPerfectSig      = presence.ManualPerfectSig
	manualPerfectAt       = presence.ManualPerfectAt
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

// hasPersistedOutput 判断 Manual 转成历史 manual 对象后是否非空（等价于旧 len(toMap())>0），
// 用于维护布尔兼容位，不涉及 map 编解码实现。
func (m *Manual) hasPersistedOutput() bool {
	if m == nil {
		return false
	}
	if len(m.Extra) > 0 || m.hasPresence() {
		return true
	}
	return m.Instrumental || m.InstrumentalAt != 0 ||
		m.NotBilingual || m.NotBilingualSig != "" || m.NotBilingualAt != 0 ||
		m.Perfect || m.PerfectSig != "" || m.PerfectAt != 0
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
	t.Manual = cp.hasPersistedOutput()
}

// ClearInstrumental 清除纯音乐标记。
func (m *Manual) ClearInstrumental() {
	m.Instrumental = false
	m.InstrumentalAt = 0
	m.clearPresence(manualInstrumental | manualInstrumentalAt)
}

// ClearNotBilingual 清除非双语标记。
func (m *Manual) ClearNotBilingual() {
	m.NotBilingual = false
	m.NotBilingualSig = ""
	m.NotBilingualAt = 0
	m.clearPresence(manualNotBilingual | manualNotBilingualSig | manualNotBilingualAt)
}

// ClearPerfect 清除已处理标记。
func (m *Manual) ClearPerfect() {
	m.Perfect = false
	m.PerfectSig = ""
	m.PerfectAt = 0
	m.clearPresence(manualPerfect | manualPerfectSig | manualPerfectAt)
}

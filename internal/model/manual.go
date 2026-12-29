package model

import "github.com/fanyan1026/MusicLibDoc/internal/core"

// Manual 是曲目人工标记的固定字段集合（纯音乐 / 非双语 / 已处理）。
// 歌词指纹与时间戳随标记一起保存，歌词文件变化后由 fix.ApplyManual 判定失效。
type Manual struct {
	Instrumental    bool
	InstrumentalAt  int64
	NotBilingual    bool
	NotBilingualSig string
	NotBilingualAt  int64
	Perfect         bool
	PerfectSig      string
	PerfectAt       int64
}

// Empty 表示没有任何人工标记。
func (m *Manual) Empty() bool {
	return m == nil || (!m.Instrumental && !m.NotBilingual && !m.Perfect)
}

func manualFromMap(src map[string]any) *Manual {
	if src == nil {
		return nil
	}
	m := &Manual{}
	m.Instrumental, _ = src["instrumental"].(bool)
	m.InstrumentalAt = int64(core.NumOr(src["instrumental_at"], 0))
	m.NotBilingual, _ = src["notbilingual"].(bool)
	m.NotBilingualSig = core.Str(src["notbilingual_sig"])
	m.NotBilingualAt = int64(core.NumOr(src["notbilingual_at"], 0))
	m.Perfect, _ = src["perfect"].(bool)
	m.PerfectSig = core.Str(src["perfect_sig"])
	m.PerfectAt = int64(core.NumOr(src["perfect_at"], 0))
	return m
}

func (m *Manual) toMap() map[string]any {
	out := map[string]any{}
	if m == nil {
		return out
	}
	if m.Instrumental {
		out["instrumental"] = true
		if m.InstrumentalAt != 0 {
			out["instrumental_at"] = m.InstrumentalAt
		}
	}
	if m.NotBilingual {
		out["notbilingual"] = true
		if m.NotBilingualSig != "" {
			out["notbilingual_sig"] = m.NotBilingualSig
		}
		if m.NotBilingualAt != 0 {
			out["notbilingual_at"] = m.NotBilingualAt
		}
	}
	if m.Perfect {
		out["perfect"] = true
		if m.PerfectSig != "" {
			out["perfect_sig"] = m.PerfectSig
		}
		if m.PerfectAt != 0 {
			out["perfect_at"] = m.PerfectAt
		}
	}
	return out
}

// LoadManual 读取曲目 Extra 里保存的人工标记；没有时返回 nil。
func (t Track) LoadManual() *Manual {
	m, ok := t.Extra["manual"].(map[string]any)
	if !ok {
		return nil
	}
	return manualFromMap(m)
}

// WriteTo 把人工标记写回曲目 Extra 与手动标记布尔位。
func (m *Manual) WriteTo(t *Track) {
	if t == nil {
		return
	}
	raw := m.toMap()
	t.SetExtra("manual", raw)
	t.Manual = len(raw) > 0
}

// ClearInstrumental 清除纯音乐标记。
func (m *Manual) ClearInstrumental() {
	m.Instrumental = false
	m.InstrumentalAt = 0
}

// ClearNotBilingual 清除非双语标记。
func (m *Manual) ClearNotBilingual() {
	m.NotBilingual = false
	m.NotBilingualSig = ""
	m.NotBilingualAt = 0
}

// ClearPerfect 清除已处理标记。
func (m *Manual) ClearPerfect() {
	m.Perfect = false
	m.PerfectSig = ""
	m.PerfectAt = 0
}

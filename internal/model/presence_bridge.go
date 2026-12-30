package model

// 过渡桥接：状态 setter 与出现位存储之间的唯一接触点。
// 状态 setter 只调用 mark/clear/copy 等意图明确的方法，不直接操作 present 位域；
// internal/model/codec 通过导出存取方法完成旧记录往返。
// 待 R5 把上下文状态与出现位拆分进 codec.TrackRecord 后删除本文件。

func (t Track) hasPresence(mask uint64) bool { return t.present&mask != 0 }

func (t *Track) markPresence(mask uint64) { t.present |= mask }

func (t *Track) clearPresence(mask uint64) { t.present &^= mask }

func (t *Track) copyPresenceMaskFrom(src Track, mask uint64) {
	t.present = (t.present &^ mask) | (src.present & mask)
}

// PresenceBits 返回解码时记录的扩展已知字段出现标记。
func (t Track) PresenceBits() uint64 { return t.present }

// SetPresenceBits 设置扩展已知字段出现标记，供库保存三方合并同步字段形状。
func (t *Track) SetPresenceBits(v uint64) { t.present = v }

func (m *Manual) hasPresence() bool { return m.present != 0 }

func (m *Manual) clearPresence(mask uint16) { m.present &^= mask }

// PresenceBits 返回核对结论的出现位。
func (v *TrackVerify) PresenceBits() uint8 { return v.present }

// SetPresenceBits 设置核对结论的出现位。
func (v *TrackVerify) SetPresenceBits(bits uint8) { v.present = bits }

// PresenceBits 返回人工标记的出现位。
func (m *Manual) PresenceBits() uint16 { return m.present }

// SetPresenceBits 设置人工标记的出现位。
func (m *Manual) SetPresenceBits(bits uint16) { m.present = bits }

// PresenceBits 返回歌词比对结论的出现位。
func (c *TrackCompare) PresenceBits() uint16 { return c.present }

// SetPresenceBits 设置歌词比对结论的出现位。
func (c *TrackCompare) SetPresenceBits(bits uint16) { c.present = bits }

// PresenceBits 返回无损结论的出现位。
func (v *TrackLossless) PresenceBits() uint16 { return v.present }

// SetPresenceBits 设置无损结论的出现位。
func (v *TrackLossless) SetPresenceBits(bits uint16) { v.present = bits }

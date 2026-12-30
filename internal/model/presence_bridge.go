package model

// 过渡桥接：model 的状态 setter 仍需要维护出现位，而编解码实现已迁到
// internal/model/codec。codec 通过这里的存取方法读写嵌套类型的出现位，
// 不直接接触私有字段；R5 状态拆分后出现位移入 codec.TrackRecord 并删除。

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

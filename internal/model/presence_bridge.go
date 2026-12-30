package model

// 过渡桥接：状态 setter 与出现位存储之间的唯一接触点。
// 状态 setter 只调用 mark/clear/copy 等意图明确的方法，不直接操作 present 位域；
// internal/model/codec 通过导出存取方法完成旧记录往返。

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

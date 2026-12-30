package model

// Manual 是曲目人工标记的固定字段集合（纯音乐 / 非双语 / 已处理）。
// 歌词指纹与时间戳随标记一起保存，歌词文件变化后由 fix.ApplyManual 判定失效。
// Extra 仅保存 unknown 历史键，保持旧对象 {} 的透传。
// 持久化/JSON 编解码收口在 internal/model/codec。
// typed-boundary: 未知扩展字段透传边界，Extra 仅保存未识别的历史/插件键
// LoadManual 读取曲目保存的人工标记对象；没有对象形态标记时返回 nil。
func (t Track) LoadManual() *Manual {
	if t.ManualState == nil {
		return nil
	}
	return t.ManualState.Clone()
}

// WriteManual 把人工标记写入曲目；同时维护供列表/兼容判断使用的布尔位。
func (t *Track) WriteManual(m *Manual) {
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
	t.Manual = cp.HasPersistedOutput()
}

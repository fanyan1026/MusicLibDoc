package model

// 状态对象的统一变更入口。业务流程通过 Set*/Clear* 写入上下文状态，
// 出现位和历史空值形状由本文件调用 presence_bridge 维护；流程包不直接赋值
// Track.Verify / Track.Compare / Track.Lossless，也不接触 present 位域。

// SetVerify 写入联网核对结论；传 nil 等价于 ClearVerify。
func (t *Track) SetVerify(v *TrackVerify) {
	if v == nil {
		t.ClearVerify()
		return
	}
	t.Verify = v
}

// ClearVerify 清除联网核对结论。
func (t *Track) ClearVerify() {
	t.Verify = nil
}

// SetCompare 写入已有歌词比对结论；非 nil 记录显式出现形状，nil 等价于 ClearCompare。
func (t *Track) SetCompare(v *TrackCompare) {
	if v == nil {
		t.ClearCompare()
		return
	}
	t.Compare = v
	t.markPresence(bitCompare)
}

// ClearCompare 清除歌词比对结论及历史 compare:null 出现位。
func (t *Track) ClearCompare() {
	t.Compare = nil
	t.clearPresence(bitCompare)
}

// SetLossless 写入无损判定结论；非 nil 记录显式出现形状，nil 等价于 ClearLossless。
func (t *Track) SetLossless(v *TrackLossless) {
	if v == nil {
		t.ClearLossless()
		return
	}
	t.Lossless = v
	t.markPresence(bitLossless)
}

// ClearLossless 清除无损判定结论及历史 lossless:null 出现位。
func (t *Track) ClearLossless() {
	t.Lossless = nil
	t.clearPresence(bitLossless)
}

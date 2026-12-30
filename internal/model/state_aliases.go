package model

import "github.com/fanyan1026/MusicLibDoc/internal/model/state"

// 状态值类型迁入内部叶子包 model/state；model 保留别名作为领域包公共契约，
// 现有调用方无需区分字段值类型的物理定义位置。
type (
	Issue             = state.Issue
	TrackVerify       = state.Verify
	TrackCompare      = state.Compare
	TrackLossless     = state.Lossless
	LyricReviewParams = state.LyricReviewParams
	Manual            = state.Manual
)

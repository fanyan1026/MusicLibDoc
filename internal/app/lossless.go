package app

// 无损检测启动用例：HTTP 解析参数与记录审计，app 负责忙碌判定与任务启动。

import (
	"net/http"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// LosslessStartDeps 是无损检测启动所需的窄依赖。
type LosslessStartDeps struct {
	Busy  func() bool
	Start func(force bool, limit int, albumIDs []string) *model.JobSnapshot
}

// LosslessStart 检查是否已有无损检测后启动全库或指定专辑检测任务。
func (s *MediaService) LosslessStart(force bool, limit int, albumIDs []string, deps LosslessStartDeps) (model.JobSnapshot, *UseCaseError) {
	if deps.Busy != nil && deps.Busy() {
		return model.JobSnapshot{}, &UseCaseError{Status: http.StatusConflict, Code: "lossless_busy", Message: "已有无损检测在运行，等它结束再试"}
	}
	if deps.Start == nil {
		return model.JobSnapshot{}, &UseCaseError{Status: http.StatusInternalServerError, Code: "lossless_deps_missing", Message: "无损检测组件未装配"}
	}
	job := deps.Start(force, limit, albumIDs)
	if job == nil {
		return model.JobSnapshot{}, &UseCaseError{Status: http.StatusConflict, Code: "lossless_busy", Message: "已有无损检测、扫描或写入任务在运行，等它结束再试"}
	}
	return *job, nil
}

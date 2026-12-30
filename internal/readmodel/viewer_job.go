package readmodel

// 访客任务快照读模型：只保留只读访客可见的任务状态字段。
// 任务快照里的 logs/summary/events/message 可能带音乐目录绝对路径和错误详情，
// 与 /api/status 的脱敏口径保持一致；脱敏只在读投影里做一次。

import "github.com/fanyan1026/MusicLibDoc/internal/model"

type ViewerJobSnapshotView struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Status   string `json:"status"`
	Progress int    `json:"progress"`
	Total    int    `json:"total"`
	Elapsed  int    `json:"elapsed"`
	QueuePos *int   `json:"queue_pos,omitempty"`
}

// ViewerJobSnapshot 把任务快照投影为只读访客可见字段，不修改入参。
func ViewerJobSnapshot(raw model.JobSnapshot) ViewerJobSnapshotView {
	out := ViewerJobSnapshotView{
		ID: raw.ID, Kind: raw.Kind, Status: raw.Status,
		Progress: raw.Progress, Total: raw.Total, Elapsed: raw.Elapsed,
	}
	if raw.QueuePos != nil {
		v := *raw.QueuePos
		out.QueuePos = &v
	}
	return out
}

// ViewerJobList 批量为访客脱敏；nil 输入保持 nil，避免 JSON null 变 []。
func ViewerJobList(list []model.JobSnapshot) []ViewerJobSnapshotView {
	if list == nil {
		return nil
	}
	out := make([]ViewerJobSnapshotView, 0, len(list))
	for _, item := range list {
		out = append(out, ViewerJobSnapshot(item))
	}
	return out
}

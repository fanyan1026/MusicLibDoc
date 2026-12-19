package jobs

// 「继续/重新」扫描与全自动：按任务 id 复用启动时保存的原始请求原样重发。
// 不能由前端凭快照拼参数：扫描断点的指纹含 full、全自动的写盘范围含 album_ids，
// 任一参数猜错要么断点失效（从头扫），要么把局部任务放大成整库（误写标签）。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// ResumeJob 重新提交一个已结束的扫描/全自动任务，沿用它的 Request。
// 只对 scan / auto 开放：监听扫描没有独立请求参数，其它任务类型也没有可重放语义。
func ResumeJob(id string) (*Job, error) {
	old := Default.Get(id)
	if old == nil {
		return nil, core.NewAppError("job_not_found", "任务不存在", nil)
	}
	switch old.GetStatus() {
	case "done", "error", "cancelled":
	default:
		return nil, core.NewAppError("job_not_finished", "任务还没结束，等它跑完再继续", nil)
	}
	var req core.Obj
	if old.Request != nil {
		req = core.CloneObj(old.Request)
	} else {
		req = core.Obj{}
	}
	switch old.Kind {
	case "scan":
		j := StartScan(store.LoadDBShared(), boolReq(req, "full", false), old.Title, core.Str(req["bi"]))
		if j == nil {
			return nil, core.NewAppError("job_scan_busy", "已有扫描或整理任务在运行，等它结束后再继续", nil)
		}
		return j, nil
	case "auto":
		j := StartAuto(req, old.Title)
		if j == nil {
			return nil, core.NewAppError("job_auto_busy", "已有扫描或整理任务在运行，等它结束后再继续", nil)
		}
		return j, nil
	}
	return nil, core.NewAppError("job_resume_unsupported", "这个任务类型没有可继续的步骤", nil)
}

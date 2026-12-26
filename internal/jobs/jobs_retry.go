package jobs

// 只重试失败项：从已完成任务保存的原始请求里复制动作/选项，
// 把范围收窄到 summary 中 failed / failed_detail 的曲目或专辑。
// 不重跑整批，避免成功项被重复写一遍。

import (
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// failedIDs 从任务摘要提取失败曲目/专辑 ID。新任务带不截断的 failed_ids；
// 旧任务没有该字段时回退到 failed 明细（最多 1000 条，兼容历史摘要）。
func failedIDs(sum model.NoteParams) (tracks []string, albums []string) {
	seenT := map[string]bool{}
	seenA := map[string]bool{}
	add := func(dst *[]string, seen map[string]bool, id string) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		*dst = append(*dst, id)
	}
	switch ids := sum["failed_ids"].(type) {
	case []string:
		for _, id := range ids {
			add(&tracks, seenT, id)
		}
	case []interface{}:
		for _, id := range ids {
			add(&tracks, seenT, core.Str(id))
		}
	}
	if len(tracks) == 0 {
		switch rows := sum["failed"].(type) {
		case []interface{}:
			for _, row := range rows {
				if m, ok := noteRow(row); ok {
					add(&tracks, seenT, core.Str(m["id"]))
				}
			}
		case []map[string]any:
			for _, m := range rows {
				add(&tracks, seenT, core.Str(m["id"]))
			}
		case []model.NoteParams:
			for _, m := range rows {
				add(&tracks, seenT, core.Str(m["id"]))
			}
		}
	}
	switch detail := sum["failed_detail"].(type) {
	case map[string]any:
		for id := range detail {
			add(&albums, seenA, id)
		}
	case model.NoteParams:
		for id := range detail {
			add(&albums, seenA, id)
		}
	case map[string]string:
		for id := range detail {
			add(&albums, seenA, id)
		}
	}
	return tracks, albums
}

// RetryFailedJob 按任务类型重新提交失败项。目前覆盖 fix / download / resolve；
// 其他任务没有稳定的逐项失败明细，直接提示不支持，避免误重跑全库。
func (m *Manager) RetryFailedJob(id string) (*Job, error) {
	old := m.Get(id)
	if old == nil {
		return nil, core.NewAppError("job_not_found", "任务不存在", nil)
	}
	switch old.GetStatus() {
	case "done", "error", "cancelled":
	default:
		return nil, core.NewAppError("job_not_finished", "任务还没结束，不能重试", nil)
	}
	if old.Request == nil {
		return nil, core.NewAppError("job_request_missing", "这个任务没有保存原始参数，无法安全重试", nil)
	}
	// Snapshot 在任务锁内深拷贝 Summary；不能直接读 old.Summary——任务刚置 done、
	// 收尾阶段 recordSourceStats 仍可能在锁内写同一个 map，并发遍历会触发 fatal。
	snap := old.Snapshot()
	tracks, albums := failedIDs(snap.Summary)
	if old.Kind == "fix" || old.Kind == "download" {
		if len(tracks) == 0 {
			return nil, core.NewAppError("job_no_failed_tracks", "这个任务没有可重试的失败曲目", nil)
		}
		// 不再强制 dry_run=false：原任务是预览（默认 dry_run=true）时，
		// 「重试失败项」也必须是预览，否则点一下重试就会直接把磁盘写掉。
		if old.Kind == "fix" {
			req := fixRequestFromRaw(old.Request)
			req.IDs = append([]string(nil), tracks...)
			req.HasIDs = true
			// 修复槽位（FixJobBusy）保证同一时刻只有一个修复任务写盘；
			// StartFix 抢不到槽位会返回 nil，这里转成明确错误提示。
			j := m.StartFix(req, "重试失败项")
			if j == nil {
				return nil, core.NewAppError("job_fix_busy", "已有修复任务正在进行，请等它结束后再重试失败项", nil)
			}
			return j, nil
		}
		req := downloadRequestFromRaw(old.Request)
		req.IDs = append([]string(nil), tracks...)
		req.HasIDs = true
		req.AlbumIDs = nil
		req.OverwriteIDs = nil
		// 预览下载是 mode=selected + overwrite_ids；把 overwrite_ids 删掉后
		// 已有 .lrc 的失败项会被「未勾选覆盖」规则整批跳过，任务照样 done、
		// downloaded=0，用户以为重试成功了。这里把本次失败项作为覆盖名单。
		if req.normalizedMode() == "selected" {
			req.OverwriteIDs = append([]string(nil), tracks...)
		}
		j := m.StartDownload(req, "重试失败项")
		if j == nil {
			return nil, core.NewAppError("job_download_busy", "已有下载任务在进行，请等待完成后再重试", nil)
		}
		return j, nil
	}
	if old.Kind == "resolve" {
		return m.retryResolve(old, albums)
	}
	return nil, core.NewAppError("job_retry_unsupported", "当前任务类型不支持失败项重试", nil)
}

func (m *Manager) ResumeJob(id string) (*Job, error) {
	old := m.Get(id)
	if old == nil {
		return nil, core.NewAppError("job_not_found", "任务不存在", nil)
	}
	switch old.GetStatus() {
	case "done", "error", "cancelled":
	default:
		return nil, core.NewAppError("job_not_finished", "任务还没结束，等它跑完再继续", nil)
	}
	var req RequestParams
	if old.Request != nil {
		req = core.CloneObj(old.Request)
	} else {
		req = RequestParams{}
	}
	switch old.Kind {
	case "scan":
		j := m.StartScanWithRecovery(boolReq(req, "full", false), boolReq(req, "force", false), boolReq(req, "force_recovery", false), old.Title, core.Str(req["bi"]))
		if j == nil {
			return nil, core.NewAppError("job_scan_busy", "已有扫描或整理任务在运行，等它结束后再继续", nil)
		}
		return j, nil
	case "auto":
		j := m.StartAuto(autoRequestFromRaw(req), old.Title)
		if j == nil {
			return nil, core.NewAppError("job_auto_busy", "已有扫描或整理任务在运行，等它结束后再继续", nil)
		}
		return j, nil
	}
	return nil, core.NewAppError("job_resume_unsupported", "这个任务类型没有可继续的步骤", nil)
}

// retryResolve 重提专辑匹配的失败项。StartResolve 现在也有入队上限，
// 达到上限时必须转成明确错误，不能返回 (nil,nil) 让 HTTP 层解引用空任务。
func (m *Manager) retryResolve(old *Job, albums []string) (*Job, error) {
	if len(albums) == 0 {
		return nil, core.NewAppError("job_no_failed_albums", "这个任务没有可重试的失败专辑", nil)
	}
	req := ResolveRequest{
		AlbumIDs: albums,
		Force:    boolReq(old.Request, "force", false),
	}
	j := m.StartResolve(req, "重试失败项")
	if j == nil {
		return nil, core.NewAppError("job_resolve_busy", "专辑匹配排队过多，请稍后再重试失败项", nil)
	}
	return j, nil
}

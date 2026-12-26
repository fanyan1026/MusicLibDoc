package jobs

import (
	"fmt"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// ScanDiag 是某次扫描任务的诊断快照。任务 summary 里的 skipped_dirs 被截断到
// 200 条（避免 /api/jobs 每秒轮询的 JSON 被几千条路径撑爆），被截断的部分
// 只在这里保留，供 /api/scan/skipped?job_id= 下载完整清单。
//
// 按任务 id 保存而不是只留「最近一次」：手动扫描完成后自动整理可能立刻启动，
// 全局单份会被自动任务覆盖，任务条上的下载链接就会拿到另一批路径。
type ScanDiag struct {
	At         time.Time
	JobID      string
	Title      string
	Skipped    []string
	EmptyRoots []string
	BadRoots   []string
}

// scanDiagKeep 是保留的任务数上限。任务队列本身只留 60 条，这里留 30 份
// 完整路径清单足够覆盖界面上还能看到的已完成任务，同时避免进程内存无上限。
const scanDiagKeep = 30

var (
	scanDiagMu    sync.Mutex
	scanDiags     = map[string]*ScanDiag{}
	scanDiagOrder []string
)

// SaveScanDiag 覆盖该任务的诊断快照。jobID 不能为空：无 id 的全局快照会
// 让不同任务的下载链接互相串数据。
func SaveScanDiag(jobID, title string, skipped, emptyRoots, badRoots []string) {
	if jobID == "" {
		return
	}
	d := &ScanDiag{
		At:         time.Now(),
		JobID:      jobID,
		Title:      title,
		Skipped:    append([]string(nil), skipped...),
		EmptyRoots: append([]string(nil), emptyRoots...),
		BadRoots:   append([]string(nil), badRoots...),
	}
	scanDiagMu.Lock()
	defer scanDiagMu.Unlock()
	scanDiags[jobID] = d
	// 同一任务重复写入（例如失败重试复用 id）时先摘掉旧位置：order 里留重复 id
	// 会让淘汰逻辑把仍然有效的最新快照一起删掉。
	kept := scanDiagOrder[:0]
	for _, id := range scanDiagOrder {
		if id != jobID {
			kept = append(kept, id)
		}
	}
	scanDiagOrder = append(kept, jobID)
	if len(scanDiagOrder) > scanDiagKeep {
		cut := len(scanDiagOrder) - scanDiagKeep
		for _, old := range scanDiagOrder[:cut] {
			delete(scanDiags, old)
		}
		scanDiagOrder = append([]string(nil), scanDiagOrder[cut:]...)
	}
}

// LastScanDiag 按任务 id 返回诊断快照副本；任务没写过或已被保留上限淘汰时返回 nil。
func LastScanDiag(jobID string) *ScanDiag {
	scanDiagMu.Lock()
	defer scanDiagMu.Unlock()
	src := scanDiags[jobID]
	if src == nil {
		return nil
	}
	d := *src
	d.Skipped = append([]string(nil), src.Skipped...)
	d.EmptyRoots = append([]string(nil), src.EmptyRoots...)
	d.BadRoots = append([]string(nil), src.BadRoots...)
	return &d
}

// reportRecoveryBlocked 记录“完整扫描不完整、损坏保护未解除”：把坏路径清单
// 写进 summary/诊断文件，并留下明确错误码，供前端展示清单与二次确认入口。
func (r *scanRun) reportRecoveryBlocked(saveErr error) {
	skipped := r.res.SkippedDirs
	params := model.NoteParams{"skipped": len(skipped), "bad_roots": len(r.res.BadRoots)}
	r.j.LogP("error", fmt.Sprintf("本次完整扫描不完整（跳过/读取失败目录 %d 个），未解除曲库损坏保护；确认坏路径清单后可强制恢复", len(skipped)),
		"scan_recovery_blocked", params)
	r.j.SetSummary(model.NoteParams{
		"warning": "完整扫描不完整，曲库损坏保护未解除", "recovery_blocked": true, "force_recovery_required": true,
		"error": saveErr.Error(), "full": r.full,
		"skipped_count": r.skippedCount, "skipped_dirs": capSkippedDirs(skipped),
		"skipped_dirs_total": len(skipped), "empty_roots": r.emptyRoots, "bad_roots": r.res.BadRoots,
	})
	r.j.SetStageC("失败", "完整扫描不完整，曲库损坏保护未解除", "scan_recovery_blocked", params)
	SaveScanDiag(r.j.ID, r.j.Title, skipped, r.emptyRoots, r.res.BadRoots)
	r.j.EmitEvent(EventStage, "scan_recovery_blocked", "完整扫描不完整，曲库损坏保护未解除", params)
	r.j.SetStatus("error")
}

// ScanDiagBrief 是设置页诊断清单的一行摘要，不包含完整路径。
type ScanDiagBrief struct {
	JobID      string `json:"job_id"`
	Title      string `json:"title"`
	At         int64  `json:"at"`
	Skipped    int    `json:"skipped"`
	EmptyRoots int    `json:"empty_roots"`
	BadRoots   int    `json:"bad_roots"`
}

// RecentScanDiags 返回最近可下载的诊断快照（新的在前），只带列表需要的轻量字段，
// 不把完整路径塞进设置页轮询的 JSON。默认取 20 个，最多 scanDiagKeep 个。
func RecentScanDiags(limit int) []ScanDiagBrief {
	if limit <= 0 || limit > scanDiagKeep {
		limit = 20
	}
	scanDiagMu.Lock()
	defer scanDiagMu.Unlock()
	out := make([]ScanDiagBrief, 0, limit)
	for i := len(scanDiagOrder) - 1; i >= 0 && len(out) < limit; i-- {
		d := scanDiags[scanDiagOrder[i]]
		if d == nil {
			continue
		}
		out = append(out, ScanDiagBrief{
			JobID: d.JobID, Title: d.Title, At: d.At.Unix(),
			Skipped: len(d.Skipped), EmptyRoots: len(d.EmptyRoots), BadRoots: len(d.BadRoots),
		})
	}
	return out
}

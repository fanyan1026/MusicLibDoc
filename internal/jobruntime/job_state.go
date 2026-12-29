package jobruntime

import (
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// JobState 是后台任务对外快照与运行状态机使用的持久化状态载体。
// 锁、任务闭包、取消上下文和槽位凭证仍由 jobs.Job 持有；本类型只保存
// 会被 /api/jobs 输出或“继续/重试”读取的数据字段，便于在运行时包内
// 统一测试与演进状态模型。
//
// 字段使用导出名以便 jobs 包通过嵌入字段直接读写（j.Status 等），
// 并发访问仍由 jobs.Job.mu 串行化。
type JobState struct {
	Status        string // queued / running / cancelling / done / error / cancelled
	Epoch         uint64
	Stage         string
	Message       string
	MessageCode   string
	MessageParams model.NoteParams
	Progress      int
	Total         int
	Logs          []model.JobLog
	LiveItems     []model.LiveItem
	Events        []model.JobEvent
	EventSeq      int
	LogSeq        int
	Summary       model.NoteParams
	Started       time.Time
	Ended         time.Time
	QPos          int
	Cancel        bool
	LastBeat      time.Time
	AbortMsg      string
}

// Terminal 报告当前载体是否处于终态。
func (s *JobState) Terminal() bool {
	return s != nil && State(s.Status).Terminal()
}

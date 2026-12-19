package jobs

// 任务队列：扫描 / 修复 / 下载 / 核对 / 全自动。
// 前端靠 /api/jobs 轮询进度，所以字段（status/stage/progress/total/logs/summary）要与前端对齐。

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// Logf 由 bootstrap 注入，jobs 包不直接依赖 main 的日志实现。
var Logf = func(level, msg string) {}

type Job struct {
	ID    string
	Title string
	// TitleCode / TitleParams 是 Title 的结构化版本：标题里带计数（「自动刮削
	// （N 首）」）时前端按 @job/<code> 翻译，不再依赖中文原文查表。
	TitleCode   string
	TitleParams core.Obj
	Kind        string
	Status      string // queued / running / cancelling / done / error / cancelled
	Stage       string
	Message     string
	// MessageCode / MessageParams 是 Message 的结构化版本，供前端本地化。
	MessageCode   string
	MessageParams core.Obj
	Progress      int
	Total         int
	Logs          []core.Obj
	// LiveItems 保存匹配任务最近命中的专辑摘要，供前端在任务运行中静默刷新列表。
	// 只保留最近若干条，完整结果仍在任务结束后的 Summary / 曲库刷新里。
	LiveItems []core.Obj
	// Events / EventSeq 是任务的结构化事件流：逐项结果（done/skipped/failed）
	// 与少量阶段级汇总，seq 单调递增供客户端按 ?after=N 增量拉取。
	// 只保留最近 maxJobEvents 条，完整结果仍在 Summary 里。
	Events   []core.Obj
	EventSeq int
	Summary  core.Obj
	// Request 保存启动任务时的原始请求，供“只重试失败项”复用同样的动作/选项。
	// 不放进 Snapshot，避免把内部参数和路径暴露给前端日志。
	Request  core.Obj
	Started  time.Time
	Ended    time.Time
	QPos     int
	mu       sync.Mutex
	cancel   bool
	lastBeat time.Time
	abortMsg string
	// finishOnce 保证看门狗与正常结束只有一方做清理/调度下一任务。
	finishOnce sync.Once
	finished   atomic.Bool
	// finishCh 在任务收尾时关闭，看门狗用它立即退出，不必等下一个 30 秒 tick。
	// 测试手工构造的 Job 可能为 nil，看门狗仍需兼容（退回轮询 finished）。
	finishCh chan struct{}
	// 任务是否持有全自动/扫描槽位；排队任务被取消时需要据此释放，避免误清
	// 别的任务持有的槽位。NewJob 会先把指针放进任务表，列表接口可能立刻
	// 暴露 ID 并触发取消，因此这两个标记必须用原子读写，不能是裸 bool。
	HoldsAutoSlot     atomic.Bool
	HoldsScanSlot     atomic.Bool
	HoldsDownloadSlot atomic.Bool
	HoldsFixSlot      atomic.Bool
	// CUE 与地区识别有各自独立的运行标志（不是槽位），排队期间被取消也必须在
	// ReleaseQueuedSlots 里一并释放，否则同类功能会一直 409 到重启。
	HoldsCueSlot    atomic.Bool
	HoldsRegionSlot atomic.Bool
	// HoldsLosslessSlot 对应「真假无损检测」：它只读音频、只写曲目上的判定字段，
	// 但会把整库文件过一遍 IO，同时持有扫描槽位，避免扫描在它写库期间重建记录。
	HoldsLosslessSlot atomic.Bool
	slotsReleased     atomic.Bool
	// owner 是提交该任务的 Manager，收尾时按它释放槽位、调度下一任务。
	// 不能靠包级 Default：测试与多实例场景会把 Default 整个换掉，异步 finish
	// 再去读 Default 就是数据竞争（go test -race 会在 cleanup 处报冲突）。
	owner *Manager
	// ctx / stop 让任务可以中断在途的歌词源 HTTP 请求；stop 在取消或结束时调用。
	ctx  context.Context
	stop context.CancelFunc
	Run  func(j *Job)
}

// Context 返回该任务的取消上下文；任务内发起的网络请求据此及时退出。
func (j *Job) Context() context.Context {
	if j.ctx == nil {
		return context.Background()
	}
	return j.ctx
}

// setRun / getRun / clearRun 统一管理任务闭包的读写。闭包会捕获整个任务
// 上下文（扫描任务里是启动快照 + 新曲库的整份深拷贝），结束后必须由
// Manager.finish 调 clearRun 摘掉，否则历史任务表会一直钉住这些大对象。
func (j *Job) setRun(fn func(j *Job)) {
	j.mu.Lock()
	j.Run = fn
	j.mu.Unlock()
}

func (j *Job) getRun() func(j *Job) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.Run
}

// finalStatusLocked 按取消/异常落终态，调用方必须已持有 j.mu。
func (j *Job) finalStatusLocked() {
	switch {
	case j.abortMsg != "":
		j.Status = "error"
	case j.cancel:
		j.Status = "cancelled"
	}
}

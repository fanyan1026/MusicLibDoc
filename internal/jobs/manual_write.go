package jobs

// 手动写入任务的扫描槽位租约：整理/自动任务或扫描运行期间，手动改标签、撤销
// 入库、移动路径等入口必须等待或拒绝，避免在任务搬文件时写同一路径。
// 租约生命周期、心跳与有效性检查集中在任务运行时，HTTP/app 层不再各自操作槽位。

import (
	"context"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

const manualWriteSlotOwner = "manual-write"

// ManualWriteError 是获取手动写入租约失败的稳定错误信息（由 HTTP 层映射成响应）。
type ManualWriteError struct {
	Status  int
	Code    string
	Message string
}

// ManualWriteLease 是一次手动写入持有的扫描槽位租约；零值表示未占用（dry_run）。
type ManualWriteLease struct {
	token    uint64
	acquired bool
}

// Valid 报告租约是否仍归本次写入所有；未占用的零值租约视为有效（dry_run 不写盘）。
func (l ManualWriteLease) Valid() bool {
	if !l.acquired {
		return true
	}
	if l.token == 0 {
		return false
	}
	return ScanSlotLeaseValid(manualWriteSlotOwner, l.token)
}

// Alive 返回逐首写入使用的租约检查与进度上报回调；未占用的租约返回 nil。
// 每次检查通过都算一次进展，刷新心跳的无进展计时，慢盘上的长批次因此不会被总时长截断。
func (l ManualWriteLease) Alive() func() bool {
	if !l.acquired {
		return nil
	}
	token := l.token
	return func() bool {
		if token == 0 || !ScanSlotLeaseValid(manualWriteSlotOwner, token) {
			return false
		}
		TouchScanSlotHeartbeat(token)
		return true
	}
}

// Release 释放租约；重复调用是安全的。
func (l *ManualWriteLease) Release() {
	if l == nil || !l.acquired || l.token == 0 {
		return
	}
	ReleaseScanSlot(manualWriteSlotOwner, l.token)
	l.token = 0
}

// OrganizeBusy 报告是否有整理或全自动整理任务正在运行。
func (m *Manager) OrganizeBusy() bool {
	return m.ActiveByKind("organize") != nil || m.ActiveByKind("auto") != nil
}

// BeginManualWrite 获取手动写入槽位：先拒绝整理中的任务，再在 wait 内轮询抢槽位，
// 抢到后启动心跳续租。等待超时或客户端取消返回稳定错误码，不无限挂住请求。
func (m *Manager) BeginManualWrite(ctx context.Context, wait, poll time.Duration) (ManualWriteLease, *ManualWriteError) {
	if m.OrganizeBusy() {
		return ManualWriteLease{}, &ManualWriteError{
			Status: 409, Code: "organize_busy", Message: "整理或全自动整理任务进行中，请等它结束后再试",
		}
	}
	if poll <= 0 {
		poll = 100 * time.Millisecond
	}
	deadline := time.Now().Add(wait)
	for {
		if token, ok := ClaimScanSlot(manualWriteSlotOwner); ok {
			// 写标签等长请求可能超过 45 分钟 TTL；持续续租，释放时停止心跳。
			StartScanSlotHeartbeat(manualWriteSlotOwner, token)
			return ManualWriteLease{token: token, acquired: true}, nil
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return ManualWriteLease{}, manualWriteBusyError(409)
		}
		waitFor := poll
		if waitFor > remaining {
			waitFor = remaining
		}
		timer := time.NewTimer(waitFor)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ManualWriteLease{}, manualWriteBusyError(408)
		case <-timer.C:
		}
	}
}

func manualWriteBusyError(status int) *ManualWriteError {
	return &ManualWriteError{
		Status: status, Code: "manual_write_busy", Message: "扫描、整理或其他写入任务进行中，请等它结束后再试",
	}
}

// ManualWriteLeaseExpiredError 是租约失效/被接管时的稳定错误信息。
func ManualWriteLeaseExpiredError() *ManualWriteError {
	return &ManualWriteError{
		Status: 409, Code: "manual_write_lease_expired", Message: core.ManualWriteLeaseMsg,
	}
}

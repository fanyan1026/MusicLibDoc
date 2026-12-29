package httpapi

// 手动写入路径（单条入库、撤销、改路径、改标签）共用的扫描槽位互斥。
// 扫描/整理任务运行期间这些入口必须等待或拒绝，否则会在任务移动文件的同时
// 搬走/改写同一路径，产生覆盖或错位。等待上限 5 秒，避免慢任务把请求挂死。

import (
	"net/http"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
)

var manualWriteSlotWait = 5 * time.Second

const manualWriteSlotPoll = 100 * time.Millisecond

func (s *Server) beginManualWrite(w http.ResponseWriter, r *http.Request) (uint64, bool) {
	token, err := s.beginManualWriteError(r)
	if err != nil {
		httpkit.WriteHandlerError(w, err)
		return 0, false
	}
	return token, true
}

// beginManualWriteError 是返回值式 handler 共用的槽位获取入口：等待超时与
// 客户端取消都返回结构化错误，状态码和错误码与旧包装保持一致。
func (s *Server) beginManualWriteError(r *http.Request) (uint64, error) {
	if err := s.organizeBusyError(); err != nil {
		return 0, err
	}
	deadline := time.Now().Add(manualWriteSlotWait)
	for {
		if token, ok := jobs.ClaimScanSlot("manual-write"); ok {
			// 写标签等长请求可能超过 45 分钟 TTL；持续续租，释放时停止心跳。
			jobs.StartScanSlotHeartbeat("manual-write", token)
			return token, nil
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return 0, manualWriteBusyError(http.StatusConflict)
		}
		wait := manualWriteSlotPoll
		if wait > remaining {
			wait = remaining
		}
		timer := time.NewTimer(wait)
		select {
		case <-r.Context().Done():
			timer.Stop()
			return 0, manualWriteBusyError(http.StatusRequestTimeout)
		case <-timer.C:
		}
	}
}

func manualWriteBusyError(status int) *httpkit.HandlerError {
	return httpkit.NewHandlerError(status, "manual_write_busy", "扫描、整理或其他写入任务进行中，请等它结束后再试", nil)
}

// manualWriteLeaseOK 在真正改写文件/曲库前确认槽位租约仍归本次请求所有；
// 超时被心跳回收或被其它任务接管后必须中止，不能继续落盘覆盖。
func manualWriteLeaseOK(w http.ResponseWriter, token uint64) bool {
	if err := manualWriteLeaseError(token); err != nil {
		httpkit.WriteHandlerError(w, err)
		return false
	}
	return true
}

// manualWriteLeaseError 是租约校验的返回值式入口，旧包装与迁移后的 handler
// 共用同一份状态码、错误码和提示文案。
func manualWriteLeaseError(token uint64) *httpkit.HandlerError {
	if jobs.ScanSlotLeaseValid("manual-write", token) {
		return nil
	}
	return httpkit.NewHandlerError(http.StatusConflict, "manual_write_lease_expired", core.ManualWriteLeaseMsg, nil)
}

// manualWriteAlive 返回逐首写入使用的租约检查与进度上报回调；dry_run 不占槽位返回 nil。
// 每次检查通过都算一次进展，刷新心跳的无进展计时，慢盘上的长批次因此不会被总时长截断。
func manualWriteAlive(dryRun bool, token uint64) func() bool {
	if dryRun {
		return nil
	}
	return func() bool {
		if !jobs.ScanSlotLeaseValid("manual-write", token) {
			return false
		}
		jobs.TouchScanSlotHeartbeat(token)
		return true
	}
}

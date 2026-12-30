package httpapi

// 手动写入路径（单条入库、撤销、改路径、改标签）共用的扫描槽位互斥。
// 槽位获取、心跳与租约生命周期在 internal/jobs；这里只把失败映射成 HTTP 错误。

import (
	"net/http"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
)

var manualWriteSlotWait = 5 * time.Second

const manualWriteSlotPoll = 100 * time.Millisecond

// beginManualWriteError 是返回值式 handler 共用的槽位获取入口：等待超时与
// 客户端取消都返回结构化错误，状态码和错误码与旧写回入口保持一致。
func (s *Server) beginManualWriteError(r *http.Request) (jobs.ManualWriteLease, error) {
	lease, fail := s.manager().BeginManualWrite(r.Context(), manualWriteSlotWait, manualWriteSlotPoll)
	if fail != nil {
		return jobs.ManualWriteLease{}, httpkit.NewHandlerError(fail.Status, fail.Code, fail.Message, nil)
	}
	return lease, nil
}

// manualWriteLeaseError 在真正改写文件/曲库前确认槽位租约仍归本次请求所有；
// 超时被心跳回收或被其它任务接管后必须中止，不能继续落盘覆盖。
func manualWriteLeaseError(lease jobs.ManualWriteLease) *httpkit.HandlerError {
	if lease.Valid() {
		return nil
	}
	fail := jobs.ManualWriteLeaseExpiredError()
	return httpkit.NewHandlerError(fail.Status, fail.Code, fail.Message, nil)
}

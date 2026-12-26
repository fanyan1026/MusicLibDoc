package httpapi

// 手动写入路径（单条入库、撤销、改路径、改标签）共用的扫描槽位互斥。
// 扫描/整理任务运行期间这些入口必须等待或拒绝，否则会在任务移动文件的同时
// 搬走/改写同一路径，产生覆盖或错位。等待上限 5 秒，避免慢任务把请求挂死。

import (
	"net/http"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
)

var manualWriteSlotWait = 5 * time.Second

const manualWriteSlotPoll = 100 * time.Millisecond

func (s *Server) beginManualWrite(w http.ResponseWriter, r *http.Request) (uint64, bool) {
	if s.rejectOrganizeBusy(w) {
		return 0, false
	}
	deadline := time.Now().Add(manualWriteSlotWait)
	for {
		if token, ok := jobs.ClaimScanSlot("manual-write"); ok {
			// 写标签等长请求可能超过 45 分钟 TTL；持续续租，释放时停止心跳。
			jobs.StartScanSlotHeartbeat("manual-write", token)
			return token, true
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			WriteErrC(w, http.StatusConflict, "manual_write_busy", "扫描、整理或其他写入任务进行中，请等它结束后再试", nil)
			return 0, false
		}
		wait := manualWriteSlotPoll
		if wait > remaining {
			wait = remaining
		}
		timer := time.NewTimer(wait)
		select {
		case <-r.Context().Done():
			timer.Stop()
			return 0, false
		case <-timer.C:
		}
	}
}

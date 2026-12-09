package httpapi

import (
	"net/http"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// handleRebuild 处理「库结构变了 → 重建」。
//
// 手动把整张专辑搬走或改名之后，账本和体检结果里的路径全部作废。
// 这里一次做完：清账本 → 作废体检 → 全量扫描 → 扫描完自动体检。
func handleRebuild(w http.ResponseWriter, r *http.Request) {
	if !RequireWrite(w, r) {
		return
	}
	if _, ok := ReadBodyOrReject(w, r); !ok {
		return
	}
	if jobs.Default.ActiveByKind("scan") != nil || jobs.Default.ActiveByKind("pathcheck") != nil {
		WriteErr(w, 409, "扫描或体检正在进行，等它完成后再重建")
		return
	}
	j, rep := jobs.StartRebuild(store.LoadDBShared(), true, "")
	if j == nil {
		// 槽位抢不到时账本和体检缓存都还没动过，可以放心让用户稍后重试。
		WriteErr(w, 409, "已有扫描/整理/全自动任务在占用扫描槽位，等它完成后再重建（本次未清空入库账本）")
		return
	}
	resp := core.Obj{
		"ok":             true,
		"job":            j.Snapshot(),
		"ledger_cleared": rep.LedgerCleared,
	}
	if rep.Deferred {
		resp["ledger_deferred"] = true
		resp["ledger_note"] = "入库账本与体检缓存改为扫描成功后清空：扫描失败或被取消时会原样保留"
	}
	if rep.LedgerError != "" {
		resp["ledger_warning"] = "入库账本没有落盘（内存已清空，重启后旧记录会复活）：" + rep.LedgerError
	}
	WriteJSON(w, 200, resp)
}

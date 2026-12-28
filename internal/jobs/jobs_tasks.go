package jobs

import "github.com/fanyan1026/MusicLibDoc/internal/core"

// ---------------- 全自动 ----------------

// StartAuto 只做槽位与任务外壳，阶段逻辑在 jobs_auto.go 的各 stage 方法里。
func (m *Manager) StartAuto(req AutoRequest, title string) *Job {
	lease, ok := AutoJobBusy.TryAcquire("auto")
	if !ok {
		return nil
	}
	// 全自动和扫描共用重任务槽位。全自动可能重新扫描、批量写歌词/标签，
	// 不能与扫描或另一个全自动并行。
	scanLease, scanMeta, ok := reserveScanJobSlot()
	if !ok {
		lease.Release()
		return nil
	}
	// 前端启动任务时标题已按当前语言翻译过；后端自动触发的任务只能给中文
	// 兜底，动态标题用 title_code/title_params 让英文界面也能翻。
	titleParams := decodeRawObject(req.TitleParams)
	j := m.newJobEx(core.OrDefault(title, "全自动整理"), "auto", true, func(j *Job) {
		j.addSlotLease(lease)
		attachScanLease(j, scanLease, scanMeta)
		j.TitleCode = req.TitleCode
		j.TitleParams = core.CloneObj(titleParams)
		j.SuppressNotify = req.SuppressNotify
		// 保存原始请求：被取消后「继续整理」要按同样的专辑范围和 full 重发，
		// 否则会退化成整库全自动（下载/修复/写标签全开）。
		j.Request = req.rawRequest()
	})
	// 全自动按 0-100 的百分比上报；不设置 total 会让前端一直按 0% 渲染。
	j.SetTotal(100)
	return m.Submit(j, func(j *Job) {
		a := newAutoRun(j, req)
		defer a.releaseSlots()
		a.prepare()
		defer a.closeConfig()
		if !a.runPipeline() {
			return
		}
		a.finish()
	})
}

func (a *autoRun) runPipeline() bool {
	if a.scoped {
		if !a.loadSelected() {
			return false
		}
	} else if !a.scanStage() {
		return false
	}
	return a.albumStage() && a.instrumentalStage() && a.downloadStage() &&
		a.fixStage() && a.tagStage()
}

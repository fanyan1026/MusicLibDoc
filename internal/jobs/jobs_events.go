package jobs

// 任务事件流：把逐项结果（done/skipped/failed）与少量阶段级汇总变成结构化事件。
// 与 Logs 分工——日志给人读（自由文本 + log_code），事件给程序读（稳定 code +
// 参数 + 单调 seq），前端可以按 ?after=N 增量消费，不必解析中文日志。
//
// 事件只保留最近 maxJobEvents 条：任务结束后的完整结果仍以 Summary 为准，
// 事件流用于「运行中逐条展示/统计」，不承担归档职责。

import (
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// 事件类型：前三类都是逐项结果（带 track_id），stage 是阶段级汇总/告警。
const (
	EventDone    = "done"
	EventSkipped = "skipped"
	EventFailed  = "failed"
	EventStage   = "stage"

	// maxJobEvents 是事件环形缓冲上限。逐项事件比日志行更短，但仍要防止
	// 大库任务把快照撑大（/api/jobs 每秒给所有运行中任务各存一份）。
	maxJobEvents = 200
)

// EmitEvent 记录一条事件。msg 是中文兜底，code 供前端本地化；
// params 里的 detail 由 core.EnsureDetailCode 补 detail_code。
func (j *Job) EmitEvent(kind, code, msg string, params core.Obj) {
	ev := core.Obj{"kind": strings.ToLower(kind)}
	if code != "" {
		ev["code"] = code
	}
	if msg != "" {
		ev["message"] = msg
	}
	if len(params) > 0 {
		ev["params"] = core.CloneObj(params)
	}
	j.emit(ev)
}

// EmitItem 把一条逐项结果行转成事件：行结构与 Summary 里的
// failed/skipped/applied 同源（id/name/action/reason/reason_code/reason_params），
// 保证「任务结束后看到的失败」和「运行中收到的事件」不会互相矛盾。
func (j *Job) EmitItem(kind string, row core.Obj) {
	if row == nil {
		return
	}
	kind = strings.ToLower(kind)
	ev := core.Obj{"kind": kind}
	if id := core.Str(row["id"]); id != "" {
		ev["track_id"] = id
	}
	if name := core.Str(row["name"]); name != "" {
		ev["name"] = name
	}
	if act := core.Str(row["action"]); act != "" {
		ev["action"] = act
	}
	code := core.Str(row["reason_code"])
	if code == "" {
		// 成功/跳过行没有失败原因码，按类型给一个稳定默认码，
		// 前端不用为「没有 code 的事件」写特例。
		switch kind {
		case EventDone:
			code = "item_done"
		case EventSkipped:
			code = "item_skipped"
		default:
			code = "item_failed"
		}
	}
	ev["code"] = code
	if msg := core.Str(row["reason"]); msg != "" {
		ev["message"] = msg
	}
	if p, ok := row["reason_params"].(core.Obj); ok && len(p) > 0 {
		ev["params"] = core.CloneObj(p)
	}
	// 修复/下载的成功行把动作说明放在 details，事件里保留一份，
	// 前端展示成功项时不必再拼 action 标签。
	if v := core.Str(row["details"]); v != "" {
		p, _ := ev["params"].(core.Obj)
		if p == nil {
			p = core.Obj{}
			ev["params"] = p
		}
		p["details"] = v
	}
	j.emit(ev)
}

// emit 补上 seq/时间并追加到环形缓冲。seq 只增不减：缓冲截断后客户端用
// 旧 after 继续拉会直接拿到当前最早一条，不会卡在已被丢弃的序号上。
func (j *Job) emit(ev core.Obj) {
	j.mu.Lock()
	j.EventSeq++
	ev["seq"] = j.EventSeq
	ev["t"] = time.Now().Format("15:04:05")
	j.Events = append(j.Events, ev)
	if len(j.Events) > maxJobEvents {
		j.Events = j.Events[len(j.Events)-maxJobEvents:]
	}
	j.mu.Unlock()
}

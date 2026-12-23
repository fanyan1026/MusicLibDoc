package provider

// 检索诊断：把各平台的失败原因收集成本轮请求内的条目。
import (
	"fmt"
	"strings"
	"sync"
)

// searchDiag 收集本次检索中各平台的失败原因（与 1.8.38 search_all 的 errors 一致）。
// 通过 cfg["_diag"] 传入，只在本轮请求内使用，不会落盘。
type searchDiag struct {
	mu    sync.Mutex
	errs  []string
	items []Obj
}

func diagErr(cfg Obj, src string, err error) {
	if err == nil || cfg == nil {
		return
	}
	msg := err.Error()
	// HTTP 404/204 通常代表「这个平台没有这首歌」，不是故障，别在界面上报错
	if strings.Contains(msg, "HTTP 404") || strings.Contains(msg, "HTTP 204") {
		return
	}
	appendDiag(cfg, src, msg)
}

// diagDetail 记录解析失败、业务 status 异常、空响应等「HTTP 成功但拿不到有效
// 数据」的情况，并保留具体原因，便于区分无版权、风控/坏响应和空内容。
func diagDetail(cfg Obj, src, detail string) {
	if cfg == nil || strings.TrimSpace(detail) == "" {
		return
	}
	appendDiag(cfg, src, detail)
}

func appendDiag(cfg Obj, src, detail string) {
	d, ok := cfg["_diag"].(*searchDiag)
	if !ok || d == nil {
		return
	}
	msg := fmt.Sprintf("%s: %s", src, detail)
	d.mu.Lock()
	d.errs = append(d.errs, msg)
	d.items = append(d.items, Obj{
		"error_code":   "provider_unavailable",
		"error_params": map[string]any{"source": src, "detail": detail},
		"error":        msg,
	})
	d.mu.Unlock()
}

// DiagItems 返回带 error_code / error_params 的逐项诊断，供接口 error_items 使用。
func DiagItems(cfg Obj) []Obj {
	out := []Obj{}
	if cfg == nil {
		return out
	}
	d, ok := cfg["_diag"].(*searchDiag)
	if !ok || d == nil {
		return out
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return append(out, d.items...)
}
func DiagList(cfg Obj) []interface{} {
	out := []interface{}{}
	if cfg == nil {
		return out
	}
	d, ok := cfg["_diag"].(*searchDiag)
	if !ok || d == nil {
		return out
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, e := range d.errs {
		out = append(out, e)
	}
	return out
}

// DiagSnapshotAndClear 一次性取走本轮诊断的纯文本列表和结构化明细，并清掉
// cfg["_diag"]。DiagItems 依赖 _diag，必须在 delete 之前取；把顺序固定在
// 这里，调用方就不会再出现「先删 _diag、error_items 恒空」的回归。
func DiagSnapshotAndClear(cfg Obj) ([]interface{}, []Obj) {
	errors := DiagList(cfg)
	items := DiagItems(cfg)
	if cfg != nil {
		delete(cfg, "_diag")
	}
	return errors, items
}

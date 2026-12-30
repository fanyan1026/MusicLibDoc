package app

// 封面缓存手动清理与状态查询用例。
// 扫描槽位租约、曲库损坏标志与底层 GC 由调用方以窄回调注入，避免 app 直接依赖任务层。

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/playback"
)

// HTTP 层里的等待窗口：缓存维护长轮询。
const (
	coverGCStatusWait = 20 * time.Second
	coverGCStatusPoll = 200 * time.Millisecond
)

// CoverGCStatusResponse 是封面缓存维护状态响应。
type CoverGCStatusResponse struct {
	JobBusy bool `json:"job_busy"`
}

// CoverGCResponse 是手动封面缓存清理响应，字段与旧 JSON 协议一致。
type CoverGCResponse struct {
	OK            bool             `json:"ok"`
	Removed       int              `json:"removed"`
	Failed        int              `json:"failed"`
	StatFailed    int              `json:"stat_failed"`
	Bytes         int64            `json:"bytes"`
	Message       string           `json:"message"`
	MessageCode   string           `json:"message_code"`
	MessageParams model.NoteParams `json:"message_params"`
}

// CoverStoreGCRunner 是手动封面 GC 的签名，测试可替换验证租约中止路径。
type CoverStoreGCRunner func(force bool, abort ...func() bool) (freed int64, removed, failed, statFailed int)

// CoverGCDeps 是封面缓存清理所需的窄依赖。
type CoverGCDeps struct {
	ClaimSlot   func(owner string) (uint64, bool)
	ReleaseSlot func(owner string, token uint64)
	RenewSlot   func(owner string, token uint64) bool
	LeaseValid  func(owner string, token uint64) bool
	DBCorrupt   func() bool
	RunGC       CoverStoreGCRunner
	SlotHeld    func() bool
}

// CoverGC 在确认无任务占用且曲库未损坏后清理无引用封面缓存。
func (s *MediaService) CoverGC(ctx context.Context, deps CoverGCDeps) (CoverGCResponse, *UseCaseError) {
	if deps.DBCorrupt == nil {
		deps.DBCorrupt = func() bool { return false }
	}
	if deps.ClaimSlot == nil || deps.ReleaseSlot == nil || deps.RenewSlot == nil || deps.LeaseValid == nil || deps.RunGC == nil {
		return CoverGCResponse{}, &UseCaseError{Status: http.StatusInternalServerError, Code: "cover_gc_deps_missing", Message: "封面清理组件未装配"}
	}
	token, ok := deps.ClaimSlot("cover-gc")
	if !ok {
		return CoverGCResponse{}, &UseCaseError{Status: http.StatusConflict, Code: "cover_gc_busy", Message: "扫描、修复或整理任务进行中，请等任务结束后再清理封面缓存"}
	}
	// 走与扫描/整理统一的带 TTL lease：迟到释放不会清掉新持有者，卡死时由租约
	// 清理回收槽位，避免封面 GC 永久卡住扫描入口。
	defer deps.ReleaseSlot("cover-gc", token)
	// 曲库损坏时底层 GC 会直接返回 0（宁可不清也不能删空缓存）。必须在接口层
	// 说清楚是「跳过」而不是「没有可清理的文件」，否则用户只会看到清 0 个。
	if deps.DBCorrupt() {
		return CoverGCResponse{}, &UseCaseError{Status: http.StatusConflict, Code: "cover_gc_db_corrupt", Message: "曲库文件损坏，已跳过清理：请先修复曲库或恢复备份，否则无法判断哪些封面仍被引用"}
	}
	// 手动清理可能在大库/慢存储上跑很久：删除前通过 abort 回调续租，既避免正常
	// 长任务被 TTL 误回收，也在租约被回收或客户端断开时立即停止继续删文件。
	freed, removed, failed, statFailed, aborted := runCoverStoreGCWithLease(token, ctx, deps, deps.RunGC)
	if aborted {
		if ctx != nil && ctx.Err() != nil {
			return CoverGCResponse{}, &UseCaseError{Status: 0, Code: "request_aborted", Message: "请求已取消"}
		}
		return CoverGCResponse{}, &UseCaseError{Status: http.StatusConflict, Code: "cover_gc_lease_expired", Message: "清理过程中扫描槽位租约已失效，已提前停止删除，请重新执行清理"}
	}
	msg := fmt.Sprintf("已清理 %d 个未引用的封面缓存，释放 %s", removed, playback.HumanBytes(freed))
	if failed > 0 {
		msg += fmt.Sprintf("；另有 %d 个删除失败（文件被占用或缓存目录不可写），详见日志", failed)
	}
	if statFailed > 0 {
		msg += fmt.Sprintf("；另有 %d 个文件或目录无法检查（权限或 IO 异常），详见日志", statFailed)
	}
	code := "cover_gc_done"
	if failed > 0 || statFailed > 0 {
		code = "cover_gc_done_warn"
	}
	return CoverGCResponse{OK: true, Removed: removed, Failed: failed,
		StatFailed: statFailed, Bytes: freed, Message: msg,
		MessageCode: code,
		MessageParams: model.NoteParams{"removed": removed, "size": playback.HumanBytes(freed),
			"failed": failed, "stat_failed": statFailed}}, nil
}

// runCoverStoreGCWithLease 用扫描槽位 lease 驱动封面 GC：每次删除前 abort 先续租，
// lease 失效（或请求已取消）就返回 true 让底层立刻停止删除；返回值 aborted 表示
// 本轮是否因租约失效/请求取消提前收手。
func runCoverStoreGCWithLease(token uint64, ctx context.Context, deps CoverGCDeps, gc CoverStoreGCRunner) (freed int64, removed, failed, statFailed int, aborted bool) {
	abort := func() bool {
		if ctx != nil && ctx.Err() != nil {
			return true
		}
		return !deps.RenewSlot("cover-gc", token)
	}
	freed, removed, failed, statFailed = gc(true, abort)
	if ctx != nil && ctx.Err() != nil {
		return freed, removed, failed, statFailed, true
	}
	return freed, removed, failed, statFailed, !deps.LeaseValid("cover-gc", token)
}

// CoverGCStatus 返回封面缓存维护状态；wait 时做长轮询，任务结束立即返回（最多挂 20 秒）。
func (s *MediaService) CoverGCStatus(ctx context.Context, wait bool, slotHeld func() bool) CoverGCStatusResponse {
	if slotHeld == nil {
		slotHeld = func() bool { return false }
	}
	if wait {
		deadline := time.Now().Add(coverGCStatusWait)
		for slotHeld() && time.Now().Before(deadline) {
			select {
			case <-ctx.Done():
				// 请求被取消也返回完整 JSON，不能写 200 空正文让客户端 JSON 解析失败；
				// 连接已断时写入失败也无副作用。
				return CoverGCStatusResponse{JobBusy: slotHeld()}
			case <-time.After(coverGCStatusPoll):
			}
		}
	}
	return CoverGCStatusResponse{JobBusy: slotHeld()}
}

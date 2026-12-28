// Package store 负责配置、曲库快照（JSON/SQLite）与日志持久化。
package store

// 操作审计：只追加 JSONL，最多保留最近一批记录。
// 这里不记录请求体，避免把 Cookie、SMTP 密码等敏感字段写进日志；
// 记录动作、目标、操作者、结果状态和简短说明即可。

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
	"github.com/fanyan1026/MusicLibDoc/internal/auditmeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

const (
	auditFileName = "audit.jsonl"
	auditMaxBytes = 4 << 20
)

var (
	auditMu                sync.Mutex
	auditRotateBackoffTill time.Time
)

func auditPath() string {
	return filepath.Join(DataDir(), auditFileName)
}

// AppendAudit 追加一条操作记录。写入失败不影响主操作，只返回错误供调用方记日志。
// action 仍是中文展示文案，actionCode 是给前端判断/本地化用的稳定码；
// 旧记录没有 action_code，读取端按 action 原文兜底。
// ensureAuditTrailingNewline 隔离上一次中断留下的无换行半行，
// 避免新记录被拼到坏行末尾后一起解析失败。
func ensureAuditTrailingNewline(f *os.File) error {
	info, serr := f.Stat()
	if serr != nil || info.Size() == 0 {
		return nil
	}
	var last [1]byte
	if _, rerr := f.ReadAt(last[:], info.Size()-1); rerr != nil || last[0] == '\n' {
		return nil
	}
	_, werr := f.Write([]byte{'\n'})
	return werr
}

// rotateAuditLog 把当前审计文件轮转成 .1（只保留一份历史）。
// 不能先删 .1 再改名：改名失败时旧历史也一起丢了。这里先把 .1 挪到 .prev，
// 新文件改名成功后才删除 .prev；失败则把 .prev 还原回 .1。
func rotateAuditLog(oldPath string) error {
	prev := oldPath + ".prev"
	_ = os.Remove(prev)
	hadOld := false
	if _, err := os.Stat(oldPath); err == nil {
		if err := atomicfs.RenameRetry(oldPath, prev); err != nil {
			return err
		}
		hadOld = true
	}
	if err := atomicfs.RenameRetry(auditPath(), oldPath); err != nil {
		if hadOld {
			_ = atomicfs.RenameRetry(prev, oldPath)
		}
		return err
	}
	if hadOld {
		_ = os.Remove(prev)
	}
	return nil
}

func AppendAudit(action, actionCode, target, user string, status int, detail string) error {
	action = strings.TrimSpace(action)
	actionCode = strings.TrimSpace(actionCode)
	if action == "" || dataPath() == "" {
		return nil
	}
	now := time.Now()
	entry := struct {
		Time       string `json:"time"`
		Unix       int64  `json:"unix"`
		Action     string `json:"action"`
		ActionCode string `json:"action_code,omitempty"`
		Target     string `json:"target"`
		User       string `json:"user"`
		Status     int    `json:"status"`
		Detail     string `json:"detail"`
	}{
		Time: now.Format("2006-01-02 15:04:05"), Unix: now.Unix(),
		Action: action, ActionCode: actionCode, Target: target,
		User: user, Status: status, Detail: detail,
	}
	b, err := json.Marshal(entry)
	if err != nil {
		return err
	}

	auditMu.Lock()
	defer auditMu.Unlock()
	if info, err := os.Stat(auditPath()); err == nil && info.Size() > auditMaxBytes && !now.Before(auditRotateBackoffTill) {
		// 只保留上一份，避免审计文件无限增长。旧文件仍可人工查看。
		// 轮转失败（例如旧文件被占用）时退避一段时间再试，否则每次追加都会
		// 重复失败重命名，且日志里看不到原因。
		oldPath := auditPath() + ".1"
		if rerr := rotateAuditLog(oldPath); rerr != nil {
			auditRotateBackoffTill = now.Add(5 * time.Minute)
			Logf("WARN", "Failed to rotate the audit log; will retry later: "+rerr.Error())
		} else {
			auditRotateBackoffTill = time.Time{}
		}
	}
	f, err := os.OpenFile(auditPath(), os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	// 上一次写入若中断在半行（无换行），直接追加会把新记录拼到坏行末尾被
	// 一起丢弃；先补一个换行把坏行隔离。
	if err := ensureAuditTrailingNewline(f); err != nil {
		return err
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		return err
	}
	// 不逐条 fsync：审计记录属于「有个大概记录就行」的非关键数据，
	// 批量写歌词这类场景每首一个请求，逐条刷盘等于把 4K 随机写放大成慢操作。
	// Close 仍会把数据交给内核（进程正常退出不掉），只有断电才可能丢最近几条。
	return nil
}

// AuditEntry 是一条审计记录的类型化只读视图。raw 保留磁盘上的原始对象，
// 未知字段/旧字段在 JSON 输出时原样带出；已知字段只是便于调用方读取的镜像。
type AuditEntry struct {
	Time       string
	Unix       int64
	Action     string
	ActionCode string
	Target     string
	User       string
	Status     int
	Detail     string
	Extra      map[string]any
	raw        map[string]any
}

func (e AuditEntry) MarshalJSON() ([]byte, error) {
	if e.raw == nil {
		return []byte("null"), nil
	}
	return json.Marshal(e.raw)
}

var auditKnownKeys = map[string]bool{
	"time": true, "unix": true, "action": true, "action_code": true,
	"target": true, "user": true, "status": true, "detail": true,
}

func auditEntryFromObj(o map[string]any) AuditEntry {
	raw := core.CopyObj(o)
	e := AuditEntry{
		Time:       core.Str(raw["time"]),
		Unix:       int64(core.NumOr(raw["unix"], 0)),
		Action:     core.Str(raw["action"]),
		ActionCode: core.Str(raw["action_code"]),
		Target:     core.Str(raw["target"]),
		User:       core.Str(raw["user"]),
		Status:     int(core.NumOr(raw["status"], 0)),
		Detail:     core.Str(raw["detail"]),
		raw:        raw,
	}
	for k, v := range raw {
		if auditKnownKeys[k] {
			continue
		}
		if e.Extra == nil {
			e.Extra = map[string]any{}
		}
		e.Extra[k] = v
	}
	return e
}

// ListAudit 返回最近 limit 条记录，按时间倒序。文件损坏时跳过坏行，
// 不让一条坏记录导致整个历史页打不开。
func ListAudit(limit int) []AuditEntry {
	if limit <= 0 {
		limit = 100
	}
	if dataPath() == "" {
		return []AuditEntry{}
	}
	// 与追加/轮转共用锁：轮转瞬间读取不会看到「旧文件已改名、新文件未建」
	// 之间的空窗口。
	auditMu.Lock()
	defer auditMu.Unlock()
	f, err := os.Open(auditPath())
	if err != nil {
		return []AuditEntry{}
	}
	defer f.Close()

	// 用 bufio.Reader 按行读取，不设单行上限（Scanner 的 1 MiB 上限会让任意
	// 超长行打断整份审计历史）。读取中途出错时保留已解析记录并记 WARN。
	rd := bufio.NewReader(f)
	var all []AuditEntry
	for {
		lineBytes, rerr := rd.ReadBytes('\n')
		line := strings.TrimSpace(string(lineBytes))
		if line != "" {
			var item map[string]any
			if json.Unmarshal([]byte(line), &item) == nil {
				// 旧记录只有中文 action。读取时回填 action_code，前端无需再匹配中文，
				// 历史高风险操作（恢复备份/恢复损坏配置）也能继续高亮。
				if _, ok := item["action_code"]; !ok {
					if code := auditmeta.CodeForLabel(core.Str(item["action"])); code != "" {
						item["action_code"] = code
					}
				}
				all = append(all, auditEntryFromObj(item))
			}
		}
		if rerr != nil {
			if rerr != io.EOF {
				Logf("WARN", "Failed to read the audit log completely; returning parsed entries: "+rerr.Error())
			}
			break
		}
	}
	if len(all) > limit {
		all = all[len(all)-limit:]
	}
	for i, j := 0, len(all)-1; i < j; i, j = i+1, j-1 {
		all[i], all[j] = all[j], all[i]
	}
	return all
}

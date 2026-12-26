package intake

// 整理入库的轻量预写日志：落位前把一条记录追加进 intake.json.pending，
// 每 20 条批量写入 intake.json 成功后清理；进程在批量提交前崩溃时，
// 下次打开账本会把仍留在目标位置的记录恢复为「待核对」，避免撤销记录丢失。
//
// 日志只追加小记录并 fsync，不重写整份账本；只有批量提交/丢弃后才压缩。

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

const (
	pendingOpBegin  = "begin"
	pendingOpSettle = "settle"
	pendingOpDone   = "done"
)

type pendingEntry struct {
	Entry Entry `json:"entry"`
	// 落位前目标是否已存在及其大小/mtime，用于区分「崩溃在移动前」与
	// 「已覆盖落位」：目标未变化时恢复阶段按未移动处理。
	BeforeExists bool  `json:"before_exists,omitempty"`
	BeforeSize   int64 `json:"before_size,omitempty"`
	BeforeMod    int64 `json:"before_mod,omitempty"`
}

type pendingRecord struct {
	Op       string        `json:"op"`
	Pending  *pendingEntry `json:"pending,omitempty"`
	ID       string        `json:"id,omitempty"`
	IDs      []string      `json:"ids,omitempty"`
	Sidecars []string      `json:"sidecars,omitempty"`
}

func (l *Ledger) pendingPath() string {
	return filepath.Join(l.dir, "intake.json.pending")
}

// BeginPending 在文件落位前登记一条预写记录，返回补齐了 ID/At 的条目。
// 调用方拿到错误时绝不能继续移动文件，否则崩溃后无法恢复撤销记录。
func (l *Ledger) BeginPending(e Entry) (Entry, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e.ID == "" {
		e.ID = newID()
	}
	if e.At == 0 {
		e.At = time.Now().Unix()
	}
	if e.Status == "" {
		e.Status = StatusPlaced
	}
	pe := pendingEntry{Entry: e}
	if fi, err := os.Stat(e.Dst); err == nil && !fi.IsDir() {
		pe.BeforeExists = true
		pe.BeforeSize = fi.Size()
		pe.BeforeMod = fi.ModTime().UnixNano()
	}
	if l.pending == nil {
		l.pending = map[string]pendingEntry{}
	}
	l.pending[e.ID] = pe
	if err := l.appendPendingRecordLocked(pendingRecord{Op: pendingOpBegin, Pending: &pe}); err != nil {
		delete(l.pending, e.ID)
		return Entry{}, core.NewDetailError("intake_journal_write_failed", err,
			model.NoteParams{"detail": err.Error()})
	}
	return e, nil
}

// MarkPendingPlaced 在文件成功落位后补写随行文件列表，供崩溃恢复时一并撤销。
func (l *Ledger) MarkPendingPlaced(id string, sidecars []string) error {
	if id == "" {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	pe, ok := l.pending[id]
	if !ok {
		return nil
	}
	pe.Entry.Sidecars = append([]string(nil), sidecars...)
	l.pending[id] = pe
	if err := l.appendPendingRecordLocked(pendingRecord{Op: pendingOpSettle, ID: id, Sidecars: pe.Entry.Sidecars}); err != nil {
		return core.NewDetailError("intake_journal_write_failed", err,
			model.NoteParams{"detail": err.Error()})
	}
	return nil
}

// DiscardPending 取消一条未落位的预写记录（跳过/失败项没有产生可撤销文件）。
func (l *Ledger) DiscardPending(id string) error {
	if id == "" {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.pending[id]; !ok {
		return nil
	}
	delete(l.pending, id)
	if err := l.appendPendingRecordLocked(pendingRecord{Op: pendingOpDone, ID: id}); err != nil {
		return core.NewDetailError("intake_journal_write_failed", err,
			model.NoteParams{"detail": err.Error()})
	}
	if len(l.pending) == 0 {
		if err := l.compactPendingLocked(); err != nil {
			return core.NewDetailError("intake_journal_write_failed", err,
				model.NoteParams{"detail": err.Error()})
		}
	}
	return nil
}

// CommitPending 在对应批次已经成功写入 intake.json 后清理预写记录。
// 清理失败不影响已落盘账本：下次打开时会按 ID 去重，不会恢复重复条目。
func (l *Ledger) CommitPending(ids []string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	var matched []string
	seen := map[string]struct{}{}
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		if _, ok := l.pending[id]; ok {
			matched = append(matched, id)
			seen[id] = struct{}{}
		}
	}
	if len(matched) == 0 {
		return nil
	}
	// 成功保存后，之前失败批次里已随本次整份账本写盘的记录也可一并清掉。
	persisted := make(map[string]struct{}, len(l.entries))
	for _, e := range l.entries {
		persisted[e.ID] = struct{}{}
	}
	for id := range l.pending {
		if _, ok := persisted[id]; ok {
			if _, done := seen[id]; !done {
				matched = append(matched, id)
				seen[id] = struct{}{}
			}
		}
	}
	for _, id := range matched {
		delete(l.pending, id)
	}
	if err := l.appendPendingRecordLocked(pendingRecord{Op: pendingOpDone, IDs: matched}); err != nil {
		// done 标记没写成功时仍尝试压缩：若压缩也失败，旧记录会留在日志里，
		// 但下一次打开会按账本里的 ID 去重，不会生成重复条目。
		if cerr := l.compactPendingLocked(); cerr != nil {
			return core.NewDetailError("intake_journal_write_failed", err,
				model.NoteParams{"detail": err.Error()})
		}
		return core.NewDetailError("intake_journal_write_failed", err,
			model.NoteParams{"detail": err.Error()})
	}
	if err := l.compactPendingLocked(); err != nil {
		return core.NewDetailError("intake_journal_write_failed", err,
			model.NoteParams{"detail": err.Error()})
	}
	return nil
}

func (l *Ledger) appendPendingRecordLocked(rec pendingRecord) error {
	if l.dir == "" {
		return nil
	}
	if err := os.MkdirAll(l.dir, 0o755); err != nil { // #nosec G301 -- 账本目录沿用音乐库权限
		return err
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	path := l.pendingPath()
	_, statErr := os.Stat(path)
	firstCreate := errors.Is(statErr, os.ErrNotExist)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600) // #nosec G304 -- 固定私有数据目录下的预写日志
	if err != nil {
		return err
	}
	if _, err := f.Write(raw); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if firstCreate {
		syncPendingDir(path)
	}
	return nil
}

func syncPendingDir(path string) {
	d, err := os.Open(filepath.Dir(path))
	if err != nil {
		return
	}
	_ = d.Sync() // 目录 fsync 在部分文件系统（如 Windows）不可用，失败不影响追加结果
	_ = d.Close()
}

// compactPendingLocked 用当前未提交的记录原子重写预写日志；没有记录则删除文件。
func (l *Ledger) compactPendingLocked() error {
	if l.dir == "" {
		return nil
	}
	if len(l.pending) == 0 {
		err := os.Remove(l.pendingPath())
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	ids := make([]string, 0, len(l.pending))
	for id := range l.pending {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := l.pending[ids[i]], l.pending[ids[j]]
		if a.Entry.At != b.Entry.At {
			return a.Entry.At < b.Entry.At
		}
		return a.Entry.ID < b.Entry.ID
	})
	var buf strings.Builder
	for _, id := range ids {
		pe := l.pending[id]
		raw, err := json.Marshal(pendingRecord{Op: pendingOpBegin, Pending: &pe})
		if err != nil {
			return err
		}
		buf.Write(raw)
		buf.WriteByte('\n')
	}
	return store.AtomicWriteMode(l.pendingPath(), buf.String(), 0o600)
}

// recoverPendingJournal 在打开账本时重放预写日志：已写入账本的 ID 去重，
// 仍未落位（目标不存在或覆盖前目标未变化）的记录丢弃，其余恢复为 unknown。
func (l *Ledger) recoverPendingJournal() error {
	l.pending = map[string]pendingEntry{}
	if l.dir == "" {
		return nil
	}
	path := l.pendingPath()
	raw, err := os.ReadFile(path) // #nosec G304 -- 固定私有数据目录下的预写日志
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return core.NewDetailError("intake_journal_read_failed", err,
			model.NoteParams{"detail": err.Error()})
	}
	order := l.replayPendingLines(raw)
	recovered := l.collectRecoveredPending(order)
	if len(recovered) > 0 {
		sort.SliceStable(recovered, func(i, j int) bool { return recovered[i].At > recovered[j].At })
		pinned := make(map[string]struct{}, len(recovered))
		for _, e := range recovered {
			pinned[e.ID] = struct{}{}
		}
		l.entries = append(recovered, l.entries...)
		if err := l.saveLockedPinned(pinned); err != nil {
			return err
		}
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return core.NewDetailError("intake_journal_cleanup_failed", err,
			model.NoteParams{"detail": err.Error()})
	}
	return nil
}

// replayPendingLines 顺序重放 JSONL（begin/settle/done），返回首次出现的 ID 顺序。
func (l *Ledger) replayPendingLines(raw []byte) []string {
	var order []string
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var rec pendingRecord
		if json.Unmarshal([]byte(line), &rec) != nil {
			continue // 掉电可能留下半行，忽略损坏的尾记录，保留前面完整记录
		}
		switch rec.Op {
		case pendingOpBegin:
			if rec.Pending == nil || rec.Pending.Entry.ID == "" {
				continue
			}
			id := rec.Pending.Entry.ID
			if _, exists := l.pending[id]; !exists {
				order = append(order, id)
			}
			l.pending[id] = *rec.Pending
		case pendingOpSettle:
			if pe, ok := l.pending[rec.ID]; ok {
				pe.Entry.Sidecars = append([]string(nil), rec.Sidecars...)
				l.pending[rec.ID] = pe
			}
		case pendingOpDone:
			ids := rec.IDs
			if rec.ID != "" {
				ids = append(ids, rec.ID)
			}
			for _, id := range ids {
				delete(l.pending, id)
			}
		}
	}
	return order
}

// collectRecoveredPending 把日志里未提交且目标已变化的记录转成待核对条目；
// ID 已写入账本、目标未落位或覆盖前目标未变化的记录直接丢弃。
func (l *Ledger) collectRecoveredPending(order []string) []Entry {
	existing := make(map[string]struct{}, len(l.entries))
	for _, e := range l.entries {
		existing[e.ID] = struct{}{}
	}
	var recovered []Entry
	for _, id := range order {
		pe, ok := l.pending[id]
		if !ok {
			continue
		}
		delete(l.pending, id)
		if _, dup := existing[id]; dup {
			continue
		}
		if !pendingLikelyPlaced(pe) {
			continue
		}
		e := pe.Entry
		e.Status = StatusUnknown
		e.Review = ""
		e.ReviewAt = 0
		msg := "上次整理中断，文件已落位但未写入账本，请人工核对"
		e.Note = appendNote(e.Note, msg)
		e.NoteParts = append(e.NoteParts, NotePart{
			Text: msg, Code: "intake_note_organize_recovered",
			Params: model.NoteParams{"job_id": e.JobID},
		})
		existing[id] = struct{}{}
		recovered = append(recovered, e)
	}
	return recovered
}

func pendingLikelyPlaced(pe pendingEntry) bool {
	if pe.Entry.Dst == "" {
		return false
	}
	fi, err := os.Stat(pe.Entry.Dst)
	if err != nil || fi.IsDir() {
		return false
	}
	// 覆盖前目标本来就在：大小与 mtime 完全没变，说明更可能崩溃在移动之前。
	return !(pe.BeforeExists && fi.Size() == pe.BeforeSize && fi.ModTime().UnixNano() == pe.BeforeMod)
}

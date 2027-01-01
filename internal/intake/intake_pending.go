package intake

// 整理入库的轻量预写日志：落位前把一条记录追加进 intake.json.pending，
// 每 20 条批量写入 intake.json 成功后清理；进程在批量提交前崩溃时，
// 下次打开账本会把仍留在目标位置的记录恢复为「待核对」，避免撤销记录丢失。
//
// 日志只追加小记录并 fsync，不重写整份账本；只有批量提交/丢弃后才压缩。

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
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
	// 落位前源文件快照，用于降低「并发创建同名目标」被误判成本次落位的概率：
	// 删除源模式的正常落位会让源消失，源仍在且未变化时无法据此确认已落位。
	SrcExists bool  `json:"src_exists,omitempty"`
	SrcSize   int64 `json:"src_size,omitempty"`
	SrcMod    int64 `json:"src_mod,omitempty"`
}

type pendingRecord struct {
	Op       string        `json:"op"`
	Pending  *pendingEntry `json:"pending,omitempty"`
	ID       string        `json:"id,omitempty"`
	IDs      []string      `json:"ids,omitempty"`
	Sidecars []string      `json:"sidecars,omitempty"`
	// SidecarsSet 只在新版 settle 行出现（显式写 true，空列表也写）；旧日志行
	// 缺该字段时按“未记录”处理，合并时保留 begin 已带的随行文件。
	SidecarsSet bool `json:"sidecars_set,omitempty"`
	// Hash 是落位成功后算出的目标内容指纹（完整 SHA-256 或 s1: 采样），
	// 随 settle 行持久化，崩溃恢复出的条目也能直接用于撤销校验。
	Hash string `json:"hash,omitempty"`
}

func (l *Ledger) pendingPath() string {
	return filepath.Join(l.dir, "intake.json.pending")
}

// BeginPending 在文件落位前登记一条预写记录，返回补齐了 ID/At 的条目。
// 调用方拿到错误时绝不能继续移动文件，否则崩溃后无法恢复撤销记录。
func (l *Ledger) BeginPending(e Entry) (Entry, error) {
	out, err := l.BeginPendingBatch([]Entry{e})
	if err != nil {
		return Entry{}, err
	}
	return out[0], nil
}

// BeginPendingBatch 为一批即将执行的整理项一次性写入 begin 记录并只 fsync 一次。
// 单批预写把 NAS 上「每首两次 fsync」降为「每批一次」；执行前崩溃时，未落位项
// 的目标仍是 Begin 时的原状，恢复阶段会按目标/源快照判断丢弃或转待核对。
func (l *Ledger) BeginPendingBatch(entries []Entry) ([]Entry, error) {
	if len(entries) == 0 {
		return nil, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now().Unix()
	prepared := make([]pendingEntry, len(entries))
	out := make([]Entry, len(entries))
	records := make([]pendingRecord, len(entries))
	for i, e := range entries {
		if e.ID == "" {
			e.ID = newID()
		}
		if e.At == 0 {
			e.At = now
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
		if fi, err := os.Stat(e.Src); err == nil && !fi.IsDir() {
			pe.SrcExists = true
			pe.SrcSize = fi.Size()
			pe.SrcMod = fi.ModTime().UnixNano()
		}
		prepared[i] = pe
		out[i] = e
		records[i] = pendingRecord{Op: pendingOpBegin, Pending: &prepared[i]}
	}
	if err := l.appendPendingRecordsLocked(records); err != nil {
		return nil, core.NewDetailError("intake_journal_write_failed", err,
			model.NoteParams{"detail": err.Error()})
	}
	if l.pending == nil {
		l.pending = map[string]pendingEntry{}
	}
	for _, pe := range prepared {
		l.pending[pe.Entry.ID] = pe
	}
	return out, nil
}

// PendingSettle 是一条落位成功项在预写日志里的收尾信息。
type PendingSettle struct {
	ID       string
	Sidecars []string
	// SidecarsSet 为 true 表示 Sidecars 是落位后的完整结果（空也代表清空）；
	// false 表示旧调用方未确认是否记录了随行文件，合并时保留 begin 原值。
	SidecarsSet bool
	// Hash 是落位成功后的目标内容指纹，写入 settle 行供崩溃恢复补齐
	// Hash/DstHash；无需账本哈希的路径可留空。
	Hash string
}

// MarkPendingPlaced 在文件成功落位后补写随行文件列表与落位内容指纹，
// 供崩溃恢复时一并撤销与校验；sidecars 是落位后的完整结果（可为空），
// 总会写入带 sidecars_set:true 的 settle 行，避免旧日志合并语义误保留 begin 的随行文件。
func (l *Ledger) MarkPendingPlaced(id string, sidecars []string, hash string) error {
	if id == "" {
		return nil
	}
	return l.MarkPendingPlacedBatch([]PendingSettle{{ID: id, Sidecars: sidecars, SidecarsSet: true, Hash: hash}})
}

// MarkPendingPlacedBatch 批量补写多条 settle 记录：一次 write + 一次 fsync，
// 避免带歌词/封面的整理批次逐首 fsync 拖慢 NAS。SidecarsSet=true 的项即使
// 随行文件为空也写 settle 行以显式表达“已落位且无随行文件”；旧式调用
// （SidecarsSet=false）没有任何随行文件或哈希时不写无信息的 settle 行。
func (l *Ledger) MarkPendingPlacedBatch(settles []PendingSettle) error {
	if len(settles) == 0 {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	records := make([]pendingRecord, 0, len(settles))
	type pendingUpdate struct {
		id          string
		sidecars    []string
		sidecarsSet bool
		hash        string
	}
	updates := make([]pendingUpdate, 0, len(settles))
	seen := map[string]struct{}{}
	for _, s := range settles {
		if s.ID == "" {
			continue
		}
		if _, dup := seen[s.ID]; dup {
			continue
		}
		if _, ok := l.pending[s.ID]; !ok {
			continue
		}
		if !s.SidecarsSet && len(s.Sidecars) == 0 && s.Hash == "" {
			// begin 已包含空随行列表且无内容哈希，无需再落一条无信息的旧式 settle。
			continue
		}
		seen[s.ID] = struct{}{}
		sidecars := append([]string(nil), s.Sidecars...)
		updates = append(updates, pendingUpdate{id: s.ID, sidecars: sidecars, sidecarsSet: s.SidecarsSet, hash: s.Hash})
		records = append(records, pendingRecord{Op: pendingOpSettle, ID: s.ID, Sidecars: sidecars, SidecarsSet: s.SidecarsSet, Hash: s.Hash})
	}
	if len(records) == 0 {
		return nil
	}
	if err := l.appendPendingRecordsLocked(records); err != nil {
		return core.NewDetailError("intake_journal_write_failed", err,
			model.NoteParams{"detail": err.Error()})
	}
	// 只有 settle 行成功写盘后才更新内存视图，避免日志写失败时内存与磁盘各说各话。
	for _, u := range updates {
		pe := l.pending[u.id]
		if u.sidecarsSet {
			pe.Entry.Sidecars = u.sidecars
			pe.Entry.SidecarsSet = true
		}
		if u.hash != "" {
			pe.Entry.Hash = u.hash
			pe.Entry.DstHash = u.hash
		}
		l.pending[u.id] = pe
	}
	return nil
}

// DiscardPending 取消一条未落位的预写记录（跳过/失败项没有产生可撤销文件）。
func (l *Ledger) DiscardPending(id string) error {
	return l.DiscardPendingMany([]string{id})
}

// DiscardPendingMany 一次收口多条未落位的预写记录：只追加一条 done 并 fsync，
// 避免批量整理里跳过/失败项逐条落盘拖慢 NAS。
func (l *Ledger) DiscardPendingMany(ids []string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	seen := map[string]struct{}{}
	var matched []string
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		if _, ok := l.pending[id]; !ok {
			continue
		}
		seen[id] = struct{}{}
		matched = append(matched, id)
	}
	if len(matched) == 0 {
		return nil
	}
	rec := pendingRecord{Op: pendingOpDone, IDs: matched}
	if len(matched) == 1 {
		rec.ID, rec.IDs = matched[0], nil
	}
	if err := l.appendPendingRecordLocked(rec); err != nil {
		return core.NewDetailError("intake_journal_write_failed", err,
			model.NoteParams{"detail": err.Error()})
	}
	// done 行落盘成功后再清理内存，写日志失败时仍保留待处理项供重试/恢复。
	for _, id := range matched {
		delete(l.pending, id)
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
	if err := l.appendPendingRecordLocked(pendingRecord{Op: pendingOpDone, IDs: matched}); err != nil {
		return core.NewDetailError("intake_journal_write_failed", err,
			model.NoteParams{"detail": err.Error()})
	}
	// done 行落盘成功后再清理内存，写日志失败时仍保留待处理项供重试/恢复。
	for _, id := range matched {
		delete(l.pending, id)
	}
	if err := l.compactPendingLocked(); err != nil {
		return core.NewDetailError("intake_journal_write_failed", err,
			model.NoteParams{"detail": err.Error()})
	}
	return nil
}

func (l *Ledger) appendPendingRecordLocked(rec pendingRecord) error {
	return l.appendPendingRecordsLocked([]pendingRecord{rec})
}

// appendPendingRecordsLocked 把多条记录拼成一次 write + 一次 fsync；首次创建日志
// 时再同步一次目录。调用方已持锁。
func (l *Ledger) appendPendingRecordsLocked(records []pendingRecord) error {
	if len(records) == 0 {
		return nil
	}
	if l.dir == "" {
		return nil
	}
	if err := os.MkdirAll(l.dir, 0o755); err != nil { // #nosec G301 -- 账本目录沿用音乐库权限
		return err
	}
	var buf bytes.Buffer
	for _, rec := range records {
		raw, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		buf.Write(raw)
		buf.WriteByte('\n')
	}
	raw := buf.Bytes()
	path := l.pendingPath()
	st, statErr := os.Stat(path)
	firstCreate := errors.Is(statErr, os.ErrNotExist)
	prefixNewline := false
	if statErr == nil && st.Size() > 0 {
		rf, rerr := os.Open(path) // #nosec G304 -- 固定私有数据目录下的预写日志
		if rerr != nil {
			return rerr
		}
		var last [1]byte
		_, rerr = rf.ReadAt(last[:], st.Size()-1)
		_ = rf.Close()
		if rerr != nil {
			return rerr
		}
		prefixNewline = last[0] != '\n'
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600) // #nosec G304 -- 固定私有数据目录下的预写日志
	if err != nil {
		return err
	}
	if prefixNewline {
		// 上一次短写可能留下没有换行的半行；先补换行，避免新记录粘在坏行上被一并丢弃。
		if _, err := f.Write([]byte{'\n'}); err != nil {
			_ = f.Close()
			return err
		}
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
	dir := filepath.Dir(path)
	d, err := os.Open(dir) // #nosec G304 -- dir 为本地预写日志文件的父目录
	if err != nil {
		store.Logf("WARN", "Failed to open intake journal directory for sync: "+dir+": "+err.Error())
		return
	}
	// 目录 fsync 在部分文件系统（如 Windows / 某些 CIFS 挂载）不可用；失败只告警，
	// 不把已经成功追加的日志判成失败，避免在 NAS 上放大成整批整理中止。
	if err := d.Sync(); err != nil && runtime.GOOS != "windows" {
		store.Logf("WARN", "Failed to sync intake journal directory "+dir+": "+err.Error())
	}
	if err := d.Close(); err != nil {
		store.Logf("WARN", "Failed to close intake journal directory "+dir+": "+err.Error())
	}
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
				// 旧版 settle 行没有 sidecars_set 字段：不能把空 Sidecars 当成
				// “明确没有随行文件”，否则会抹掉 begin 已记录的随行文件。
				if rec.SidecarsSet {
					pe.Entry.Sidecars = append([]string(nil), rec.Sidecars...)
					pe.Entry.SidecarsSet = true
				}
				if rec.Hash != "" {
					pe.Entry.Hash = rec.Hash
					pe.Entry.DstHash = rec.Hash
				}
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

// collectRecoveredPending 把日志里未提交且无法确认未落位的记录转成待核对条目：
// 目标已变化/源已消失判为已落位，权限/IO/父目录不可访问等无法判定时同样恢复为
// 待核对但不丢失记录；只有父目录可访问且目标确实不存在、或覆盖前目标完全未变
// 才判为未落位并丢弃。新恢复条目与旧账本同 Dst 活跃记录互斥：旧记录作废，
// 避免用户撤销旧记录时搬走可能已经覆盖进去的新文件。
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
		placement := classifyPendingPlacement(pe)
		if placement == pendingNotPlaced {
			continue
		}
		e := pe.Entry
		e.Status = StatusUnknown
		e.Review = ""
		e.ReviewAt = 0
		msg := "上次整理中断，文件已落位但未写入账本，请人工核对"
		code := "intake_note_organize_recovered"
		if placement == pendingUncertain {
			msg = "上次整理中断，无法确认文件是否已落位，请人工核对"
			code = "intake_note_organize_recovered_uncertain"
		}
		e.Note = appendNote(e.Note, msg)
		e.NoteParts = append(e.NoteParts, NotePart{
			Text: msg, Code: code,
			Params: model.NoteParams{"job_id": e.JobID},
		})
		l.voidOverwrittenLocked(e.Dst, e.ID, nil)
		existing[id] = struct{}{}
		recovered = append(recovered, e)
	}
	return recovered
}

type pendingPlacement int

const (
	pendingNotPlaced pendingPlacement = iota
	pendingPlaced
	pendingUncertain
)

// classifyPendingPlacement 用目标与源文件快照判定崩溃前是否已完成本次落位。
// 只有「父目录可访问且目标确实不存在」才敢判未落位；权限/IO/挂载不可达都按
// 无法确认处理，宁可多一条待核对记录，也不能把恢复记录静默丢掉。
func classifyPendingPlacement(pe pendingEntry) pendingPlacement {
	dst := strings.TrimSpace(pe.Entry.Dst)
	if dst == "" {
		return pendingUncertain
	}
	fi, err := os.Stat(dst)
	if err == nil {
		if fi.IsDir() {
			return pendingNotPlaced
		}
		unchanged := pe.BeforeExists && fi.Size() == pe.BeforeSize && fi.ModTime().UnixNano() == pe.BeforeMod
		if unchanged {
			// 覆盖前目标原封未动：除非源文件已经消失（说明确实执行过删源），
			// 否则更可能是崩溃发生在移动之前。
			if pe.SrcExists {
				if _, serr := os.Stat(pe.Entry.Src); errors.Is(serr, fs.ErrNotExist) {
					return pendingPlaced
				} else if serr != nil {
					return pendingUncertain
				}
			}
			return pendingNotPlaced
		}
		if !pe.SrcExists {
			return pendingPlaced
		}
		sfi, serr := os.Stat(pe.Entry.Src)
		if serr != nil {
			if errors.Is(serr, fs.ErrNotExist) {
				return pendingPlaced
			}
			return pendingUncertain
		}
		if !sfi.IsDir() && sfi.Size() == pe.SrcSize && sfi.ModTime().UnixNano() == pe.SrcMod {
			// 目标出现了/变了，但源还在且分毫未动：可能是 delete_source=false 的
			// 正常落位，也可能是别的进程并发创建了同名目标，无法据此安全提供撤销。
			return pendingUncertain
		}
		return pendingUncertain
	}
	if errors.Is(err, fs.ErrNotExist) {
		if dfi, derr := os.Stat(filepath.Dir(dst)); derr == nil && dfi.IsDir() {
			return pendingNotPlaced
		}
	}
	// EACCES/EIO/ENOENT 于父目录（NAS 未挂载/离线）等都不是「确定未落位」。
	return pendingUncertain
}

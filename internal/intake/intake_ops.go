package intake

// 账本路径变更、结构化备注与待确认/已确认查询。
// 记录更新都经由 saveOrRestore 保持内存与落盘一致。

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// RelocateChecked 在文件被改名或移动之后，把指向旧路径的入库记录改到新路径，
// 返回是否命中及账本落盘错误。
//
// 入库记录的 dst 不是事实，是「落位那一刻算出来的派生值」。入库之后发现标签不对、
// 修正标签再把文件挪到正确位置，是这类文件最常见的后续动作；账本不跟着走，
// 就会指向一个已经不存在的文件，撤销和「最近入库」都失效。
// sameDstPath 与曲库路径口径一致：Windows 上大小写不敏感（EqualFold），
// 其他系统 Strict。
func sameDstPath(a, b string) bool {
	return SourceKey(a) == SourceKey(b)
}

// sampleFingerprintForTest 是采样指纹的测试接缝；生产直接调用
// SampleFileFingerprint（storage.SampledFingerprint）。
var sampleFingerprintForTest = SampleFileFingerprint

// TouchDstFile 在应用内改写库内目标文件（标签/内嵌封面/内嵌歌词）后，把账本里
// 该路径的活跃记录更新到最新大小、修改时间与采样内容指纹；返回是否命中记录。
// 内容指纹读取失败时仍刷新大小/mtime 并清空 DstHash，退回大小+mtime 口径，
// 不把账本留在旧的落位完整哈希上导致后续撤销被误拒。写盘失败会回滚内存。
func (l *Ledger) TouchDstFile(path string) (bool, error) {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return false, err
	}
	size, mtime := st.Size(), st.ModTime().UnixNano()
	// 先在锁内快速确认存在活跃记录，避免对未入库文件做无谓的内容指纹读取。
	l.mu.Lock()
	found := false
	for i := range l.entries {
		if IsActionable(l.entries[i]) && sameDstPath(l.entries[i].Dst, path) {
			found = true
			break
		}
	}
	l.mu.Unlock()
	if !found {
		return false, nil
	}
	hash, herr := sampleFingerprintForTest(path)
	if herr != nil {
		hash = ""
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.entries {
		e := &l.entries[i]
		if !IsActionable(*e) || !sameDstPath(e.Dst, path) {
			continue
		}
		if e.DstSize == size && e.DstMTime == mtime && e.DstHash == hash {
			return true, herr
		}
		old := cloneEntries(l.entries)
		e.DstSize, e.DstMTime, e.DstHash = size, mtime, hash
		if err := l.saveLocked(); err != nil {
			l.entries = old
			return true, err
		}
		return true, herr
	}
	return false, nil
}

// DestinationHash 返回撤销指纹校验应使用的内容哈希：优先用标签/封面改写后
// 刷新的 DstHash；仅当目标指纹尚未刷新（DstSize==0，旧账本）时退回落位 Hash。
// TouchDstFile 指纹读取失败会清空 DstHash 但保留 DstSize，此时返回空串让撤销
// 自动退回大小+mtime 口径，而不是继续拿落位旧哈希误拒。
func (e Entry) DestinationHash() string {
	if e.DstHash != "" {
		return e.DstHash
	}
	if e.DstSize <= 0 {
		return e.Hash
	}
	return ""
}

// DestinationFingerprint 返回撤销校验完整指纹（大小、修改时间、内容哈希）。
func (e Entry) DestinationFingerprint() (int64, int64, string) {
	size, mtime := e.DestinationStamp()
	return size, mtime, e.DestinationHash()
}

// DestinationStamp 返回撤销指纹校验应使用的大小与修改时间：优先用标签/封面
// 改写后更新的目标指纹，旧账本没有目标指纹时退回入库时的 Size/MTime。
func (e Entry) DestinationStamp() (int64, int64) {
	if e.DstSize > 0 {
		return e.DstSize, e.DstMTime
	}
	return e.Size, e.MTime
}

const relocatedNotePrefix = "路径已更新："

// appendNote 追加中文备注，保留原有内容并避免重复追加同一段。
func appendNote(prev, add string) string {
	if add == "" {
		return prev
	}
	if prev == "" {
		return add
	}
	if prev == add || strings.HasSuffix(prev, "；"+add) {
		return prev
	}
	return prev + "；" + add
}

// stripRelocatedFromParts 用上次的结构化路径片段还原业务备注，避免靠分隔符猜边界。
func stripRelocatedFromParts(note string, oldParts []NotePart) (string, bool) {
	base := strings.TrimSpace(note)
	stripped := false
	for i := len(oldParts) - 1; i >= 0; i-- {
		p := oldParts[i]
		if p.Code != "intake_note_relocated" {
			break
		}
		text := strings.TrimSpace(p.Text)
		if text == "" {
			continue
		}
		if base == text {
			base = ""
			stripped = true
			continue
		}
		suffix := "；" + text
		if strings.HasSuffix(base, suffix) {
			base = strings.TrimRight(strings.TrimSpace(strings.TrimSuffix(base, suffix)), "；")
			stripped = true
			continue
		}
		return "", false
	}
	return base, stripped
}

// stripRelocatedSuffix 只移除末尾的「；路径已更新：...」段。优先按旧目标主文件名
// 精确匹配（文件名里可以包含「；」），否则退回旧版宽松解析。
func stripRelocatedSuffix(note, oldBase string) string {
	note = strings.TrimSpace(note)
	if oldBase != "" {
		oldNote := relocatedNotePrefix + oldBase
		if note == oldNote {
			return ""
		}
		suffix := "；" + oldNote
		if strings.HasSuffix(note, suffix) {
			return strings.TrimRight(strings.TrimSpace(strings.TrimSuffix(note, suffix)), "；")
		}
	}
	if strings.HasPrefix(note, relocatedNotePrefix) && !strings.Contains(note, "；") {
		return ""
	}
	sep := "；" + relocatedNotePrefix
	i := strings.LastIndex(note, sep)
	if i < 0 {
		return note
	}
	if strings.Contains(note[i+len(sep):], "；") {
		return note
	}
	return strings.TrimRight(strings.TrimSpace(note[:i]), "；")
}

// relocatedNote 更新「路径已更新」备注，同时保留此前的业务备注与结构化片段；
// 多次改路径只保留最新一条路径说明，避免备注无限增长。
func relocatedNote(oldNote string, oldParts []NotePart, oldBase, note, baseName string) (string, []NotePart) {
	parts := make([]NotePart, 0, len(oldParts)+1)
	for _, p := range oldParts {
		if p.Code != "intake_note_relocated" {
			parts = append(parts, p)
		}
	}
	base, ok := stripRelocatedFromParts(oldNote, oldParts)
	if !ok {
		base = stripRelocatedSuffix(oldNote, oldBase)
	}
	if len(parts) == 0 && base != "" {
		parts = append(parts, NotePart{Text: base})
	}
	parts = append(parts, NotePart{Text: note, Code: "intake_note_relocated", Params: model.NoteParams{"name": baseName}})
	newNote := note
	if base != "" {
		newNote = base + "；" + note
	}
	return newNote, parts
}

// IsRecovered 判断条目是否属于待人工核对的 unknown 记录（崩溃恢复或覆盖发布结果不明）。
func IsRecovered(e Entry) bool {
	for _, p := range e.NoteParts {
		if isUnresolvedNoteCode(p.Code) {
			return true
		}
	}
	return strings.HasPrefix(strings.TrimSpace(e.Note), "上次整理中断")
}

// IsActionable 判断条目是否属于仍可确认/忽略的活跃记录（含崩溃恢复的 unknown）。
func IsActionable(e Entry) bool {
	return e.Status == StatusPlaced || e.Status == StatusScanned || (e.Status == StatusUnknown && IsRecovered(e))
}

// IsPathActionable 仅正常落位与已确认落位的崩溃恢复记录允许撤销/改路径；recovered_uncertain 禁止。
func IsPathActionable(e Entry) bool {
	return e.Status == StatusPlaced || e.Status == StatusScanned || (e.Status == StatusUnknown && isVerifiedRecovered(e))
}

func (l *Ledger) RelocateChecked(oldPath, newPath string) (bool, error) {
	oldPath = filepath.Clean(strings.TrimSpace(oldPath))
	newPath = strings.TrimSpace(newPath)
	if oldPath == "" || newPath == "" || sameDstPath(newPath, oldPath) {
		return false, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	old := cloneEntries(l.entries)
	// 同一条 Dst 可能有多个存活记录（重复入库/手工补录）：必须整组改完再落盘，
	// 只改第一条会让剩下的记录继续指向已经不存在的旧路径。
	hit := false
	oldBase := filepath.Base(oldPath)
	note := relocatedNotePrefix + filepath.Base(newPath)
	for i := range l.entries {
		e := &l.entries[i]
		if !IsPathActionable(*e) {
			continue
		}
		if !sameDstPath(e.Dst, oldPath) {
			continue
		}
		e.Dst = newPath
		e.Note, e.NoteParts = relocatedNote(e.Note, e.NoteParts, oldBase, note, filepath.Base(newPath))
		hit = true
	}
	if !hit {
		return false, nil
	}
	return true, l.saveOrRestore(old)
}

// RelocateSidecarChecked 在歌词等随行文件跟着音频改名之后，同步更新活跃
// 入库记录里的 Sidecars 路径，避免撤销时仍去搬旧路径而留下 / 找不到歌词。
func (l *Ledger) RelocateSidecarChecked(oldPath, newPath string) (bool, error) {
	oldPath = filepath.Clean(strings.TrimSpace(oldPath))
	newPath = strings.TrimSpace(newPath)
	if oldPath == "" || newPath == "" || sameDstPath(oldPath, newPath) {
		return false, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	old := cloneEntries(l.entries)
	hit := false
	for i := range l.entries {
		e := &l.entries[i]
		if !IsPathActionable(*e) {
			continue
		}
		changed := false
		for j, sc := range e.Sidecars {
			if sameDstPath(sc, oldPath) {
				e.Sidecars[j] = newPath
				changed = true
			}
		}
		if changed {
			hit = true
		}
	}
	if !hit {
		return false, nil
	}
	return true, l.saveOrRestore(old)
}

// RepathedParts 记录用户在「最近入库」里手动改过路径之后的新目标与随行文件。
// 只改 dst/随行文件/备注，源路径（撤销时要退回的位置）必须原样保留，
// 否则撤销会把歌搬到一个用户没预期的目录。备注同时写入结构化片段。
func (l *Ledger) RepathedParts(id, dst string, sidecars []string, note string, parts []NotePart) (bool, error) {
	dst = strings.TrimSpace(dst)
	if id == "" || dst == "" {
		return false, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.entries {
		e := &l.entries[i]
		if e.ID != id {
			continue
		}
		if !IsPathActionable(*e) {
			return false, nil
		}
		old := cloneEntries(l.entries)
		e.Dst = dst
		e.Sidecars = sidecars
		if note != "" || len(parts) > 0 {
			e.Note = note
			e.NoteParts = parts
		}
		return true, l.saveOrRestore(old)
	}
	return false, nil
}

// voidOverwrittenLocked 把仍指向 dst 的其它活跃记录（placed/scanned）标成
// superseded；keepIDs 用于同批新增记录互不作废。调用方持锁且负责落盘。
func (l *Ledger) voidOverwrittenLocked(dst, keepID string, keepIDs map[string]struct{}) int {
	dst = strings.TrimSpace(dst)
	if dst == "" {
		return 0
	}
	const note = "目标路径被新的入库覆盖，原记录作废（避免撤销搬错文件）"
	n := 0
	for i := range l.entries {
		e := &l.entries[i]
		if e.ID == keepID {
			continue
		}
		if keepIDs != nil {
			if _, ok := keepIDs[e.ID]; ok {
				continue
			}
		}
		if !sameDstPath(e.Dst, dst) {
			continue
		}
		if !IsActionable(*e) {
			continue
		}
		e.Status = StatusSuperseded
		e.Note = note
		e.NoteParts = []NotePart{{Text: note, Code: noteCodeVoidOverwritten}}
		n++
	}
	return n
}

// AddManyWithSupersede 批量追加记录并在同一次落盘中按 overwrite 标记作废旧
// 同目标活跃记录：新记录与旧记录作废要么一起持久化、要么一起失败，不存在
// 「新文件已记账、旧记录仍指向同一目标」的中间窗口。
func (l *Ledger) AddManyWithSupersede(entries []Entry, overwrite []bool) ([]Entry, error) {
	return l.addMany(entries, overwrite)
}

// AddMany 批量追加记录，只在最后落盘一次。扫描一次新增几百首时，逐首 Add
// 会把整份 intake.json 重写几百遍（O(N²) 写放大），在 NAS/SMB 上非常慢。
func (l *Ledger) AddMany(entries []Entry) ([]Entry, error) {
	return l.addMany(entries, nil)
}

func (l *Ledger) addMany(entries []Entry, overwrite []bool) ([]Entry, error) {
	if len(entries) == 0 {
		return nil, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now().Unix()
	out := make([]Entry, len(entries))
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
		out[i] = e
	}
	// 最新在前：这一批整体放到旧记录之前；批内顺序不参与业务判定。
	l.entries = append(out, l.entries...)
	if len(overwrite) > 0 {
		keep := make(map[string]struct{}, len(out))
		for _, e := range out {
			keep[e.ID] = struct{}{}
		}
		for i, e := range out {
			if i < len(overwrite) && overwrite[i] {
				l.voidOverwrittenLocked(e.Dst, e.ID, keep)
			}
		}
	}
	if err := l.saveLocked(); err != nil {
		// 落盘失败时内存里也不能继续标成 placed：否则任务已按「待核对」收尾，
		// 后续任何一次成功保存却会把它们当正常入库持久化，状态与结论漂移。
		for i := range out {
			markSaveFailed(&out[i], err)
			l.entries[i] = out[i]
		}
		return out, err
	}
	return out, nil
}

// VoidOverwritten 把仍指向 dst 的其它活跃记录标成作废并落盘；写盘失败回滚。
func (l *Ledger) VoidOverwritten(dst, keepID string) (int, error) {
	dst = strings.TrimSpace(dst)
	if dst == "" {
		return 0, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	old := cloneEntries(l.entries)
	n := l.voidOverwrittenLocked(dst, keepID, nil)
	if n == 0 {
		return 0, nil
	}
	return n, l.saveOrRestore(old)
}

// RecordUnresolved 把一条「文件可能已落位但结果不明」的记录写入账本；覆盖
// 入库时允许同时作废所有旧同目标活跃记录。与普通修改不同：写盘失败时也保留
// 内存中的 unknown/superseded 视图（与 Add 写盘失败保留 unknown 条目一致），
// 让当前进程无法再撤销旧记录去搬走新文件；调用方保留预写日志，重启后恢复会重试。
func (l *Ledger) RecordUnresolved(e Entry, supersedeDst bool) (Entry, error) {
	if e.ID == "" {
		e.ID = newID()
	}
	if e.At == 0 {
		e.At = time.Now().Unix()
	}
	e.Status = StatusUnknown
	l.mu.Lock()
	defer l.mu.Unlock()
	found := false
	for i := range l.entries {
		if l.entries[i].ID != e.ID {
			continue
		}
		l.entries[i].Status = StatusUnknown
		if l.entries[i].Note == "" && e.Note != "" {
			l.entries[i].Note = e.Note
		}
		if len(l.entries[i].NoteParts) == 0 && len(e.NoteParts) > 0 {
			l.entries[i].NoteParts = append([]NotePart(nil), e.NoteParts...)
		}
		e = l.entries[i]
		found = true
		break
	}
	if !found {
		l.entries = append([]Entry{e}, l.entries...)
	}
	if supersedeDst {
		l.voidOverwrittenLocked(e.Dst, e.ID, nil)
	}
	pinned := map[string]struct{}{e.ID: {}}
	if err := l.saveLockedPinned(pinned); err != nil {
		return e, err
	}
	return e, nil
}

// isVerifiedRecovered 判断崩溃恢复条目是否有“文件已确认落位”的依据。
// 只有带 intake_note_organize_recovered（且没有 uncertain 标记）的记录才能
// 在人工确认后提升为 placed；无法确认是否落位的记录保持 unknown，避免把
// 并发创建/不可达目录下的未知文件当成本次入库结果。
func isVerifiedRecovered(e Entry) bool {
	verified := false
	for _, p := range e.NoteParts {
		switch p.Code {
		case "intake_note_organize_recovered":
			verified = true
		case "intake_note_organize_recovered_uncertain":
			return false
		}
	}
	return verified
}

// MarkReview 设置人工确认标记（ReviewOK 或 ReviewPending 取消确认）。
// 只改确认标记，不动文件；已验证落位的崩溃恢复条目在确认时提升为 placed，
// 无法确认是否落位的 recovered_uncertain 保持 unknown，只记录人工已阅。
func (l *Ledger) MarkReview(id, review string) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.entries {
		e := &l.entries[i]
		if e.ID != id {
			continue
		}
		if !IsActionable(*e) {
			return false, nil
		}
		old := cloneEntries(l.entries)
		e.Review = review
		if review == ReviewOK {
			// 仅把有明确落位依据的崩溃恢复记录转为正常 placed；
			// recovered_uncertain 不能借“确认无误”获得正常落位条目的撤销/移动权限。
			if e.Status == StatusUnknown && isVerifiedRecovered(*e) {
				e.Status = StatusPlaced
			}
			if e.ReviewAt == 0 {
				e.ReviewAt = time.Now().Unix()
			}
		} else {
			e.ReviewAt = 0
		}
		return true, l.saveOrRestore(old)
	}
	return false, nil
}

// queueEligible 判断一条记录是否属于「最近入库」工作台跟踪的范围。
// 自动入库没有任务号，但必须待在确认队列里；手动/整张入库带 JobID，也跟。
// 崩溃恢复的 unknown 条目同样进入待确认队列，等待用户确认或撤销。
func queueEligible(e Entry) bool {
	if e.JobID == "" && e.Source != SourceAuto {
		return false
	}
	return IsActionable(e)
}

// Queue 返回「刚放进库、还没被人工确认」的记录（最新在前）；
// 崩溃恢复出来的待核对条目默认置顶，避免被后续普通入库淹没。
func (l *Ledger) Queue(limit int) []Entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	pinned := make([]Entry, 0)
	rest := make([]Entry, 0, len(l.entries))
	for _, e := range l.entries {
		if e.Review == ReviewOK || !queueEligible(e) {
			continue
		}
		if IsRecovered(e) {
			pinned = append(pinned, e)
		} else {
			rest = append(rest, e)
		}
	}
	out := append(pinned, rest...)
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// Confirmed 返回「已经人工确认、但仍在库里」的记录（最新在前）。
// 确认只是从待办队列里摘掉，撤销入口不能跟着消失；工作台的「已确认」
// 视图就靠它把记录重新列出来。
func (l *Ledger) Confirmed(limit int) []Entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Entry, 0, len(l.entries))
	for _, e := range l.entries {
		if e.Review != ReviewOK || !queueEligible(e) {
			continue
		}
		out = append(out, e)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

// FindByDst 找落位到该路径且仍在跟踪中的记录（取最新一条）。
// 已撤销/忽略/作废等失效记录不算，否则会挡住同一路径的新文件登记。
func (l *Ledger) FindByDst(dst string) (Entry, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, e := range l.entries {
		if !IsActionable(e) {
			continue
		}
		if sameDstPath(e.Dst, dst) {
			return e, true
		}
	}
	return Entry{}, false
}

// FindByID 按 ID 取记录。
func (l *Ledger) FindByID(id string) (Entry, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, e := range l.entries {
		if e.ID == id {
			return e, true
		}
	}
	return Entry{}, false
}

// List 返回最新在前的记录副本。
func (l *Ledger) List(limit int, source, status string) []Entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Entry, 0, len(l.entries))
	for _, e := range l.entries {
		if source != "" && e.Source != source {
			continue
		}
		if status != "" && e.Status != status {
			continue
		}
		out = append(out, e)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

// ArchiveConfirmed 把确认时间早于 cut 的记录转为 archived。
// 只动已确认且仍在库的记录：待确认、失败、忽略、撤销都不碰；归档后不再出现在
// 「已确认」里，也不再参与撤销/整理独占，账本超限时会被 saveLocked 优先裁掉。
func (l *Ledger) ArchiveConfirmed(cut int64) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	old := cloneEntries(l.entries)
	changed := 0
	for i := range l.entries {
		e := &l.entries[i]
		if e.Review != ReviewOK || !queueEligible(*e) {
			continue
		}
		base := e.ReviewAt
		if base == 0 {
			base = e.At // 旧账本没有 review_at，按入库时间估算
		}
		if base <= 0 || base >= cut {
			continue
		}
		e.Status = StatusArchived
		changed++
	}
	if changed == 0 {
		return 0, nil
	}
	return changed, l.saveOrRestore(old)
}

// MarkReverted 记录撤销入库：状态改为已撤销，并把时间戳推进到撤销时刻
// （至少覆盖退回文件的原 mtime），避免自动入库把刚退回的文件当成新文件再搬走。
func (l *Ledger) MarkReverted(id string, at int64, note string, parts []NotePart) (bool, error) {
	if at <= 0 {
		at = time.Now().Unix()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.entries {
		if l.entries[i].ID != id {
			continue
		}
		old := cloneEntries(l.entries)
		e := &l.entries[i]
		e.Status = StatusReverted
		e.At = at
		if note != "" {
			e.Note = note
		}
		if parts != nil || note != "" {
			e.NoteParts = parts
		}
		return true, l.saveOrRestore(old)
	}
	return false, nil
}

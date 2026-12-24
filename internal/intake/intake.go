// Package intake 维护入库账本，追踪扫描、整理与撤销来源。
package intake

// 入库账本。记录「一个文件是怎么进到曲库里的」：谁放的、从哪来、落到哪、什么时候。
//
// 为什么不用曲库：曲库每次扫描走 ReplaceDBWithMerge，会被整块替换；
// 入库是事件，必须独立存活，并且能回答「这首为什么没被刮」这种追溯问题。
//
// 存储：data/intake.json，独立小文件，不受曲库重建影响，最多保留 maxEntries 条。

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// newID 生成账本条目 ID：时间前缀便于排序，随机后缀避免同秒冲突。
func newID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return time.Now().Format("20060102-150405") + "-" + hex.EncodeToString(b[:])
}

// IntegrityConfig 是入库完整性校验的配置开关；Verify 为 nil 时按默认开启处理。
type IntegrityConfig struct {
	Verify     *bool
	FFmpegPath string
}

// IntegrityParams 是完整性判定原因的可本地化参数；空字段不输出。
type IntegrityParams struct {
	Detail   string `json:"detail,omitempty"`
	Declared string `json:"declared,omitempty"`
	Actual   string `json:"actual,omitempty"`
	Expected string `json:"expected,omitempty"`
}

// IntegrityPayload 是接口错误体里的完整性明细：原文、稳定码与具体参数。
type IntegrityPayload struct {
	Detail     string `json:"detail"`
	DetailCode string `json:"detail_code,omitempty"`
	Declared   string `json:"declared,omitempty"`
	Actual     string `json:"actual,omitempty"`
	Expected   string `json:"expected,omitempty"`
}

// 来源。
const (
	SourceInbox  = "inbox"  // 从「待整理」目录整理进来的
	SourceManual = "manual" // 用户/外部工具直接投放进音乐库的
	// SourceAuto 是后台自动入库：没有手动整理任务，但同样要进待确认队列，
	// 否则用户根本不知道它悄悄搬了文件。
	SourceAuto = "auto"
)

// 状态。
const (
	StatusPlaced   = "placed"   // 已落位，等扫描收录
	StatusScanned  = "scanned"  // 已被增量扫描收录进曲库
	StatusDone     = "done"     // 刮削等后续处理完成
	StatusSkip     = "skip"     // 落位阶段被跳过（冲突/未知），文件没动
	StatusFail     = "fail"     // 落位失败
	StatusUnknown  = "unknown"  // 结果不明（例如复制中途断电），不自动重放
	StatusReverted = "reverted" // 已撤销，文件退回原处
	// StatusSuperseded 目标路径被新的入库覆盖，旧记录作废；与用户主动撤销区分，
	// 不能当成用户的撤销决定，但自动入库同样不能把未变化的旧源再搬一遍。
	StatusSuperseded = "superseded"
	// StatusIgnored 用户手动结案：记录保留以便追溯，但不再参与撤销/整理独占判定。
	// 给「源与目标相同」「库里文件已被别处改名」这类永远撤不了的记录一个出口。
	StatusIgnored = "ignored"
	// StatusArchived 已确认满保留期，退出工作台和撤销范围，只保留追溯信息；
	// 账本超过 maxEntries 时也会先裁掉这批。
	StatusArchived = "archived"
)

// 人工确认标记。空串是默认状态（还没人看过），ReviewOK 表示用户确认无误。
const (
	ReviewPending = ""
	ReviewOK      = "ok"
)

// ConfirmedRetentionDays 是已确认记录在工作台保留的天数；超期转为 archived。
const ConfirmedRetentionDays = 30

// maxEntries 上限必须大于单次整理批量（organize.DefaultLimit=500），否则
// 一批 500 首里最早落位的会被当场截掉：既撤不回去，也退出「整理独占」集合，
// 后续自动改名会把整理算出的路径冲掉。这里留出余量给历史记录。
const maxEntries = 1200

// NotePart 是账本备注的结构化片段；Text 始终保留中文兜底。
type NotePart struct {
	Text   string           `json:"text"`
	Code   string           `json:"code,omitempty"`
	Params model.NoteParams `json:"params,omitempty"`
}

// Entry 是一条入库记录。
type Entry struct {
	ID     string `json:"id"`
	At     int64  `json:"at"`
	Source string `json:"source"`
	Src    string `json:"src"`
	Dst    string `json:"dst"`
	Size   int64  `json:"size"`
	Status string `json:"status"`
	Note   string `json:"note"`
	// NoteParts 给前端逐段本地化；旧账本没有这个字段时退回 Note 中文原文。
	NoteParts []NotePart `json:"note_parts,omitempty"`
	// JobID 关联的整理任务，撤销和执行排查时用。
	JobID string `json:"job_id,omitempty"`
	// Sidecars 是这次跟着一起落位的随行文件目标路径（歌词、封面）。
	// 撤销时要把它们一并退回原目录，否则库里会留下孤立的 .lrc 和封面。
	Sidecars []string `json:"sidecars,omitempty"`
	// Review 是「人工确认」标记："" 表示还没人看过（进了最近入库的待确认队列），
	// ReviewOK 表示用户已确认这条落位没问题。它不影响状态机，只决定这条记录
	// 还要不要留在工作台的待确认列表里。
	Review string `json:"review,omitempty"`
	// ReviewAt 是确认时间。旧账本没有这个字段时按 At 估算保留期。
	ReviewAt int64 `json:"review_at,omitempty"`
}

// Ledger 是账本的内存视图 + 落盘入口。
type Ledger struct {
	mu      sync.Mutex
	dir     string
	entries []Entry
	// handled 是「已成功入库源路径 → 最近时间」的墓碑表。放在条目之外，
	// 条目因 maxEntries 裁剪或确认归档后，delete_source=false 的旧源仍不会被
	// 自动入库反复重放；源文件更新（mtime 变大）后仍会自然放行。
	handled map[string]int64
}

// Open 打开（或新建）账本。dir 是数据目录。
func Open(dir string) (*Ledger, error) {
	l := &Ledger{dir: dir}
	if err := l.load(); err != nil {
		return nil, err
	}
	return l, nil
}

func (l *Ledger) path() string {
	return filepath.Join(l.dir, "intake.json")
}

func (l *Ledger) load() error {
	raw, err := os.ReadFile(l.path())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return core.NewDetailError("intake_read_failed", err, model.NoteParams{"detail": err.Error()})
	}
	var doc struct {
		Entries []Entry          `json:"entries"`
		Handled map[string]int64 `json:"handled,omitempty"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		// 账本损坏不该拖垮启动：留档后从空账本继续。备份失败必须报错，
		// 否则后续保存会直接覆盖损坏原文件，原始数据无法再恢复。
		bak := l.path() + ".corrupt-" + newID()
		if rerr := os.Rename(l.path(), bak); rerr != nil {
			return core.NewDetailError("intake_corrupt_backup_failed", rerr, model.NoteParams{"detail": rerr.Error()})
		}
		return nil
	}
	l.entries = doc.Entries
	// 旧版本把「被覆盖作废」也写成 reverted；读入时懒迁移为 superseded，
	// 保留原 At 供自动入库抑制判断。不在这里写盘，避免只读打开也改文件。
	migrateVoidedStatuses(l.entries)
	l.handled = mergeHandledSources(doc.Handled, l.entries)
	return nil
}

const (
	// maxHandledSources 限制墓碑表规模；每条只是「路径 + 秒级时间戳」，
	// 4096 条足以覆盖远大于单批上限的历史入库源。
	maxHandledSources = 4096
)

func handledSourceStatus(status string) bool {
	switch status {
	case StatusPlaced, StatusScanned, StatusArchived, StatusDone:
		return true
	default:
		return false
	}
}

// mergeHandledSources 合并历史墓碑与当前成功入库条目，并裁掉最旧的墓碑。
// SourceKey 把源路径规范化为墓碑/抑制表的查找键：先清理路径，Windows 上
// 再按大小写不敏感折叠，使同一文件的不同大小写写法命中同一条记录。
func SourceKey(p string) string {
	k := filepath.Clean(p)
	if runtime.GOOS == "windows" {
		return strings.ToLower(k)
	}
	return k
}

func mergeHandledSources(prev map[string]int64, entries []Entry) map[string]int64 {
	out := make(map[string]int64, len(prev)+len(entries))
	for src, at := range prev {
		src = strings.TrimSpace(src)
		if src == "" {
			continue
		}
		k := SourceKey(src)
		if at > out[k] {
			out[k] = at
		}
	}
	for _, e := range entries {
		if !handledSourceStatus(e.Status) {
			continue
		}
		src := strings.TrimSpace(e.Src)
		if src == "" {
			continue
		}
		k := SourceKey(src)
		if e.At > out[k] {
			out[k] = e.At
		}
	}
	if len(out) <= maxHandledSources {
		return out
	}
	type handledKV struct {
		src string
		at  int64
	}
	items := make([]handledKV, 0, len(out))
	for k, v := range out {
		items = append(items, handledKV{src: k, at: v})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].at != items[j].at {
			return items[i].at > items[j].at
		}
		return items[i].src < items[j].src
	})
	trimmed := make(map[string]int64, maxHandledSources)
	for _, it := range items[:maxHandledSources] {
		trimmed[it.src] = it.at
	}
	return trimmed
}

const noteCodeVoidOverwritten = "intake_note_void_overwritten"

// migrateVoidedStatuses 把旧账本里带作废备注码的 reverted 记录迁到 superseded。
func migrateVoidedStatuses(entries []Entry) int {
	n := 0
	for i := range entries {
		e := &entries[i]
		if e.Status != StatusReverted {
			continue
		}
		hasCode := false
		for _, p := range e.NoteParts {
			if p.Code == noteCodeVoidOverwritten {
				hasCode = true
				break
			}
		}
		if !hasCode {
			continue
		}
		e.Status = StatusSuperseded
		n++
	}
	return n
}

// saveLocked 调用方必须已持锁。
func (l *Ledger) saveLocked() error {
	if l.dir == "" {
		return nil
	}
	if err := os.MkdirAll(l.dir, 0o755); err != nil { // #nosec G301 -- 账本目录沿用音乐库权限
		return core.NewDetailError("intake_dir_create_failed", err, model.NoteParams{"detail": err.Error()})
	}
	entries := l.entries
	if len(entries) > maxEntries {
		entries = trimEntries(entries)
	}
	// 墓碑从裁剪前的完整条目计算，确保因 maxEntries 被丢弃的已入库源仍然
	// 被下一轮自动入库抑制。
	handled := mergeHandledSources(l.handled, l.entries)
	doc := struct {
		Entries []Entry          `json:"entries"`
		Handled map[string]int64 `json:"handled,omitempty"`
	}{Entries: entries, Handled: handled}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return core.NewDetailError("intake_marshal_failed", err, model.NoteParams{"detail": err.Error()})
	}
	// AtomicWriteMode 负责唯一临时文件、文件 fsync、close、保留属主、rename
	// 和目录 fsync，避免固定 .tmp 名竞争与掉电后留下空账本。
	if err := store.AtomicWriteMode(l.path(), string(raw), 0o644); err != nil {
		return core.NewDetailError("intake_write_failed", err, model.NoteParams{"detail": err.Error()})
	}
	// 只有写盘成功才把内存裁到同一份集合；失败时保留完整内存视图，避免
	// 上层按批次下标回写失败状态时越界，也避免内存与磁盘内容不一致。
	l.entries = entries
	l.handled = handled
	return nil
}

// cloneEntries 深拷贝条目切片，供落盘失败时回滚内存状态。
func cloneEntries(entries []Entry) []Entry {
	out := make([]Entry, len(entries))
	for i, e := range entries {
		out[i] = e
		if e.NoteParts != nil {
			out[i].NoteParts = append([]NotePart(nil), e.NoteParts...)
		}
		if e.Sidecars != nil {
			out[i].Sidecars = append([]string(nil), e.Sidecars...)
		}
	}
	return out
}

// saveOrRestore 在写盘失败时恢复调用前快照，保证内存与磁盘保持一致，
// 使撤销/改路径等操作失败后重试不会被内存中的已完成状态挡住。
func (l *Ledger) saveOrRestore(old []Entry) error {
	if err := l.saveLocked(); err != nil {
		l.entries = old
		return err
	}
	return nil
}

// HandledSources 返回自动入库已成功处理过的源路径与对应时间。
// 包含已归档以及已被 maxEntries 裁掉的历史源（由持久化墓碑保留）。
func (l *Ledger) HandledSources() map[string]int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make(map[string]int64, len(l.handled))
	for k, v := range l.handled {
		out[k] = v
	}
	for _, e := range l.entries {
		if !handledSourceStatus(e.Status) {
			continue
		}
		src := strings.TrimSpace(e.Src)
		if src == "" {
			continue
		}
		k := SourceKey(src)
		if e.At > out[k] {
			out[k] = e.At
		}
	}
	return out
}

// trimEntries 把账本裁到 maxEntries。优先级：未结案（placed/scanned）> 其它
// > archived；同一档内旧的先走。裁剪后仍按原来的「最新在前」顺序输出——
// 以前按优先级分组拼回去，顺序被打乱，FindByDst 会拿到较旧的那条。
func trimEntries(entries []Entry) []Entry {
	keep := make([]bool, len(entries))
	n := 0
	scan := func(match func(Entry) bool) {
		for i, e := range entries {
			if n >= maxEntries {
				return
			}
			if !keep[i] && match(e) {
				keep[i] = true
				n++
			}
		}
	}
	scan(func(e Entry) bool { return e.Status == StatusPlaced || e.Status == StatusScanned })
	scan(func(e Entry) bool { return e.Status != StatusArchived })
	scan(func(e Entry) bool { return true })
	out := make([]Entry, 0, n)
	for i, e := range entries {
		if keep[i] {
			out = append(out, e)
		}
	}
	return out
}

// AddMany 批量追加记录，只在最后落盘一次。扫描一次新增几百首时，逐首 Add
// 会把整份 intake.json 重写几百遍（O(N²) 写放大），在 NAS/SMB 上非常慢。
func (l *Ledger) AddMany(entries []Entry) ([]Entry, error) {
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

// Add 追加一条记录（插到最前，最新优先）。
func (l *Ledger) Add(e Entry) (Entry, error) {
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
	l.entries = append([]Entry{e}, l.entries...)
	if err := l.saveLocked(); err != nil {
		// 落盘失败也要保留内存视图，界面至少能看到；但状态降级为待核对，
		// 避免后续保存把失败记录误持久化成 placed。
		markSaveFailed(&e, err)
		l.entries[0] = e
		return e, err
	}
	return e, nil
}

// markSaveFailed 把写盘失败的记录降级为「结果不明」并保留原因。
// 结构化备注也同步追加，避免界面按 NoteParts 本地化时把失败原因藏掉。
func markSaveFailed(e *Entry, err error) {
	msg := "账本写盘失败：" + err.Error()
	e.Status = StatusUnknown
	e.Note = appendNote(e.Note, msg)
	e.NoteParts = append(e.NoteParts, NotePart{
		Text: msg, Code: "intake_note_save_failed", Params: model.NoteParams{"detail": err.Error()},
	})
}

// UpdateChecked 把账本落盘错误一并返回。
// 文件已经搬动之后再写账本，落盘失败意味着重启后状态会「复活」，
// 这种错误不能吞掉。
func (l *Ledger) UpdateChecked(id, status, note string) (bool, error) {
	return l.UpdateCheckedParts(id, status, note, nil)
}

// UpdateCheckedParts 同 UpdateChecked，但备注同时写入结构化片段。
func (l *Ledger) UpdateCheckedParts(id, status, note string, parts []NotePart) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.entries {
		if l.entries[i].ID != id {
			continue
		}
		old := cloneEntries(l.entries)
		if status != "" {
			l.entries[i].Status = status
		}
		if note != "" || len(parts) > 0 {
			if note != "" {
				l.entries[i].Note = note
			}
			if parts != nil || note != "" {
				l.entries[i].NoteParts = parts
			}
		}
		return true, l.saveOrRestore(old)
	}
	return false, nil
}

// UpdateCheckedManyParts 批量做条件状态更新，只在最后落盘一次。
// 只改「当前状态仍等于 from」的记录：调用方通常是先取快照、再读曲库、最后写回，
// 这个窗口里用户可能已经撤销/忽略，不能凭旧快照把记录改回已入库。
func (l *Ledger) UpdateCheckedManyParts(ids []string, from, to, note string, parts []NotePart) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	want := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if id != "" {
			want[id] = struct{}{}
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	old := cloneEntries(l.entries)
	changed := 0
	for i := range l.entries {
		e := &l.entries[i]
		if _, ok := want[e.ID]; !ok {
			continue
		}
		if from != "" && e.Status != from {
			continue
		}
		if to != "" {
			e.Status = to
		}
		if note != "" || len(parts) > 0 {
			if note != "" {
				e.Note = note
			}
			if parts != nil || note != "" {
				e.NoteParts = parts
			}
		}
		changed++
	}
	if changed == 0 {
		return 0, nil
	}
	return changed, l.saveOrRestore(old)
}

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
		if e.Status != StatusPlaced && e.Status != StatusScanned {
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
		if e.Status != StatusPlaced && e.Status != StatusScanned {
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

// VoidOverwritten 在覆盖入库后作废仍指向 dst 的其它活跃记录（placed/scanned），
// 返回被作废的条数。同一 Dst 留有多条旧记录会让「最近入库」重复，撤销时还
// 可能把刚覆盖进去的新文件搬走。keepID 是本次新写的记录，不会被作废。
// 没有命中时不落盘。
func (l *Ledger) VoidOverwritten(dst, keepID string) (int, error) {
	dst = strings.TrimSpace(dst)
	if dst == "" {
		return 0, nil
	}
	const note = "目标路径被新的入库覆盖，原记录作废（避免撤销搬错文件）"
	l.mu.Lock()
	defer l.mu.Unlock()
	old := cloneEntries(l.entries)
	n := 0
	for i := range l.entries {
		e := &l.entries[i]
		if e.ID == keepID || !sameDstPath(e.Dst, dst) {
			continue
		}
		if e.Status != StatusPlaced && e.Status != StatusScanned {
			continue
		}
		e.Status = StatusSuperseded
		e.Note = note
		e.NoteParts = []NotePart{{Text: note, Code: noteCodeVoidOverwritten}}
		n++
	}
	if n == 0 {
		return 0, nil
	}
	return n, l.saveOrRestore(old)
}

// MarkReview 设置人工确认标记（ReviewOK 或 ReviewPending 取消确认）。
// 不动文件、不改状态，只影响「最近入库」待确认队列里还要不要显示这条。
func (l *Ledger) MarkReview(id, review string) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.entries {
		e := &l.entries[i]
		if e.ID != id {
			continue
		}
		if e.Status != StatusPlaced && e.Status != StatusScanned {
			return false, nil
		}
		old := cloneEntries(l.entries)
		e.Review = review
		if review == ReviewOK {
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
func queueEligible(e Entry) bool {
	if e.JobID == "" && e.Source != SourceAuto {
		return false
	}
	return e.Status == StatusPlaced || e.Status == StatusScanned
}

// Queue 返回「刚放进库、还没被人工确认」的记录（最新在前）。
// 已撤销/已忽略/失败的不在库里，也不该占着待确认队列。
func (l *Ledger) Queue(limit int) []Entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Entry, 0, len(l.entries))
	for _, e := range l.entries {
		if e.Review == ReviewOK || !queueEligible(e) {
			continue
		}
		out = append(out, e)
		if limit > 0 && len(out) >= limit {
			break
		}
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
		if e.Status != StatusPlaced && e.Status != StatusScanned {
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

// ---------------- 进程内单例 ----------------

var (
	defaultMu     sync.Mutex
	defaultLedger *Ledger
	defaultDir    string
)

// Default 返回进程共享的账本（数据目录下的 intake.json）。
// 展示、整理任务、撤销必须用同一个实例，否则各自的内存视图会互相覆盖。
//
// 按数据目录缓存：目录一变（测试切临时目录、部署目录迁移）就重建实例，
// 否则旧实例的路径与内存视图还指在已经不用的 intake.json 上，撤销和展示
// 会读到过期内容。打开失败不缓存错误：磁盘暂时不可读时下次请求应当能自愈。
func Default() (*Ledger, error) {
	defaultMu.Lock()
	defer defaultMu.Unlock()
	dir := store.DataDir()
	if defaultLedger != nil && defaultDir == dir {
		return defaultLedger, nil
	}
	l, err := Open(dir)
	if err != nil {
		defaultLedger = nil
		return nil, err
	}
	defaultLedger, defaultDir = l, dir
	return l, nil
}

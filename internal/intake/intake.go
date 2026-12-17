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
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// newID 生成账本条目 ID：时间前缀便于排序，随机后缀避免同秒冲突。
func newID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return time.Now().Format("20060102-150405") + "-" + hex.EncodeToString(b[:])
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
	Text   string   `json:"text"`
	Code   string   `json:"code,omitempty"`
	Params core.Obj `json:"params,omitempty"`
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
		return core.NewDetailError("intake_read_failed", err, core.Obj{"detail": err.Error()})
	}
	var doc struct {
		Entries []Entry `json:"entries"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		// 账本损坏不该拖垮启动：留档后从空账本继续。
		_ = os.Rename(l.path(), l.path()+".corrupt-"+time.Now().Format("20060102150405"))
		return nil
	}
	l.entries = doc.Entries
	return nil
}

// saveLocked 调用方必须已持锁。
func (l *Ledger) saveLocked() error {
	if l.dir == "" {
		return nil
	}
	if err := os.MkdirAll(l.dir, 0o755); err != nil { // #nosec G301 -- 账本目录沿用音乐库权限
		return core.NewDetailError("intake_dir_create_failed", err, core.Obj{"detail": err.Error()})
	}
	if len(l.entries) > maxEntries {
		l.entries = trimEntries(l.entries)
	}
	doc := struct {
		Entries []Entry `json:"entries"`
	}{Entries: l.entries}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return core.NewDetailError("intake_marshal_failed", err, core.Obj{"detail": err.Error()})
	}
	tmp := l.path() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil { // #nosec G306 -- 账本需要被同组进程读取
		return core.NewDetailError("intake_write_failed", err, core.Obj{"detail": err.Error()})
	}
	if err := os.Rename(tmp, l.path()); err != nil {
		return core.NewDetailError("intake_rename_failed", err, core.Obj{"detail": err.Error()})
	}
	return nil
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
		// 落盘失败也要保留内存视图，界面至少能看到。
		return e, err
	}
	return e, nil
}

// Update 按 ID 改状态与备注，返回是否命中。
// 落盘失败只影响持久化，调用方若需要知道（HTTP 写接口必须知道）用 UpdateChecked。
func (l *Ledger) Update(id, status, note string) bool {
	hit, _ := l.UpdateChecked(id, status, note)
	return hit
}

// UpdateChecked 同 Update，但把账本落盘错误一并返回。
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
		if status != "" {
			l.entries[i].Status = status
		}
		if note != "" || len(parts) > 0 {
			l.entries[i].Note = note
			l.entries[i].NoteParts = parts
		}
		return true, l.saveLocked()
	}
	return false, nil
}

// UpdateCheckedMany 批量做条件状态更新，只在最后落盘一次。
// 只改「当前状态仍等于 from」的记录：调用方通常是先取快照、再读曲库、最后写回，
// 这个窗口里用户可能已经撤销/忽略，不能凭旧快照把记录改回已入库。
func (l *Ledger) UpdateCheckedMany(ids []string, from, to, note string) (int, error) {
	return l.UpdateCheckedManyParts(ids, from, to, note, nil)
}

// UpdateCheckedManyParts 同 UpdateCheckedMany，但备注同时写入结构化片段。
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
			e.Note = note
			e.NoteParts = parts
		}
		changed++
	}
	if changed == 0 {
		return 0, nil
	}
	return changed, l.saveLocked()
}

// Relocate 在文件被改名或移动之后，把指向旧路径的入库记录改到新路径。
//
// 入库记录的 dst 不是事实，是「落位那一刻算出来的派生值」。入库之后发现标签不对、
// 修正标签再把文件挪到正确位置，是这类文件最常见的后续动作；账本不跟着走，
// 就会指向一个已经不存在的文件，撤销和「最近入库」都失效。
// 返回是否命中——没命中说明这个文件跟整理无关，不需要记账。
func (l *Ledger) Relocate(oldPath, newPath string) bool {
	hit, _ := l.RelocateChecked(oldPath, newPath)
	return hit
}

// RelocateChecked 同 Relocate，但返回账本落盘错误。
func (l *Ledger) RelocateChecked(oldPath, newPath string) (bool, error) {
	oldPath = filepath.Clean(strings.TrimSpace(oldPath))
	newPath = strings.TrimSpace(newPath)
	if oldPath == "" || newPath == "" || filepath.Clean(newPath) == oldPath {
		return false, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.entries {
		e := &l.entries[i]
		if e.Status != StatusPlaced && e.Status != StatusScanned {
			continue
		}
		if filepath.Clean(e.Dst) != oldPath {
			continue
		}
		e.Dst = newPath
		e.Note = "路径已更新：" + filepath.Base(newPath)
		e.NoteParts = []NotePart{{Text: e.Note, Code: "intake_note_relocated", Params: core.Obj{"name": filepath.Base(newPath)}}}
		return true, l.saveLocked()
	}
	return false, nil
}

// Repathed 记录用户在「最近入库」里手动改过路径之后的新目标与随行文件。
// 只改 dst/随行文件/备注，源路径（撤销时要退回的位置）必须原样保留，
// 否则撤销会把歌搬到一个用户没预期的目录。
func (l *Ledger) Repathed(id, dst string, sidecars []string, note string) (bool, error) {
	return l.RepathedParts(id, dst, sidecars, note, nil)
}

// RepathedParts 同 Repathed，但备注同时写入结构化片段。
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
		e.Dst = dst
		e.Sidecars = sidecars
		if note != "" || len(parts) > 0 {
			e.Note = note
			e.NoteParts = parts
		}
		return true, l.saveLocked()
	}
	return false, nil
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
		e.Review = review
		if review == ReviewOK {
			if e.ReviewAt == 0 {
				e.ReviewAt = time.Now().Unix()
			}
		} else {
			e.ReviewAt = 0
		}
		return true, l.saveLocked()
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

// FindByDst 找落位到该路径的记录（取最新一条）。
func (l *Ledger) FindByDst(dst string) (Entry, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, e := range l.entries {
		if e.Dst == dst {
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
	return changed, l.saveLocked()
}

// Prune 删除早于 cut 的记录，返回删除条数。
func (l *Ledger) Prune(cut int64) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	kept := l.entries[:0]
	removed := 0
	for _, e := range l.entries {
		if e.At < cut {
			removed++
			continue
		}
		kept = append(kept, e)
	}
	l.entries = kept
	if removed > 0 {
		_ = l.saveLocked()
	}
	return removed
}

// Clear 清空账本，返回清掉的条数。
//
// 只给「库结构变了 → 重建」用：整库搬过之后账本里的 dst 全是旧路径，
// 留着只会让「最近入库」显示一堆已经不存在的文件，撤销也全失效。
// 不做逐条迁移，是因为搬完重扫之后这些记录本来就没有意义了。
// Clear 清空全部记录，返回清掉的条数与落盘错误。
// 落盘失败时内存视图已清空（与 Add 的约定一致：界面先看到事实），但必须把错误
// 返回给调用方——重建时账本没真正清掉，重启后旧记录会复活。
func (l *Ledger) Clear() (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := len(l.entries)
	l.entries = nil
	return n, l.saveLocked()
}

// Snapshot 返回全部记录的副本（按时间倒序）。
func (l *Ledger) Snapshot() []Entry {
	out := l.List(0, "", "")
	sort.SliceStable(out, func(i, j int) bool { return out[i].At > out[j].At })
	return out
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

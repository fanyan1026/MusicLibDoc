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
)

// 人工确认标记。空串是默认状态（还没人看过），ReviewOK 表示用户确认无误。
const (
	ReviewPending = ""
	ReviewOK      = "ok"
)

// maxEntries 上限必须大于单次整理批量（organize.DefaultLimit=500），否则
// 一批 500 首里最早落位的会被当场截掉：既撤不回去，也退出「整理独占」集合，
// 后续自动改名会把整理算出的路径冲掉。这里留出余量给历史记录。
const maxEntries = 1200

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
	// JobID 关联的整理任务，撤销和执行排查时用。
	JobID string `json:"job_id,omitempty"`
	// Sidecars 是这次跟着一起落位的随行文件目标路径（歌词、封面）。
	// 撤销时要把它们一并退回原目录，否则库里会留下孤立的 .lrc 和封面。
	Sidecars []string `json:"sidecars,omitempty"`
	// Review 是「人工确认」标记："" 表示还没人看过（进了最近入库的待确认队列），
	// ReviewOK 表示用户已确认这条落位没问题。它不影响状态机，只决定这条记录
	// 还要不要留在工作台的待确认列表里。
	Review string `json:"review,omitempty"`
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
		return err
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
	if err := os.MkdirAll(l.dir, 0o755); err != nil {
		return err
	}
	if len(l.entries) > maxEntries {
		// 先保「还没结案」的记录（placed/scanned），它们是可撤销、且决定整理独占
		// 的那批；再从其余里保留最新的，凑满上限。
		keep := make([]Entry, 0, maxEntries)
		for _, e := range l.entries {
			if e.Status == StatusPlaced || e.Status == StatusScanned {
				keep = append(keep, e)
			}
		}
		for _, e := range l.entries {
			if len(keep) >= maxEntries {
				break
			}
			if e.Status != StatusPlaced && e.Status != StatusScanned {
				keep = append(keep, e)
			}
		}
		l.entries = keep
	}
	doc := struct {
		Entries []Entry `json:"entries"`
	}{Entries: l.entries}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	tmp := l.path() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, l.path())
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
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.entries {
		if l.entries[i].ID != id {
			continue
		}
		if status != "" {
			l.entries[i].Status = status
		}
		if note != "" {
			l.entries[i].Note = note
		}
		return true, l.saveLocked()
	}
	return false, nil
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
		return true, l.saveLocked()
	}
	return false, nil
}

// Repathed 记录用户在「最近入库」里手动改过路径之后的新目标与随行文件。
// 只改 dst/随行文件/备注，源路径（撤销时要退回的位置）必须原样保留，
// 否则撤销会把歌搬到一个用户没预期的目录。
func (l *Ledger) Repathed(id, dst string, sidecars []string, note string) (bool, error) {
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
		if note != "" {
			e.Note = note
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
		return true, l.saveLocked()
	}
	return false, nil
}

// Queue 返回「自动整理刚放进库、还没被人工确认」的记录（最新在前）。
//
// 只看自动整理产生的条目：手动入库是用户当场点的，不需要再确认一遍；
// 已撤销/已忽略/失败的不在库里，也不该占着待确认队列。
func (l *Ledger) Queue(limit int) []Entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Entry, 0, len(l.entries))
	for _, e := range l.entries {
		if e.Review == ReviewOK {
			continue
		}
		if e.JobID == "" && e.Source != SourceAuto {
			continue
		}
		if e.Status != StatusPlaced && e.Status != StatusScanned {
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

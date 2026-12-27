// Package intent 记录跨介质多步写入的「意图」，供中断后只读核对。
//
// 一次手动入库、改路径或撤销入库要动几样各自完全原子的东西：目标音频文件、
// 随行文件、入库账本、曲库索引。它们之间没有事务，进程正好停在「文件已经搬走、
// 账本还没写」的窗口里时，重启后只能靠人回忆当时点了什么。这里在动文件之前
// 追加一条 begin 记录，链路走完再追加 done / failed，于是这个窗口变成了可读的日志。
//
// 本包只做记账和只读核对，绝不搬文件、绝不改曲库：自动补写需要反向调用索引
// 与账本接口，跨层耦合和误改风险都比收益大。核对结果由调用方写进启动日志，
// 由人去「最近入库」页确认；超过 30 天仍没收尾的记录不再核对也不再保留。
//
// 记账失败（数据目录只读、磁盘满）不影响主流程：调用方拿到 nil 就能继续。
package intent

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 日志文件放在数据目录根部，和 intake.json 同级，备份数据目录时一起带走。
const fileName = "intent.jsonl"

// maxKeepFinished 是收敛后保留的收尾记录条数：够事后追溯，不会无限增长。
const maxKeepFinished = 50

// staleAfter 之后仍未收尾的意图不再核对、也不再保留：入库账本的保留期同样是
// 30 天，更早的半截操作已经无从核对，留着只会让每次启动都报同一条警告。
const staleAfter = 30 * 24 * time.Hour

// Kind 是被记账的多步写入类型。
type Kind string

const (
	// KindOrganize 手动入库落位：源文件搬到目标路径 + 写入库账本。
	KindOrganize Kind = "organize"
	// KindIntakeMove 入库记录改路径：库内文件改名 + 账本改路径。
	KindIntakeMove Kind = "intake_move"
	// KindIntakeRevert 撤销入库：文件退回原目录 + 随行文件 + 账本标记已撤销。
	KindIntakeRevert Kind = "intake_revert"
)

// Stage 是意图的阶段。只写了 begin 的条目就是「没走完」的那一次。
//
// begin 和 failed 的区别只在「当时有没有人知道」：走完链路记 done；
// 失败但已经把原因返回给用户（HTTP 500/409、落位结果不明已登记待核对）记
// failed，属于已告知，启动核对不再重复告警；进程被强杀时只留下 begin，
// 没有任何响应告诉过任何人，这才是核对要捞出来的。
type Stage string

const (
	StageBegin  Stage = "begin"
	StageDone   Stage = "done"
	StageFailed Stage = "failed"
)

// Entry 是一条意图记录。同一 ID 会追加多条（begin 之后是 done/failed），
// 折叠时以最后一条为准。
type Entry struct {
	ID    string `json:"id"`
	Kind  Kind   `json:"kind"`
	At    int64  `json:"at"`
	Src   string `json:"src,omitempty"`
	Dst   string `json:"dst,omitempty"`
	Stage Stage  `json:"stage"`
	Note  string `json:"note,omitempty"`
}

// Leftover 是一条未收尾的意图加上目标文件现状：DstExists 为 true 说明文件
// 已经到了新位置（很可能只差账本），false 说明落位可能根本没开始。
type Leftover struct {
	Entry
	DstExists bool
}

// Journal 是 append-only 的意图日志。每条记录单独 open/write/fsync/close：
// 写入点很少（一次入库一两条），换来的是断电后不留半行缓存。
type Journal struct {
	path string
	mu   sync.Mutex
}

// Open 打开（但不创建）指定目录下的意图日志。
func Open(dir string) (*Journal, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, errors.New("意图日志目录为空")
	}
	return &Journal{path: filepath.Join(dir, fileName)}, nil
}

// Path 返回日志文件的绝对路径，供日志/排障引用。
func (j *Journal) Path() string { return j.path }

// Begin 记一条「即将开始」的意图；返回的 Entry 用于后续 Mark。
func (j *Journal) Begin(kind Kind, src, dst string) (*Entry, error) {
	if kind == "" {
		return nil, errors.New("意图类型为空")
	}
	e := &Entry{ID: newID(), Kind: kind, At: time.Now().Unix(), Src: src, Dst: dst, Stage: StageBegin}
	if err := j.append(*e); err != nil {
		return nil, err
	}
	return e, nil
}

// Mark 给意图收尾；e 为 nil（记账不可用）时静默返回。
func (j *Journal) Mark(e *Entry, stage Stage, note string) error {
	if e == nil || e.ID == "" {
		return nil
	}
	if stage != StageDone && stage != StageFailed {
		return fmt.Errorf("非法收尾阶段：%s", stage)
	}
	rec := *e
	rec.Stage = stage
	rec.At = time.Now().Unix()
	rec.Note = note
	return j.append(rec)
}

// Reconcile 列出没有收尾的意图并 stat 目标文件。只读：不写库、不搬文件。
//
// 这里只捞 begin：failed 记录的原因已经随当时那次响应返回给用户，重复告警只会
// 变成每次启动都刷屏。begin 是进程被强杀留下的，没人收到过任何提示。
func (j *Journal) Reconcile() ([]Leftover, error) {
	unfinished, err := j.Unfinished()
	if err != nil {
		return nil, err
	}
	out := make([]Leftover, 0, len(unfinished))
	for _, e := range unfinished {
		if isStale(e) {
			continue
		}
		exists := false
		if e.Dst != "" {
			if _, err := os.Stat(e.Dst); err == nil {
				exists = true
			}
		}
		out = append(out, Leftover{Entry: e, DstExists: exists})
	}
	return out, nil
}

// isStale 判断一条记录是否已经过了还能核对的时限。
func isStale(e Entry) bool {
	return time.Since(time.Unix(e.At, 0)) > staleAfter
}

// Unfinished 返回只写了 begin、没有收尾的意图，最近的在前。
func (j *Journal) Unfinished() ([]Entry, error) {
	entries, err := j.read()
	if err != nil {
		return nil, err
	}
	latest := latestIndex(entries)
	out := make([]Entry, 0, len(unfinishedIDs(entries, latest)))
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if latest[e.ID] != i || e.Stage != StageBegin {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

// Compact 把日志收敛成「仍然可核对的未收尾记录 + 最近 maxKeepFinished 条收尾
// 记录」，避免这个只增不减的文件无限长。没有需要裁剪的内容时直接返回。
func (j *Journal) Compact() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	entries, err := j.read()
	if err != nil {
		return err
	}
	latest := latestIndex(entries)
	var pending, finished []Entry
	dropped := 0
	for i, e := range entries {
		if latest[e.ID] != i {
			continue
		}
		if e.Stage == StageBegin {
			// 过了核对时限的未收尾记录一并收敛，否则每次启动都会重复报同一条。
			if isStale(e) {
				dropped++
				continue
			}
			pending = append(pending, e)
			continue
		}
		finished = append(finished, e)
	}
	if len(finished) <= maxKeepFinished && dropped == 0 {
		return nil
	}
	// 收尾记录不足 maxKeepFinished 时不能按长度倒切，否则会切出负下标。
	cut := 0
	if len(finished) > maxKeepFinished {
		cut = len(finished) - maxKeepFinished
	}
	keep := append(append([]Entry{}, pending...), finished[cut:]...)
	return j.rewrite(keep)
}

// append 追加一行并落盘。
func (j *Journal) append(e Entry) error {
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	f, err := os.OpenFile(j.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		_ = f.Close()
		return err
	}
	// 意图记录的意义就是崩溃后还在，写完必须 fsync 再关。
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// read 读全部记录；文件不存在视为空日志，坏行跳过（一行损坏不该让核对整体失败）。
func (j *Journal) read() ([]Entry, error) {
	f, err := os.Open(j.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var out []Entry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var e Entry
		if json.Unmarshal([]byte(line), &e) != nil || e.ID == "" {
			continue
		}
		out = append(out, e)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// rewrite 用临时文件 + 原子改名整体重写日志。
func (j *Journal) rewrite(entries []Entry) error {
	tmp, err := os.CreateTemp(filepath.Dir(j.path), ".intent-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	for _, e := range entries {
		line, merr := json.Marshal(e)
		if merr != nil {
			_ = tmp.Close()
			_ = os.Remove(name)
			return merr
		}
		if _, werr := tmp.Write(append(line, '\n')); werr != nil {
			_ = tmp.Close()
			_ = os.Remove(name)
			return werr
		}
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := atomicfs.RenameRetry(name, j.path); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

// latestIndex 给出每个 ID 最后一条记录的下标，用于把 begin/收尾折叠成一条。
func latestIndex(entries []Entry) map[string]int {
	out := make(map[string]int, len(entries))
	for i, e := range entries {
		out[e.ID] = i
	}
	return out
}

// unfinishedIDs 只用来预分配，避免 Unfinished 里多扫一遍。
func unfinishedIDs(entries []Entry, latest map[string]int) []string {
	var out []string
	for i, e := range entries {
		if latest[e.ID] == i && e.Stage == StageBegin {
			out = append(out, e.ID)
		}
	}
	return out
}

// newID 生成「时间戳-随机后缀」，同一秒内并发落位也不会撞。
func newID() string {
	ts := strconv.FormatInt(time.Now().UnixNano(), 36)
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ts
	}
	return ts + "-" + hex.EncodeToString(b[:])
}

// ---------------- 进程内单例 ----------------

var (
	defaultMu  sync.Mutex
	defaultJ   *Journal
	defaultDir string
)

// Default 返回数据目录下的意图日志。按数据目录缓存，目录一变就重建
// （测试切临时目录、部署目录迁移）；打开失败不缓存错误，下次调用可以自愈。
func Default() (*Journal, error) {
	defaultMu.Lock()
	defer defaultMu.Unlock()
	dir := store.DataDir()
	if defaultJ != nil && defaultDir == dir {
		return defaultJ, nil
	}
	j, err := Open(dir)
	if err != nil {
		defaultJ = nil
		return nil, err
	}
	defaultJ, defaultDir = j, dir
	return j, nil
}

// Reconcile 核对数据目录下的意图日志，列出未收尾记录与目标文件现状。
func Reconcile() ([]Leftover, error) {
	j, err := Default()
	if err != nil {
		return nil, err
	}
	return j.Reconcile()
}

// Compact 收敛数据目录下的意图日志。
func Compact() error {
	j, err := Default()
	if err != nil {
		return err
	}
	return j.Compact()
}

// SettleDone 给一条从日志里读出来的记录补收尾：核对阶段确认它其实已经走完时用
// （例如收尾那一行写失败），只写意图日志，不碰曲库。
func SettleDone(e *Entry, note string) error {
	j, err := Default()
	if err != nil {
		return err
	}
	return j.Mark(e, StageDone, note)
}

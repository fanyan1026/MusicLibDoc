package organize

// 执行层：把规划结果真正落到盘上。
//
// 边界（和规划层一样硬）：
//   - 只处理目标不存在的项；冲突项一律跳过，绝不覆盖已有文件。
//   - 先复制成 ".mldpart" 半成品，校验大小与可读性都通过，才发布成最终名。
//   - 源文件只在校验通过后才删除；删除失败不算落位失败，只记备注。
//   - 复制期间源被改动（大小或 mtime 变了）→ 丢弃副本，记 unknown，由人工决定，
//     不自动重放。
//
// 这样任何一步失败都不会在库里留下半个文件，也不会把源弄丢。

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 执行结果状态。
const (
	ExecPlaced  = "placed"  // 成功落位
	ExecSkipped = "skipped" // 按规则跳过，文件未动
	ExecFailed  = "failed"  // 失败，可安全重试
	ExecUnknown = "unknown" // 结果不明，需人工确认
)

// 进程内按「目标路径」串行化：check-then-act（先 stat 判定目标不存在、
// 再复制提交）在并发下双双判「不存在」，后到者会覆盖先到者且没有备份。
// 手动入库和整理任务共用 ExecuteItem，所以锁放在这里。
var (
	dstLockMu sync.Mutex
	dstLocks  = map[string]*sync.Mutex{}
)

func lockDstPath(dst string) func() {
	key := strings.ToLower(filepath.Clean(dst))
	dstLockMu.Lock()
	m := dstLocks[key]
	if m == nil {
		m = &sync.Mutex{}
		dstLocks[key] = m
	}
	dstLockMu.Unlock()
	m.Lock()
	return m.Unlock
}

// uniquePartPath 生成唯一的中间态路径：同目录、隐藏、保留扩展名，
// 并发写入同一目标时不会互相删掉对方的半成品。
func uniquePartPath(dst string) (string, error) {
	ext := filepath.Ext(dst)
	stem := strings.TrimSuffix(filepath.Base(dst), ext)
	f, err := os.CreateTemp(filepath.Dir(dst), "."+stem+".*.mldtmp"+ext)
	if err != nil {
		return "", err
	}
	name := f.Name()
	if cerr := f.Close(); cerr != nil {
		_ = os.Remove(name)
		return "", cerr
	}
	// 只借 CreateTemp 拿一个唯一名字，文件随后由 copyFileWithMode 以独占方式创建。
	_ = os.Remove(name)
	return name, nil
}

// ExecOptions 控制落位行为。
type ExecOptions struct {
	// DeleteSource 落位校验通过后删除源文件。默认由调用方按配置决定。
	DeleteSource bool
	// Root 非空时，落位前再确认目标解析后仍在音乐库根内。规划层只做字符串拼接，
	// 库内若有「艺人 -> 库外目录」的软链，目标会被解析到库外；这里做最后一道防线。
	Root string
	// Overwrite 允许替换目标位置已有的同名文件。只给「人工确认过」的入口用：
	// 自动流程永远不开，避免无人值守时覆盖掉别人的文件。
	// 替换顺序是「旧文件改名为备份 → 新文件就位 → 删备份」，任一步失败都回滚。
	Overwrite bool
}

// NotePart 是一条可本地化的执行说明；Text 始终保留中文兜底。
type NotePart struct {
	Text   string
	Code   string
	Params core.Obj
}

// Outcome 是单个文件的执行结果。
type Outcome struct {
	Item   Item
	Status string
	Note   string
	// Notes 给前端本地化用；Note 是这些说明拼起来的中文兜底。
	Notes []NotePart
	// Sidecars 是这次真正落位的随行文件目标路径（歌词、封面），供账本登记与撤销。
	Sidecars []string
}

func (o *Outcome) note(code, msg string, params core.Obj) {
	o.Notes = append(o.Notes, NotePart{Text: msg, Code: code, Params: params})
	o.Note = joinNote(o.Note, msg)
}

// ExecuteItem 把一个规划项落到目标路径。
func ExecuteItem(it Item, opt ExecOptions) Outcome {
	out := Outcome{Item: it}

	if it.Conflict != "" {
		out.Status = ExecSkipped
		out.note("organize_conflict_"+it.Conflict, conflictNote(it.Conflict), nil)
		return out
	}
	if it.Src == "" || it.Dst == "" || it.DstDir == "" {
		out.Status = ExecFailed
		out.note("organize_plan_missing_path", "规划结果缺少源或目标路径", nil)
		return out
	}

	before, err := os.Stat(it.Src)
	if err != nil {
		out.Status = ExecSkipped
		if errors.Is(err, fs.ErrNotExist) {
			out.note("organize_source_missing", "源文件已不存在："+err.Error(), core.Obj{"detail": err.Error()})
		} else {
			// 权限/IO 错误不能写成「不存在」：用户需要知道去授权待整理目录。
			detail := store.DescribeFSAccessError(err, filepath.Dir(it.Src), false)
			out.note("organize_source_unreadable", "无法读取源文件："+detail, core.Obj{"detail": detail})
		}
		return out
	}
	if before.IsDir() {
		out.Status = ExecSkipped
		out.note("organize_source_is_dir", "源路径是目录", nil)
		return out
	}

	// 同一目标的落位串行化：判定与提交必须是一个临界区。
	unlock := lockDstPath(it.Dst)
	defer unlock()

	// 目标已存在：默认绝不覆盖；只有人工入口显式要求时才替换。
	targetExists := false
	if dfi, err := os.Stat(it.Dst); err == nil {
		// 源与目标字符串不同，却可能是软链/硬链指向同一个文件。先判定，
		// 再处理「是否覆盖」：即使将来默认改成替换，也不能绕过这条防线。
		sameFile := os.SameFile(before, dfi)
		// 「覆盖+删源」时若源和目标同一文件，会先备份目标、新文件落位，
		// 再 os.Remove(src) 把刚落位的目标一起删掉；不覆盖时也无事可做。
		if sameFile {
			out.Status = ExecFailed
			out.note("organize_same_file", "源文件与目标指向同一个文件（软链/硬链），拒绝覆盖", nil)
			return out
		}
		if !opt.Overwrite {
			out.Status = ExecSkipped
			out.note("organize_target_exists", "目标已存在，未覆盖", nil)
			return out
		}
		targetExists = true
	} else if !errors.Is(err, fs.ErrNotExist) {
		// stat 失败不等于目标不存在：EACCES/EPERM/EIO 时继续落位，Unix 上
		// os.Rename 会直接覆盖一个实际存在的目标文件，违背「默认绝不覆盖」。
		out.Status = ExecFailed
		detail := store.DescribeFSAccessError(err, it.Dst, false)
		out.note("organize_target_stat_failed", "无法确认目标文件是否存在，未落位："+detail, core.Obj{"detail": detail})
		return out
	}

	// 符号链接边界：目标或其父目录在库内是软链、实际指向库外时，规划层的
	// 字符串拼接看不出来。这里按解析后的真实路径复核，越界一律不落位。
	if opt.Root != "" && !store.SafeInside(it.Dst, []string{opt.Root}) {
		out.Status = ExecFailed
		out.note("organize_target_outside_root", "目标解析后不在音乐库根目录内（疑似软链指向库外），未落位", nil)
		return out
	}

	if err := os.MkdirAll(it.DstDir, 0o755); err != nil {
		out.Status = ExecFailed
		detail := store.WrapDirWriteErrorDir(err, it.DstDir).Error()
		out.note("organize_mkdir_failed", "创建目标目录失败："+detail, core.Obj{"detail": detail})
		return out
	}

	part, perr := uniquePartPath(it.Dst)
	if perr != nil {
		out.Status = ExecFailed
		detail := store.WrapDirWriteErrorDir(perr, it.DstDir).Error()
		out.note("organize_temp_create_failed", "创建中间文件失败："+detail, core.Obj{"detail": detail})
		return out
	}

	if err := copyFileWithMode(it.Src, part, before.Mode()); err != nil {
		_ = os.Remove(part)
		out.Status = ExecFailed
		var se *srcReadError
		if errors.As(err, &se) {
			// 源文件读不了和「目标目录不可写」修法完全不同，必须分开说。
			detail := store.DescribeFSAccessError(se.err, filepath.Dir(it.Src), false)
			out.note("organize_source_read_failed", "读取源文件失败："+detail, core.Obj{"detail": detail})
		} else {
			detail := store.WrapDirWriteErrorDir(err, it.DstDir).Error()
			out.note("organize_copy_failed", "复制失败："+detail, core.Obj{"detail": detail})
		}
		return out
	}

	partInfo, err := os.Stat(part)
	if err != nil || partInfo.Size() != before.Size() {
		_ = os.Remove(part)
		out.Status = ExecFailed
		out.note("organize_size_mismatch", fmt.Sprintf("复制后大小不一致（源 %d）", before.Size()), core.Obj{"size": before.Size()})
		return out
	}

	// 校验：能按音频读出来，才敢让它在库里出现。
	if _, err := media.ReadAudio(part); err != nil {
		_ = os.Remove(part)
		out.Status = ExecFailed
		out.note("organize_copy_unreadable", "复制后读不出音频："+err.Error(), core.Obj{"detail": err.Error()})
		return out
	}

	// 源在复制期间被改动（别的工具正在写标签/覆盖下载）：结果不可信。
	if after, err := os.Stat(it.Src); err != nil ||
		after.Size() != before.Size() ||
		!after.ModTime().Equal(before.ModTime()) {
		_ = os.Remove(part)
		out.Status = ExecUnknown
		out.note("organize_source_changed", "复制期间源文件被改动，已丢弃副本", nil)
		return out
	}

	// 提交前二次确认：锁只护住本进程，别的进程仍可能在此期间写出同名文件。
	if _, serr := os.Stat(it.Dst); serr == nil && !targetExists {
		_ = os.Remove(part)
		out.Status = ExecSkipped
		out.note("organize_target_appeared", "提交前目标已出现（可能是别的进程刚写入），未覆盖", nil)
		return out
	}

	// 覆盖时先把旧文件挪成备份，让 rename 面对的位置是空的：
	// Windows 上 rename 不能直接顶替已存在的文件，靠这个顺序才能跨平台一致。
	backup := ""
	if targetExists {
		var berr error
		backup, berr = backupPath(it.Dst)
		if berr != nil {
			_ = os.Remove(part)
			out.Status = ExecFailed
			detail := store.WrapDirWriteErrorDir(berr, it.DstDir).Error()
			out.note("organize_backup_name_failed", "创建旧文件备份名失败："+detail, core.Obj{"detail": detail})
			return out
		}
		if err := os.Rename(it.Dst, backup); err != nil {
			_ = os.Remove(part)
			out.Status = ExecFailed
			detail := store.WrapDirWriteErrorDir(err, it.DstDir).Error()
			out.note("organize_backup_failed", "备份旧文件失败："+detail, core.Obj{"detail": detail})
			return out
		}
	}
	if err := os.Rename(part, it.Dst); err != nil {
		_ = os.Remove(part)
		if backup != "" {
			// 新文件没就位，把旧文件放回去，目标位置不能空着。
			_ = os.Rename(backup, it.Dst)
		}
		// Linux 上 rename 覆盖目标；这里再确认一次，避免误判成功。
		if _, statErr := os.Stat(it.Dst); statErr == nil {
			out.Status = ExecUnknown
			out.note("organize_commit_exists_unknown", "提交时目标已存在，结果不明："+err.Error(), core.Obj{"detail": err.Error()})
			return out
		}
		out.Status = ExecFailed
		detail := store.WrapDirWriteErrorDir(err, it.DstDir).Error()
		out.note("organize_commit_failed", "提交失败："+detail, core.Obj{"detail": detail})
		return out
	}
	if backup != "" {
		_ = os.Remove(backup)
	}

	// 新文件属主对齐源文件：降权运行时会失败，但不影响落位结果。
	store.PreserveOwner(it.Dst, it.Src)

	out.Status = ExecPlaced

	// 随行文件跟主文件一起走。失败不改变落位结论：音频已经在库里了，
	// 歌词或封面少一份只是瑕疵，写进 note 让人知道，不谎报失败。
	placed, lyricSettled, notes := placeSidecars(it)
	out.Sidecars = placed
	for _, n := range notes {
		out.note(n.Code, n.Text, n.Params)
	}

	if opt.DeleteSource {
		if err := os.Remove(it.Src); err != nil {
			detail := store.DescribeFSAccessError(err, filepath.Dir(it.Src), true)
			out.note("organize_delete_source_failed", "已落位，但删除源文件失败："+detail, core.Obj{"detail": detail})
		}
		// 歌词源跟着音频一起清掉；封面是整张专辑共用的，别删——
		// 同一专辑还有别的歌要靠它。
		// 判据必须是「歌词本身落到位」，不能用 placed 的长度：封面复制成功
		// 也会让 placed 非空，那样歌词没过去却被删掉，源目录里就再也找不回来。
		if it.Lyric != "" && lyricSettled {
			_ = os.Remove(it.Lyric)
		}
	}
	return out
}

// joinNote 拼备注，避免重复的分号与空串。
func joinNote(base, add string) string {
	if base == "" {
		return add
	}
	return base + "；" + add
}

// ErrNoPlan 表示没有可执行的项。
var ErrNoPlan = errors.New("没有可执行的整理项")

// Summary 是执行结果汇总。
type Summary struct {
	Placed  int
	Skipped int
	Failed  int
	Unknown int
}

// Count 累加一个结果。
func (s *Summary) Count(o Outcome) {
	switch o.Status {
	case ExecPlaced:
		s.Placed++
	case ExecSkipped:
		s.Skipped++
	case ExecFailed:
		s.Failed++
	case ExecUnknown:
		s.Unknown++
	}
}

// BaseName 取路径的文件名，给日志用。
func BaseName(p string) string { return filepath.Base(p) }

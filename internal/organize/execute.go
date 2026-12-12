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
	"bytes"
	"errors"
	"fmt"
	"io"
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

// placeSidecars 把歌词与封面复制到目标目录。已存在的不覆盖。
// lyricSettled 表示歌词目标确实有文件（刚复制过去或库里本来就有同名歌词），
// 只有这时删源歌词才是安全的。
func placeSidecars(it Item) (placed []string, lyricSettled bool, notes []NotePart) {
	lyricDst, coverDst := SidecarTargets(it.Dst, it.Lyric, it.Cover)
	if lyricDst != "" {
		if _, err := os.Stat(lyricDst); err == nil {
			// 「库里已有同名歌词」不能直接当成功：那份可能是旧的、甚至空占位。
			// 只有内容确实等价时，删源歌词才算安全；不同就保留源文件并写进备注。
			if sameFileContent(it.Lyric, lyricDst) {
				notes = append(notes, NotePart{
					Text: "库里已有同名歌词且内容一致，未覆盖",
					Code: "organize_lyric_same",
				})
				lyricSettled = true
			} else {
				notes = append(notes, NotePart{
					Text: "库里已有同名歌词但内容不同，保留库里的版本（源歌词未删除）",
					Code: "organize_lyric_differs",
				})
			}
		} else if err := copySidecar(it.Lyric, lyricDst); err != nil {
			notes = append(notes, sidecarCopyNote("lyric", "歌词没复制过去", err, it.Lyric, lyricDst))
		} else {
			placed = append(placed, lyricDst)
			lyricSettled = true
		}
	}
	if coverDst != "" {
		if _, err := os.Stat(coverDst); err == nil {
			notes = append(notes, NotePart{
				Text: "专辑目录已有封面，未覆盖",
				Code: "organize_cover_exists",
			})
		} else if err := copySidecar(it.Cover, coverDst); err != nil {
			notes = append(notes, sidecarCopyNote("cover", "封面没复制过去", err, it.Cover, coverDst))
		} else {
			placed = append(placed, coverDst)
		}
	}
	return placed, lyricSettled, notes
}

// sidecarCopyNote 区分「源文件读不了 / 不存在」与「目标目录写不了」：两者修法完全不同。
func sidecarCopyNote(kind, action string, err error, src, dst string) NotePart {
	// 规划到落位之间源文件被移走/删掉，属于源侧问题：不能提示成目标目录不可写。
	if errors.Is(err, fs.ErrNotExist) {
		return NotePart{
			Text:   action + "（源文件不存在，可能已被移动或删除）：" + src,
			Code:   "organize_" + kind + "_source_missing",
			Params: core.Obj{"path": src},
		}
	}
	if errors.Is(err, fs.ErrExist) {
		// 目标是在「检查不存在」之后、发布之前才出现的：没有覆盖它，源文件也还在。
		return NotePart{
			Text:   action + "（复制期间目标位置出现了同名文件，未覆盖，源文件保留）：" + dst,
			Code:   "organize_" + kind + "_target_appeared",
			Params: core.Obj{"path": dst},
		}
	}
	var se *srcReadError
	if errors.As(err, &se) {
		detail := store.DescribeFSAccessError(se.err, filepath.Dir(src), false)
		return NotePart{
			Text:   action + "（源文件不可读）：" + detail,
			Code:   "organize_" + kind + "_source_unreadable",
			Params: core.Obj{"detail": detail},
		}
	}
	detail := store.WrapDirWriteError(err, dst).Error()
	return NotePart{
		Text:   action + "：" + detail,
		Code:   "organize_" + kind + "_copy_failed",
		Params: core.Obj{"detail": detail},
	}
}

// sameFileContent 判断两个文件内容是否完全相同（先比大小，再逐字节比）。
// 用于「库里已有同名歌词」时决定能否删源：大小不同直接判定不同，避免白读文件。
func sameFileContent(a, b string) bool {
	sa, err := os.Stat(a)
	if err != nil {
		return false
	}
	sb, err := os.Stat(b)
	if err != nil || sa.Size() != sb.Size() {
		return false
	}
	ba, err := os.ReadFile(a) // #nosec G304 -- 两边路径都由整理规划器校验过（库内/待整理内）
	if err != nil {
		return false
	}
	bb, err := os.ReadFile(b) // #nosec G304 -- 同上
	if err != nil {
		return false
	}
	return bytes.Equal(ba, bb)
}

// copySidecar 复制小文件：先写隐藏半成品，再以不覆盖目标的方式发布，避免中断留下半个封面。
func copySidecar(src, dst string) error {
	st, err := os.Stat(src)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return &srcReadError{err: err}
	}
	part, err := uniquePartPath(dst)
	if err != nil {
		return err
	}
	if err := copyFileWithMode(src, part, st.Mode()); err != nil {
		_ = os.Remove(part)
		return err
	}
	if err := publishNoReplace(part, dst); err != nil {
		_ = os.Remove(part)
		return err
	}
	return nil
}

// publishNoReplace 把已经写完的临时文件发布到最终名，但绝不覆盖发布瞬间
// 才出现的同名目标。placeSidecars 的 Stat 检查与这里的发布之间存在竞态：
// 用户/其他任务可能在两步之间创建同名歌词或封面，直接 Rename 会覆盖它。
//
// 优先用硬链接（原子地“目标不存在才成功”）；文件系统不支持硬链接时，
// 退回 O_EXCL 创建再复制，至少保证不会覆盖已有目标。
func publishNoReplace(part, dst string) error {
	if err := os.Link(part, dst); err == nil {
		_ = os.Remove(part)
		return nil
	} else if errors.Is(err, fs.ErrExist) {
		return err
	}
	st, err := os.Stat(part)
	if err != nil {
		return err
	}
	in, err := os.Open(part) // #nosec G304 -- part 是 copySidecar 刚创建的本次中间文件
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, st.Mode()) // #nosec G304 -- dst 由 placeSidecars 生成并已做目录校验
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dst)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(dst)
		return closeErr
	}
	_ = os.Remove(part)
	return nil
}

func conflictNote(conflict string) string {
	switch conflict {
	case "exists":
		return "目标已存在（覆盖策略尚未开放），跳过"
	case "dup":
		return "同一批里另有文件已占该目标，跳过"
	case "unknown":
		return "标签缺专辑/艺人/标题，路径会落到「未知…」目录，先补标签再整理"
	default:
		return "冲突，跳过"
	}
}

// backupPath 生成覆盖前的旧文件暂存名：隐藏、带 .mldbak 标记、随机后缀。
// 不再使用固定名字，也不删除同名文件：用户自己恰好有 .歌名.mldbak.ext 时，
// 旧实现会把它当成本次备份删掉，崩溃后连唯一副本都没有了。
func backupPath(dst string) (string, error) {
	ext := filepath.Ext(dst)
	stem := strings.TrimSuffix(filepath.Base(dst), ext)
	f, err := os.CreateTemp(filepath.Dir(dst), "."+stem+".mldbak-*"+ext)
	if err != nil {
		return "", err
	}
	name := f.Name()
	if cerr := f.Close(); cerr != nil {
		_ = os.Remove(name)
		return "", cerr
	}
	// 只借 CreateTemp 占一个唯一名字；rename 前必须移走占位文件，
	// 否则 Windows 上 rename 不能覆盖已存在目标。
	if err := os.Remove(name); err != nil {
		return "", err
	}
	return name, nil
}

// srcReadError 标记「源文件读不了」：调用方要按源目录给授权提示，
// 不能笼统地包装成「目标目录不可写」。
type srcReadError struct {
	err error
}

func (e *srcReadError) Error() string { return e.err.Error() }
func (e *srcReadError) Unwrap() error { return e.err }

// copyFileWithMode 把 src 整份复制到 dst（dst 由调用方保证不存在）。
func copyFileWithMode(srcPath, dstPath string, mode os.FileMode) error {
	if mode == 0 {
		mode = 0o644
	}
	src, err := os.Open(srcPath) // #nosec G304 -- srcPath 为规划器给出的待整理文件
	if err != nil {
		return &srcReadError{err: err}
	}
	defer src.Close()
	if st, err := src.Stat(); err != nil {
		return &srcReadError{err: err}
	} else if st.IsDir() {
		// Linux 的 io.Copy 可能走 copy_file_range，把 EISDIR 报成目标 write 错误；
		// 在进入复制前先识别源目录，统一按源读取错误处理。
		return &srcReadError{err: fmt.Errorf("源路径是目录：%s", srcPath)}
	}

	// #nosec G304 -- dstPath 由规划器在音乐库根目录下拼出，且带固定中间后缀
	dst, err := os.OpenFile(dstPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode.Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		// io.Copy 的读错误来自源文件（*fs.PathError Op=read），必须按源目录提示，
		// 否则调用方会误报成「目标目录不可写」。
		var pe *fs.PathError
		if errors.As(err, &pe) && pe.Op == "read" {
			return &srcReadError{err: err}
		}
		return err
	}
	if err := dst.Sync(); err != nil {
		_ = dst.Close()
		return err
	}
	return dst.Close()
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

// RevertItem 把已落位的文件搬回源路径。撤销也走同一套校验：
// 复制成半成品、校验可读、再提交、最后删掉库里的那份。
// root 用来界定「清理空目录」的上界，绝不越过音乐库根。
// srcDirs 是允许的源目录白名单（待整理目录 + 音乐目录）：账本里的 Src 正常
// 由服务端生成、可信，但撤销本质是「往 Src 方向写文件」，一旦账本被污染
// （旧版本迁移、手工改 intake.json），这里就成了任意路径写入，所以落位
// 目标必须再走一次 SafeInside。
func RevertItem(src, dst, root string, srcDirs []string, expectSize int64) error {
	if src == "" || dst == "" {
		return errors.New("记录缺少源或目标路径")
	}
	if !store.SafeInside(src, srcDirs) {
		return errors.New("记录里的源路径不在待整理目录或音乐目录内，已拒绝撤销")
	}
	st, err := os.Stat(dst)
	if err != nil {
		return fmt.Errorf("库里的文件已不存在：%w", err)
	}
	// 撤销只按路径搬文件是不够的：这条路径后来被「覆盖入库」换成了另一首歌，
	// 旧记录还指着它，搬走的就是别人的文件。大小对不上直接拒绝。
	if expectSize > 0 && st.Size() != expectSize {
		return fmt.Errorf("库里该路径的文件已不是当初入库的那一首（当前 %d 字节，入库记录 %d 字节），已拒绝撤销，以免搬错歌", st.Size(), expectSize)
	}
	it := Item{
		Src:     dst,
		DstDir:  filepath.Dir(src),
		Dst:     src,
		DstName: filepath.Base(src),
	}
	out := ExecuteItem(it, ExecOptions{DeleteSource: true})
	if out.Status != ExecPlaced {
		if out.Note == "" {
			out.Note = out.Status
		}
		return errors.New(out.Note)
	}
	PruneEmptyDirs(filepath.Dir(dst), root)
	return nil
}

// RevertSidecars 把随行文件从库里退回原目录：保持原文件名，目标已存在就跳过。
// 返回真退回去的路径、留在库里的路径、以及「专辑共用封面」的路径。
//
// 封面不属于单条记录：整理时只有第一首会把它复制进专辑目录，后面同专辑的曲目
// 都靠这一份。撤销任何一条都把 cover.jpg 搬走，会让仍在库里的整张专辑失去封面，
// 且库里没有副本，所以封面一律不退还，只在返回值里说明。
func RevertSidecars(sidecars []string, srcDir string) (moved, kept, shared []string) {
	for _, sc := range sidecars {
		if IsAlbumCoverName(filepath.Base(sc)) {
			shared = append(shared, sc)
			continue
		}
		dst := filepath.Join(srcDir, filepath.Base(sc))
		if _, err := os.Stat(dst); err == nil {
			kept = append(kept, sc)
			continue
		}
		if err := os.MkdirAll(srcDir, 0o755); err != nil {
			kept = append(kept, sc)
			continue
		}
		if err := os.Rename(sc, dst); err != nil {
			kept = append(kept, sc)
			continue
		}
		moved = append(moved, dst)
	}
	return moved, kept, shared
}

// IsAlbumCoverName 判断随行文件是不是专辑级封面（整张专辑共用，撤销时不能搬走）。
var albumCoverNames = map[string]bool{
	"cover.jpg": true, "cover.jpeg": true, "cover.png": true, "cover.webp": true,
	"folder.jpg": true, "folder.jpeg": true, "folder.png": true,
	"album.jpg": true, "album.jpeg": true, "album.png": true, "front.jpg": true,
}

func IsAlbumCoverName(base string) bool {
	base = strings.ToLower(strings.TrimSpace(base))
	if albumCoverNames[base] {
		return true
	}
	// 兼容「专辑名 - cover.jpg」这类命名。
	switch filepath.Ext(base) {
	case ".jpg", ".jpeg", ".png", ".webp":
		return strings.HasPrefix(base, "cover")
	}
	return false
}

// PruneEmptyDirs 从 dir 往上删空目录，到 root 为止（不删 root 本身）。
// 搬移/撤销之后调用：只删空的，有文件就不动，绝不越过音乐库根。
func PruneEmptyDirs(dir, root string) {
	root = filepath.Clean(root)
	for {
		dir = filepath.Clean(dir)
		if dir == root || dir == "." || dir == string(os.PathSeparator) {
			return
		}
		if !strings.HasPrefix(dir, root+string(os.PathSeparator)) {
			return
		}
		ents, err := os.ReadDir(dir)
		if err != nil || len(ents) > 0 {
			return
		}
		if err := os.Remove(dir); err != nil {
			return
		}
		dir = filepath.Dir(dir)
	}
}

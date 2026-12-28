package organize

// 执行层：把规划结果真正落到盘上。
//
// 边界（和规划层一样硬）：
//   - 只处理目标不存在的项；同名冲突只有在调用方按覆盖策略明确放行
//     （Conflict=exists + Verdict=replace）时才替换，其余冲突一律跳过。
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
	"syscall"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/filetx"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/storage"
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
// 统一复用 store.LockPath：它会解析软链并归一 Windows 大小写，
// 与标签写入/歌词修复使用同一套锁键，避免经软链的两个目标路径各拿一把锁。

// errOverwriteExchangeUndoFailed 表示并发目标交换后无法原子换回：此时目标位置
// 已是新文件、被挤出的文件仍在 r.part，必须保留两处路径交人工确认，不能删 part。
var errOverwriteExchangeUndoFailed = filetx.ErrExchangeUndoFailed

// ErrLeaseExpired 表示手动写入槽位的租约已失效：长文件复制必须停止并丢弃
// 半成品，不能在没有互斥保护的情况下继续发布到曲库。
var ErrLeaseExpired = errors.New(core.ManualWriteLeaseShort)

var (
	// 覆盖发布/回滚保留为可替换入口，测试可注入失败以验证回滚判定；生产复用 filetx 平台原语。
	overwritePublish func(src, dst, backup string) error = filetx.PublishOverwrite
	overwriteRestore                                     = filetx.RestoreOverwrite
)

func lockItemPaths(it Item) func() {
	// 同时锁源和目标：改标签/写歌词只锁单个文件，若整理只锁目标，
	// 复制期间源文件可能被原地重写，落位后再删源就会丢掉新写入的内容。
	return store.LockPaths(it.Src, it.Dst, it.Lyric, it.Cover)
}

// ExecOptions 控制落位行为。
type ExecOptions struct {
	// DeleteSource 落位校验通过后删除源文件。默认由调用方按配置决定。
	DeleteSource bool
	// Root 非空时，落位前再确认目标解析后仍在音乐库根内。规划层只做字符串拼接，
	// 库内若有「艺人 -> 库外目录」的软链，目标会被解析到库外；这里做最后一道防线。
	Root string
	// Overwrite 允许替换目标位置已有的同名文件，只给按覆盖策略明确放行的入口用：
	// 人工确认过的单条入库，或规划阶段判定 Conflict=exists + Verdict=replace 的
	// 整理/自动入库；skip/dup/unknown 冲突不会被放行。
	// 替换顺序是「旧文件改名为备份 → 新文件就位 → 删备份」，任一步失败都回滚。
	Overwrite bool
	// Alive 可选的手动写入租约检查回调；返回 false 表示槽位已被心跳回收，
	// 长复制会中止并删除半成品，不会在失去互斥保护后继续提交。
	Alive func() bool
}

// NotePart 是一条可本地化的执行说明；Text 始终保留中文兜底。
type NotePart struct {
	Text   string
	Code   string
	Params model.NoteParams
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
	// TargetMayBeNew 表示 Status=unknown 时目标位置可能已经是本次的新文件
	// （例如覆盖发布失败后目标仍存在、或交换未能回退）。调用方必须保留预写日志、
	// 把新记录登记为待核对并作废旧账本里指向同一目标的记录，避免旧记录被撤销时
	// 把新文件搬走。
	TargetMayBeNew bool
}

// AddNote 追加一条执行说明，保留此前已记录的备注。
func (o *Outcome) AddNote(code, msg string, params model.NoteParams) {
	o.Notes = append(o.Notes, NotePart{Text: msg, Code: code, Params: params})
	o.Note = joinNote(o.Note, msg)
}

// execRun 是单个规划项的执行状态：源文件信息、中间文件路径与覆盖备份。
// 分阶段返回 false 表示已经写了结论，调用方直接收尾。
type execRun struct {
	it  Item
	opt ExecOptions
	out Outcome
	// before 是源文件的 stat 结果，用于大小与修改时间比对、权限继承。
	before       os.FileInfo
	part         string
	targetExists bool
	// targetBefore 是规划/检查时目标的快照，覆盖提交前复核目标未被替换。
	targetBefore os.FileInfo
	// lyricBefore 是开始落位前源歌词的快照，删源前复核歌词未被外部修改。
	lyricBefore os.FileInfo
	backup      string
	// lyricSettled 表示歌词随行文件确实落位，删源歌词只在它为真时执行。
	lyricSettled bool
}

// ExecuteItem 把一个规划项落到目标路径。
//
// 阶段顺序即安全顺序：规划是否完整 → 源文件是否可读 → 目标是否已有文件
// （含软链同源判定）→ 是否在库内 → 建目录 → 复制并校验副本 → 源是否在
// 复制期间被改 → 备份旧文件后 rename 提交 → 随行文件 → 删源。
// 任一步失败都在「目标位置」上保持原状。
func ExecuteItem(it Item, opt ExecOptions) Outcome {
	r := &execRun{it: it, opt: opt, out: Outcome{Item: it}}
	if !r.checkPlan() {
		return r.out
	}
	if !r.statSource() {
		return r.out
	}
	// 同一源/目标（含歌词、封面）的落位串行化：判定、复制与删源必须是一个临界区。
	unlock := lockItemPaths(it)
	defer unlock()
	r.snapshotLyric()
	if !r.checkTarget() || !r.checkRoot() {
		return r.out
	}
	if !r.checkLease() || !r.makePart() {
		return r.out
	}
	if !r.checkSourceStable() || !r.checkLease() || !r.commit() {
		return r.out
	}
	if !r.leaseAliveAfterCommit("音频已落位，但" + core.ManualWriteLeaseShort + "，随行文件未复制且源文件未删除") {
		return r.out
	}
	r.placeSidecars()
	if !r.leaseAliveAfterCommit("音频已落位，但" + core.ManualWriteLeaseShort + "，源文件未删除") {
		return r.out
	}
	r.deleteSource()
	return r.out
}

// checkLease 在手动写入槽位失效后中止执行并清理中间文件。
func (r *execRun) checkLease() bool {
	if r.opt.Alive == nil || r.opt.Alive() {
		return true
	}
	if r.part != "" {
		_ = os.Remove(r.part)
		r.part = ""
	}
	return r.fail("manual_write_lease_expired", core.ManualWriteLeaseMsg, nil)
}

// fail/skip/unknown 写结论并返回 false，省掉每个分支里三行重复赋值。
func (r *execRun) fail(code, msg string, params model.NoteParams) bool {
	r.out.Status = ExecFailed
	r.out.AddNote(code, msg, params)
	return false
}

func (r *execRun) skip(code, msg string, params model.NoteParams) bool {
	r.out.Status = ExecSkipped
	r.out.AddNote(code, msg, params)
	return false
}

func (r *execRun) unknown(code, msg string, params model.NoteParams) bool {
	r.out.Status = ExecUnknown
	r.out.AddNote(code, msg, params)
	return false
}

func (r *execRun) checkPlan() bool {
	if r.it.Blocked {
		if r.it.Conflict == "unknown" && r.it.conflictCode == conflictCodeTargetStatUnknown {
			return r.skip("organize_target_stat_failed", r.it.Reason+"，未落位", model.NoteParams{"detail": r.it.Reason})
		}
		if r.it.Conflict == "unknown" && r.it.conflictCode == conflictCodeTargetParentNotDir {
			return r.skip("organize_mkdir_failed", "创建目标目录失败："+r.it.Reason+"，未落位",
				model.NoteParams{"detail": r.it.Reason, "dir": r.it.DstDir})
		}
		return r.skip("organize_conflict_unknown", conflictNote("unknown"), nil)
	}
	if r.it.Conflict != "" {
		// 只有规划器按 quality/always 明确判为 replace 的同名冲突，且调用方把
		// 覆盖策略传成 Overwrite=true 时才放行；dup/unknown 与 skip* 永不覆盖。
		if r.it.Conflict == "exists" && r.it.Verdict == "replace" && r.opt.Overwrite {
			return true
		}
		return r.skip("organize_conflict_"+r.it.Conflict, conflictNote(r.it.Conflict), nil)
	}
	if r.it.Src == "" || r.it.Dst == "" || r.it.DstDir == "" {
		return r.fail("organize_plan_missing_path", "规划结果缺少源或目标路径", nil)
	}
	return true
}

func (r *execRun) statSource() bool {
	before, err := os.Stat(r.it.Src)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return r.skip("organize_source_missing", "源文件已不存在："+err.Error(), model.NoteParams{"detail": err.Error()})
		}
		// 权限/IO 错误不能写成「不存在」：用户需要知道去授权待整理目录。
		detail := storage.DescribeFSAccessError(err, filepath.Dir(r.it.Src), false)
		return r.skip("organize_source_unreadable", "无法读取源文件："+detail, model.NoteParams{"detail": detail})
	}
	if before.IsDir() {
		return r.skip("organize_source_is_dir", "源路径是目录", nil)
	}
	r.before = before
	return true
}

// checkTarget 判定目标位置：已存在时默认绝不覆盖；只有覆盖策略明确放行
// （人工确认，或规划阶段判为 exists + replace 的整理/自动入库）才替换。
func (r *execRun) checkTarget() bool {
	dfi, err := os.Stat(r.it.Dst)
	if err == nil {
		// 目标位置是目录（空/非空）都不能落位：覆盖模式会把整个目录改名备份，
		// 提交后删备份删不干净，非空目录会永久留在隐藏备份名下。
		if dfi.IsDir() {
			return r.fail("organize_target_is_dir", "目标位置已是目录，未落位", model.NoteParams{"dir": r.it.Dst})
		}
		// 源与目标字符串不同，却可能是软链/硬链指向同一个文件。先判定，
		// 再处理「是否覆盖」：即使将来默认改成替换，也不能绕过这条防线。
		// 「覆盖+删源」时若源和目标同一文件，会先备份目标、新文件落位，
		// 再 os.Remove(src) 把刚落位的目标一起删掉；不覆盖时也无事可做。
		if os.SameFile(r.before, dfi) {
			return r.fail("organize_same_file", "源文件与目标指向同一个文件（软链/硬链），拒绝覆盖", nil)
		}
		if !r.opt.Overwrite {
			return r.skip("organize_target_exists", "目标已存在，未覆盖", nil)
		}
		r.targetExists = true
		r.targetBefore = dfi
		return true
	}
	// 目标目录位置被一个同名普通文件占住时，stat 子路径会失败；Windows 上这种
	// 失败与普通「路径还不存在」都会同时匹配 ENOTDIR / fs.ErrNotExist，不能直接
	// 按错误类型区分，要向上找最近存在的祖先确认是否被普通文件挡路。
	if errors.Is(err, syscall.ENOTDIR) || errors.Is(err, fs.ErrNotExist) {
		if PathBlockedByFile(r.it.Dst) {
			return r.fail("organize_mkdir_failed", "创建目标目录失败：目标目录位置已有同名文件占住，未落位", model.NoteParams{"detail": "目标目录位置已有同名文件占住", "dir": r.it.DstDir})
		}
		return true
	}
	// stat 失败不等于目标不存在：EACCES/EPERM/EIO 时继续落位，Unix 上
	// os.Rename 会直接覆盖一个实际存在的目标文件，违背「默认绝不覆盖」。
	detail := storage.DescribeFSAccessError(err, r.it.Dst, false)
	return r.fail("organize_target_stat_failed", "无法确认目标文件是否存在，未落位："+detail, model.NoteParams{"detail": detail})
}

// PathBlockedByFile 判断目标路径的某个已存在祖先是不是普通文件（或其它
// 非目录节点），导致其下子路径必然无法创建。用于区分「目录还没建」与
// 「父路径被同名文件占住」；Windows 上被文件挡路时 stat 返回 ErrNotExist，
// 单看错误类型区分不出来，规划与改路径都要复用这层判断。
func PathBlockedByFile(path string) bool {
	dir := filepath.Dir(path)
	for {
		fi, err := os.Stat(dir)
		if err == nil {
			return !fi.IsDir()
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

// checkRoot 复核软链边界：目标或其父目录在库内是软链、实际指向库外时，
// 规划层的字符串拼接看不出来，越界一律不落位。库内软链专辑目录指向另一卷
// 属于受支持布局，按逻辑路径仍在库根内放行；库外逻辑路径仍拒绝。
func (r *execRun) checkRoot() bool {
	if r.opt.Root == "" || store.NewRootPolicy([]string{r.opt.Root}).CheckLoose(r.it.Dst).Allow {
		return true
	}
	return r.fail("organize_target_outside_root", "目标解析后不在音乐库根目录内（疑似软链指向库外），未落位", nil)
}

// makePart 建目录 → 复制到中间文件 → 校验副本（大小与可解码音频）。
// 中间文件用随机后缀：复制期间任何失败都只删自己，不碰目标位置。
func (r *execRun) makePart() bool {
	if err := os.MkdirAll(r.it.DstDir, 0o755); err != nil { // #nosec G301 -- 同上：整理出来的目标目录要给播放器读
		detail := storage.WrapDirWriteErrorDir(err, r.it.DstDir).Error()
		return r.fail("organize_mkdir_failed", "创建目标目录失败："+detail, model.NoteParams{"detail": detail})
	}
	part, perr := reservePartPath(r.it.Dst)
	if perr != nil {
		detail := storage.WrapDirWriteErrorDir(perr, r.it.DstDir).Error()
		return r.fail("organize_temp_create_failed", "创建中间文件失败："+detail, model.NoteParams{"detail": detail})
	}
	r.part = part
	if err := copyFileWithModeCheckedAlive(r.it.Src, part, r.before.Mode(), r.before, r.opt.Alive); err != nil {
		_ = os.Remove(part)
		if errors.Is(err, ErrLeaseExpired) {
			return r.fail("manual_write_lease_expired", core.ManualWriteLeaseMsg, nil)
		}
		var se *srcReadError
		if errors.As(err, &se) {
			// 源文件读不了和「目标目录不可写」修法完全不同，必须分开说。
			detail := storage.DescribeFSAccessError(se.err, filepath.Dir(r.it.Src), false)
			return r.fail("organize_source_read_failed", "读取源文件失败："+detail, model.NoteParams{"detail": detail})
		}
		detail := storage.WrapDirWriteErrorDir(err, r.it.DstDir).Error()
		return r.fail("organize_copy_failed", "复制失败："+detail, model.NoteParams{"detail": detail})
	}
	partInfo, err := os.Stat(part)
	if err != nil || partInfo.Size() != r.before.Size() {
		_ = os.Remove(part)
		return r.fail("organize_size_mismatch", fmt.Sprintf("复制后大小不一致（源 %d）", r.before.Size()), model.NoteParams{"size": r.before.Size()})
	}
	// 校验：能按音频读出来，才敢让它在库里出现。
	if _, err := media.ReadAudio(part); err != nil {
		_ = os.Remove(part)
		return r.fail("organize_copy_unreadable", "复制后读不出音频："+err.Error(), model.NoteParams{"detail": err.Error()})
	}
	return true
}

// checkSourceStable 确认源文件在复制期间没被改动（别的工具正在写标签/覆盖
// 下载时，副本内容不可信；路径被替换成另一个 inode 也要识别出来）。
func (r *execRun) checkSourceStable() bool {
	same, err := sourceStillOriginal(r.it.Src, r.before)
	if err == nil && same {
		return true
	}
	_ = os.Remove(r.part)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return r.unknown("organize_source_changed", "复制期间源文件被改动或无法确认状态，已丢弃副本", model.NoteParams{"detail": err.Error()})
	}
	return r.unknown("organize_source_changed", "复制期间源文件被改动或替换，已丢弃副本", nil)
}

// commit 把中间文件挪到目标位置；需要覆盖时先备份旧文件。
//
// 非覆盖路径用 filetx.PublishNoReplace 原子发布（硬链接优先，否则 O_EXCL 复制），
// 绝不覆盖发布瞬间才出现的同名目标；覆盖路径先把旧文件挪成备份，让 rename
// 面对的位置是空的，Windows 上 rename 不能直接顶替已存在的文件，靠这个顺序跨平台一致。
func (r *execRun) commit() bool {
	if !r.checkLease() {
		return false
	}
	if _, serr := os.Stat(r.it.Dst); serr == nil && !r.targetExists {
		_ = os.Remove(r.part)
		return r.skip("organize_target_appeared", "提交前目标已出现（可能是别的进程刚写入），未覆盖", nil)
	}
	if r.targetExists {
		same, err := r.targetStillOriginal()
		if err != nil || !same {
			_ = os.Remove(r.part)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				detail := storage.DescribeFSAccessError(err, r.it.Dst, false)
				return r.unknown("organize_target_changed", "无法确认覆盖目标是否仍为规划时的文件，已丢弃副本，未覆盖："+detail, model.NoteParams{"detail": detail})
			}
			return r.skip("organize_target_changed", "覆盖目标在提交前已被替换或移除，未覆盖", nil)
		}
	}
	if r.targetExists && !r.backupOld() {
		return false
	}
	if r.targetExists {
		if err := overwritePublish(r.part, r.it.Dst, r.backup); err != nil {
			return r.failOverwritePublish(err)
		}
	} else {
		// 原子不覆盖发布：发布瞬间目标才出现则跳过，不顶替它。
		if err := filetx.PublishNoReplace(r.part, r.it.Dst); err != nil {
			if errors.Is(err, fs.ErrExist) {
				_ = os.Remove(r.part)
				return r.skip("organize_target_appeared", "提交前目标已出现（可能是别的进程刚写入），未覆盖", nil)
			}
			_ = os.Remove(r.part)
			detail := storage.WrapDirWriteErrorDir(err, r.it.DstDir).Error()
			return r.fail("organize_commit_failed", "提交失败："+detail, model.NoteParams{"detail": detail})
		}
	}
	if r.backup != "" {
		if err := os.Remove(r.backup); err != nil && !errors.Is(err, fs.ErrNotExist) {
			// 备份没删掉：留在隐藏 .mldbak 名下，记一条备注，不判落位失败。
			r.out.AddNote("organize_backup_left", "旧文件备份未清理："+r.backup, model.NoteParams{"backup": r.backup})
		}
	}
	// 新文件属主对齐源文件：降权运行时会失败，但不影响落位结果。
	store.PreserveOwner(r.it.Dst, r.it.Src)
	r.out.Status = ExecPlaced
	return true
}

// failOverwritePublish 处理覆盖发布失败后的回滚与结果判定：回滚成功是明确 failed，
// 只有回滚失败/目标状态无法判断才 unknown，并把备份路径交给用户。
func (r *execRun) failOverwritePublish(err error) bool {
	if errors.Is(err, errOverwriteExchangeUndoFailed) {
		// 交换没能换回：目标位置是我们的新文件，被挤出的并发文件还在 r.part；
		// 删 part 或覆盖回去都会丢现场，只能报 unknown 并保留备份/挤出文件路径。
		params := model.NoteParams{"detail": err.Error()}
		if r.backup != "" {
			params["backup"] = r.backup
		}
		if r.part != "" {
			params["displaced"] = r.part
		}
		r.out.TargetMayBeNew = true
		return r.unknown("organize_commit_exists_unknown", "提交时目标被并发替换且交换未能回退，结果不明："+err.Error(), params)
	}
	_ = os.Remove(r.part)
	rolledBack := false
	if r.backup != "" {
		if sameExistingFile(r.backup, r.it.Dst) {
			// 硬链接备份与目标仍是同一旧文件（例如 Linux 交换发布在系统调用前失败）：
			// 目标本来就没被换过，删掉多余备份即视为回滚完成。
			_ = os.Remove(r.backup)
			rolledBack = true
		} else if rbErr := overwriteRestore(r.backup, r.it.Dst); rbErr == nil {
			// 新文件没就位，把旧文件放回去，目标位置不能空着。
			// 回滚也可能失败（跨设备、权限、目标被新建），下面要把备份路径告诉用户。
			rolledBack = true
		}
	}
	detail := storage.WrapDirWriteErrorDir(err, r.it.DstDir).Error()
	if rolledBack {
		// 旧文件已回到原位：结果明确是提交失败，可安全重试；不能因为目标存在误报 unknown。
		return r.fail("organize_commit_failed", "提交失败（已恢复原文件）："+detail, model.NoteParams{"detail": detail})
	}
	if _, statErr := os.Stat(r.it.Dst); statErr == nil {
		// 发布失败后目标位置仍有文件（并发写入或回滚失败）：无法判断是哪一份，交人工确认。
		params := model.NoteParams{"detail": err.Error()}
		if r.backup != "" {
			params["backup"] = r.backup
		}
		r.out.TargetMayBeNew = true
		return r.unknown("organize_commit_exists_unknown", "提交时目标已存在，结果不明："+err.Error(), params)
	}
	if r.backup != "" {
		// 回滚失败且目标位置为空：原文件只剩隐藏备份，必须明确告知人工移回。
		msg := "提交失败且原文件未能自动恢复；原文件已备份到 " + r.backup + "，请手动移回"
		return r.unknown("organize_commit_rollback_failed", msg,
			model.NoteParams{"backup": r.backup, "detail": detail})
	}
	return r.fail("organize_commit_failed", "提交失败："+detail, model.NoteParams{"detail": detail})
}

// sameExistingFile 判断两个路径当前是否指向同一个文件（硬链接/同一 inode）。
func sameExistingFile(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false
	}
	return os.SameFile(ai, bi)
}

// backupOld 生成备份名并把旧目标挪过去；失败时中间文件一并删除。
//
// 非 Windows 上优先用硬链接建备份：旧文件仍留在原位，后面的 os.Rename 是原子
// 顶替，进程在「挪走旧文件」和「改名新文件」之间被杀也不会出现目标为空、只剩
// 隐藏备份的状态。Windows 的改名不能顶替已存在目标，只能
// 先挪走，维持原路径。
func (r *execRun) backupOld() bool {
	backup, berr := backupPath(r.it.Dst)
	if berr != nil {
		_ = os.Remove(r.part)
		detail := storage.WrapDirWriteErrorDir(berr, r.it.DstDir).Error()
		return r.fail("organize_backup_name_failed", "创建旧文件备份名失败："+detail, model.NoteParams{"detail": detail})
	}
	if linked, lerr := linkBackup(r.it.Dst, backup); lerr != nil {
		_ = os.Remove(r.part)
		detail := storage.WrapDirWriteErrorDir(lerr, r.it.DstDir).Error()
		return r.fail("organize_backup_failed", "备份旧文件失败："+detail, model.NoteParams{"detail": detail})
	} else if linked {
		r.backup = backup
		return true
	}
	if err := atomicfs.RenameRetry(r.it.Dst, backup); err != nil {
		_ = os.Remove(r.part)
		detail := storage.WrapDirWriteErrorDir(err, r.it.DstDir).Error()
		return r.fail("organize_backup_failed", "备份旧文件失败："+detail, model.NoteParams{"detail": detail})
	}
	r.backup = backup
	return true
}

// deleteSource 落在 DeleteSource 模式的收尾：删音频源与它的歌词源。
func (r *execRun) deleteSource() {
	if !r.opt.DeleteSource {
		return
	}
	if !leaseAlive(r.opt.Alive) {
		r.noteLeaseAfterCommit("音频已落位，但" + core.ManualWriteLeaseShort + "，源文件未删除")
		return
	}
	audioRemoved := false
	// 删除前按路径再复核 inode/大小/mtime：提交与随行文件处理期间源路径可能被
	// 外部替换，不能把新换进来的文件删掉。源已不在视为已删除，后续歌词清理照旧。
	same, checkErr := sourceStillOriginal(r.it.Src, r.before)
	switch {
	case checkErr != nil && errors.Is(checkErr, fs.ErrNotExist):
		audioRemoved = true
	case checkErr != nil:
		detail := storage.DescribeFSAccessError(checkErr, filepath.Dir(r.it.Src), true)
		r.out.AddNote("organize_source_check_failed", "已落位，但无法确认源文件状态，未删除："+detail, model.NoteParams{"detail": detail})
	case !same:
		r.out.AddNote("organize_source_changed_kept", "已落位，但源文件在提交后已被替换或修改，已保留当前源文件", nil)
	default:
		if err := os.Remove(r.it.Src); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				audioRemoved = true
			} else {
				detail := storage.DescribeFSAccessError(err, filepath.Dir(r.it.Src), true)
				r.out.AddNote("organize_delete_source_failed", "已落位，但删除源文件失败："+detail, model.NoteParams{"detail": detail})
			}
		} else {
			audioRemoved = true
		}
	}
	if r.it.Lyric != "" && r.lyricSettled {
		if !leaseAlive(r.opt.Alive) {
			r.noteLeaseAfterCommit("音频已落位，但" + core.ManualWriteLeaseShort + "，源歌词未删除")
			return
		}
		r.deleteSourceLyric(audioRemoved)
	}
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

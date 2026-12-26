package organize

// 随行文件（封面/歌词）搬运：占位、冲突、备份与不覆盖发布。
import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/storage"
)

// placeSidecars 随行文件跟主文件一起走。失败不改变落位结论：音频已经在库里
// 了，歌词或封面少一份只是瑕疵，写进 note 让人知道，不谎报失败。
func (r *execRun) placeSidecars() {
	placed, lyricSettled, notes := placeSidecarsAlive(r.it, r.opt.Alive)
	r.out.Sidecars = placed
	for _, n := range notes {
		r.out.AddNote(n.Code, n.Text, n.Params)
	}
	r.lyricSettled = lyricSettled
}

// leaseAliveAfterCommit 在提交成功后复核租约：此时文件已落位，不能再改判
// failed/unknown，只跳过随行文件与删源等后续破坏性步骤，并在结果中留说明。
func (r *execRun) leaseAliveAfterCommit(msg string) bool {
	if leaseAlive(r.opt.Alive) {
		return true
	}
	r.noteLeaseAfterCommit(msg)
	return false
}

func (r *execRun) noteLeaseAfterCommit(msg string) {
	for _, n := range r.out.Notes {
		if n.Code == "manual_write_lease_expired" {
			return
		}
	}
	r.out.AddNote("manual_write_lease_expired", msg, nil)
}

// placeSidecarsAlive 把歌词与封面复制到目标目录。已存在的不覆盖。
// 在随行文件搬运前后检查租约；租约失效时停止后续复制，
// 不把尚未完成写入的文件标记为已就绪。
func placeSidecarsAlive(it Item, alive func() bool) (placed []string, lyricSettled bool, notes []NotePart) {
	lyricDst, coverDst := SidecarTargets(it.Dst, it.Lyric, it.Cover)
	if lyricDst != "" {
		if !leaseAlive(alive) {
			return placed, lyricSettled, appendSidecarLeaseNote(notes)
		}
		p, settled, n := placeLyricAlive(it.Lyric, lyricDst, alive)
		placed = append(placed, p...)
		lyricSettled = settled
		notes = append(notes, n...)
		if hasLeaseExpiredNote(n) || !leaseAlive(alive) {
			return placed, lyricSettled, appendSidecarLeaseNote(notes)
		}
	}
	if coverDst != "" {
		if !leaseAlive(alive) {
			return placed, lyricSettled, appendSidecarLeaseNote(notes)
		}
		p, n := placeCoverAlive(it.Cover, coverDst, alive)
		placed = append(placed, p...)
		notes = append(notes, n...)
	}
	return placed, lyricSettled, notes
}

func placeLyricAlive(src, dst string, alive func() bool) (placed []string, lyricSettled bool, notes []NotePart) {
	if _, err := os.Stat(dst); err == nil {
		// 「库里已有同名歌词」不能直接当成功：那份可能是旧的、甚至空占位。
		// 只有内容确实等价时，删源歌词才算安全；不同就保留源文件并写进备注。
		if sameFileContent(src, dst) {
			return nil, true, []NotePart{{Text: "库里已有同名歌词且内容一致，未覆盖", Code: "organize_lyric_same"}}
		}
		return nil, false, []NotePart{{Text: "库里已有同名歌词但内容不同，保留库里的版本（源歌词未删除）", Code: "organize_lyric_differs"}}
	}
	if err := copySidecarAlive(src, dst, alive); err != nil {
		if errors.Is(err, ErrLeaseExpired) {
			return nil, false, []NotePart{sidecarLeaseNote()}
		}
		return nil, false, []NotePart{sidecarCopyNote("lyric", "歌词没复制过去", err, src, dst)}
	}
	return []string{dst}, true, nil
}

func placeCoverAlive(src, dst string, alive func() bool) (placed []string, notes []NotePart) {
	if _, err := os.Stat(dst); err == nil {
		return nil, []NotePart{{Text: "专辑目录已有封面，未覆盖", Code: "organize_cover_exists"}}
	}
	if err := copySidecarAlive(src, dst, alive); err != nil {
		if errors.Is(err, ErrLeaseExpired) {
			return nil, []NotePart{sidecarLeaseNote()}
		}
		return nil, []NotePart{sidecarCopyNote("cover", "封面没复制过去", err, src, dst)}
	}
	return []string{dst}, nil
}

func sidecarLeaseNote() NotePart {
	return NotePart{Text: "音频已落位，但" + core.ManualWriteLeaseShort + "，随行文件未继续复制", Code: "manual_write_lease_expired"}
}

func hasLeaseExpiredNote(notes []NotePart) bool {
	for _, n := range notes {
		if n.Code == "manual_write_lease_expired" {
			return true
		}
	}
	return false
}

func appendSidecarLeaseNote(notes []NotePart) []NotePart {
	if hasLeaseExpiredNote(notes) {
		return notes
	}
	return append(notes, sidecarLeaseNote())
}

// sidecarCopyNote 区分「源文件读不了 / 不存在」与「目标目录写不了」：两者修法完全不同。
func sidecarCopyNote(kind, action string, err error, src, dst string) NotePart {
	// 规划到落位之间源文件被移走/删掉，属于源侧问题：不能提示成目标目录不可写。
	if errors.Is(err, fs.ErrNotExist) {
		return NotePart{
			Text:   action + "（源文件不存在，可能已被移动或删除）：" + src,
			Code:   "organize_" + kind + "_source_missing",
			Params: model.NoteParams{"path": src},
		}
	}
	if errors.Is(err, fs.ErrExist) {
		// 目标是在「检查不存在」之后、发布之前才出现的：没有覆盖它，源文件也还在。
		return NotePart{
			Text:   action + "（复制期间目标位置出现了同名文件，未覆盖，源文件保留）：" + dst,
			Code:   "organize_" + kind + "_target_appeared",
			Params: model.NoteParams{"path": dst},
		}
	}
	var se *srcReadError
	if errors.As(err, &se) {
		detail := storage.DescribeFSAccessError(se.err, filepath.Dir(src), false)
		return NotePart{
			Text:   action + "（源文件不可读）：" + detail,
			Code:   "organize_" + kind + "_source_unreadable",
			Params: model.NoteParams{"detail": detail},
		}
	}
	detail := storage.WrapDirWriteError(err, dst).Error()
	return NotePart{
		Text:   action + "：" + detail,
		Code:   "organize_" + kind + "_copy_failed",
		Params: model.NoteParams{"detail": detail},
	}
}

// sameFileContent 判断两个文件内容是否完全相同（先比大小，再逐字节比）。
// 用于「库里已有同名歌词」时决定能否删源：大小不同直接判定不同，避免白读文件。
func sameFileContent(a, b string) bool {
	if !isRegularFileNoFollow(a) || !isRegularFileNoFollow(b) {
		return false
	}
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

// errSidecarSourceNotRegular 表示随行文件源路径不是普通文件（如软链/设备/目录）。
var errSidecarSourceNotRegular = errors.New("不是普通文件（疑似软链），已拒绝复制")

// copySidecar 复制小文件：先写隐藏半成品，再以不覆盖目标的方式发布，避免中断留下半个封面。
func copySidecar(src, dst string) error {
	return copySidecarAlive(src, dst, nil)
}

// copySidecarAlive 在复制前后检查租约；失效时清理半成品且不发布目标。
func copySidecarAlive(src, dst string, alive func() bool) error {
	if !leaseAlive(alive) {
		return ErrLeaseExpired
	}
	st, err := os.Lstat(src)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return &srcReadError{err: err}
	}
	if !st.Mode().IsRegular() {
		return &srcReadError{err: errSidecarSourceNotRegular}
	}
	part, err := reservePartPath(dst)
	if err != nil {
		return err
	}
	if err := copyFileWithModeCheckedAlive(src, part, st.Mode(), st, alive); err != nil {
		_ = os.Remove(part)
		return err
	}
	if !leaseAlive(alive) {
		_ = os.Remove(part)
		return ErrLeaseExpired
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
// 优先用硬链接（原子地“目标不存在才成功”）。文件系统不支持硬链接时，先把内容
// 完整复制到同目录的临时名并 fsync，再发布：绝不在复制前占用最终名。旧实现用
// O_EXCL 直接建 final 再复制，进程在复制途中被杀就在正式文件名下留下一个截断
// 文件，后续整理会把它当“已存在的目标”跳过，用户视角是文件坏了。
func publishNoReplace(part, dst string) error {
	if err := os.Link(part, dst); err == nil {
		_ = os.Remove(part)
		// 硬链接只是多了一个目录项，父目录不 fsync 的话掉电后可能一起消失。
		syncPublishDir(filepath.Dir(dst))
		return nil
	} else if errors.Is(err, fs.ErrExist) {
		return err
	}
	if err := copyThenPublish(part, dst); err != nil {
		return err
	}
	_ = os.Remove(part)
	return nil
}

// copyThenPublish 是不支持硬链接时的回退：内容先落到同目录临时名并 fsync，
// 再原子发布。发布失败时临时文件会被清掉，正式名始终保持“不存在”或“完整”。
func copyThenPublish(part, dst string) error {
	st, err := os.Stat(part)
	if err != nil {
		return err
	}
	in, err := os.Open(part) // #nosec G304 -- part 是 copySidecar 刚创建的本次中间文件
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".mldpublish-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if err := fillPublishTemp(tmp, in, st.Mode()); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Link(tmpName, dst); err == nil {
		_ = os.Remove(tmpName)
		syncPublishDir(filepath.Dir(dst))
		return nil
	} else if errors.Is(err, fs.ErrExist) {
		_ = os.Remove(tmpName)
		return err
	}
	// 连硬链接都不支持（FUSE/SMB 挂载常见）：只剩改名可用，而且必须是
	// no-replace 的改名。旧实现「先 Stat 再 os.Rename」在两步之间留了个窗口，
	// 别人这时创建的同名歌词/封面会被 POSIX rename 直接盖掉——用户文件没了，
	// 我们自己还不报错。平台没有 no-replace 原语时宁可失败关闭。
	if err := atomicfs.RenameNoReplace(tmpName, dst); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	syncPublishDir(filepath.Dir(dst))
	return nil
}

// syncPublishDir 发布后 fsync 父目录，失败静默：部分文件系统不支持目录
// fsync（Windows 打开目录就会失败），这类噪音不该盖住真正的写入错误。
func syncPublishDir(dir string) {
	d, err := os.Open(dir) // #nosec G304 -- dir 是刚发布文件的父目录，只用于目录 fsync
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}

// fillPublishTemp 把 src 写进已打开的临时文件并落盘，任何一步失败都关掉句柄。
func fillPublishTemp(tmp *os.File, src *os.File, mode fs.FileMode) error {
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := io.Copy(tmp, src); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	return tmp.Close()
}

func conflictNote(conflict string) string {
	switch conflict {
	case "exists":
		return "目标已存在，按覆盖策略跳过"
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
	stem, ext := tempNameParts(dst)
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

// linkBackup 用硬链接给 src 建一个备份名，src 原样保留。
// 返回 linked=false 表示该平台/文件系统不支持“旧文件不动建备份”，调用方退回
// 「改名」。Windows 上即使链接成功，后续 rename 也顶替不了已存在目标，因此直接
// 按不支持处理。
func linkBackup(src, dst string) (bool, error) {
	if runtime.GOOS == "windows" {
		return false, nil
	}
	if err := os.Link(src, dst); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return false, err
		}
		return false, nil
	}
	return true, nil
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
	return copyFileWithModeChecked(srcPath, dstPath, mode, nil)
}

// copyFileWithModeChecked 在复制前确认打开的源文件仍是期望的那个快照
// （inode 身份、大小、mtime 一致），避免规划后源路径被替换却仍把新文件
// 当成旧文件复制/在收尾时删掉。expect 为 nil 时只做普通复制。
func copyFileWithModeChecked(srcPath, dstPath string, mode os.FileMode, expect os.FileInfo) error {
	return copyFileWithModeCheckedAlive(srcPath, dstPath, mode, expect, nil)
}

// copyFileWithModeCheckedAlive 与 copyFileWithModeChecked 相同，并在逐块复制
// 期间检查租约是否仍有效。手动写入槽位超过上限被回收后，大文件复制会停止并
// 删除半成品，而不是继续发布一个已经没有互斥保护的文件。
func copyFileWithModeCheckedAlive(srcPath, dstPath string, mode os.FileMode, expect os.FileInfo, alive func() bool) error {
	if mode == 0 {
		mode = 0o644
	}
	src, err := os.Open(srcPath) // #nosec G304 -- srcPath 为规划器给出的待整理文件
	if err != nil {
		return &srcReadError{err: err}
	}
	defer src.Close()
	st, err := src.Stat()
	if err != nil {
		return &srcReadError{err: err}
	}
	if st.IsDir() {
		// Linux 的 io.Copy 可能走 copy_file_range，把 EISDIR 报成目标 write 错误；
		// 在进入复制前先识别源目录，统一按源读取错误处理。
		return &srcReadError{err: fmt.Errorf("源路径是目录：%s", srcPath)}
	}
	if expect != nil && !sameSourceSnapshot(expect, st) {
		return &srcReadError{err: fmt.Errorf("源文件在复制前已被替换或修改：%s", srcPath)}
	}

	// #nosec G304 -- dstPath 由规划器在音乐库根目录下拼出，且带固定中间后缀
	dst, err := os.OpenFile(dstPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode.Perm())
	if err != nil {
		return err
	}
	if err := copyFileContent(dst, src, alive); err != nil {
		_ = dst.Close()
		if errors.Is(err, ErrLeaseExpired) {
			_ = os.Remove(dstPath)
		}
		return err
	}
	if err := dst.Sync(); err != nil {
		_ = dst.Close()
		return err
	}
	if err := dst.Close(); err != nil {
		return err
	}
	// 保留源文件修改时间：撤销/自动入库用 mtime 判断文件是否在撤销后又被改动，
	// 复制时间戳会变成“新文件”而被误判。部分文件系统不支持改时间，失败静默。
	_ = os.Chtimes(dstPath, st.ModTime(), st.ModTime())
	return nil
}

// copyFileContent 在无租约时保留 io.Copy 的快路径（Linux 上可走
// copy_file_range），带租约时走逐块检查的 copyOpenFileChecked。
func copyFileContent(dst, src *os.File, alive func() bool) error {
	if alive == nil {
		if _, err := io.Copy(dst, src); err != nil {
			var pe *fs.PathError
			if errors.As(err, &pe) && pe.Op == "read" {
				return &srcReadError{err: err}
			}
			return err
		}
		return nil
	}
	return copyOpenFileChecked(dst, src, make([]byte, 64<<10), alive)
}

// copyOpenFileChecked 按块复制已打开的源到目标，每轮读写前检查租约。
func copyOpenFileChecked(dst, src *os.File, buf []byte, alive func() bool) error {
	for {
		if alive != nil && !alive() {
			return ErrLeaseExpired
		}
		n, rerr := src.Read(buf)
		if n > 0 {
			if alive != nil && !alive() {
				return ErrLeaseExpired
			}
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return werr
			}
		}
		if rerr == io.EOF {
			return nil
		}
		if rerr != nil {
			// 读错误来自源文件，必须按源目录提示，否则调用方会误报成目标目录不可写。
			var pe *fs.PathError
			if errors.As(rerr, &pe) && pe.Op == "read" {
				return &srcReadError{err: rerr}
			}
			return rerr
		}
	}
}

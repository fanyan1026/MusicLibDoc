package organize

// 随行文件（封面/歌词）搬运：占位、冲突、备份与不覆盖发布。
import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/filetx"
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
		if _, serr := os.Lstat(src); errors.Is(serr, fs.ErrNotExist) {
			// 同名不同扩展的两首歌共用一份歌词时，前一轨落位后已把源歌词搬走；
			// 此时不能再报「源歌词未删除」——源本来就不存在了。
			return nil, true, []NotePart{{Text: "库里已有同名歌词，源歌词已不存在（可能已随同目录其他曲目落位），未覆盖库里的版本", Code: "organize_lyric_source_gone"}}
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
	fa, err := os.Open(a) // #nosec G304 -- 两边路径都由整理规划器校验过（库内/待整理内）
	if err != nil {
		return false
	}
	defer fa.Close()
	fb, err := os.Open(b) // #nosec G304 -- 同上
	if err != nil {
		return false
	}
	defer fb.Close()
	// 大歌词文件按固定 64 KiB 分块比较，避免两份内容同时整份进内存。
	bufA := make([]byte, 64*1024)
	bufB := make([]byte, 64*1024)
	for {
		na, ea := io.ReadFull(fa, bufA)
		nb, eb := io.ReadFull(fb, bufB)
		if na != nb || !bytes.Equal(bufA[:na], bufB[:nb]) {
			return false
		}
		aEOF := ea == io.EOF || ea == io.ErrUnexpectedEOF
		bEOF := eb == io.EOF || eb == io.ErrUnexpectedEOF
		if ea != nil && !aEOF || eb != nil && !bEOF {
			return false
		}
		if aEOF || bEOF {
			return aEOF && bEOF
		}
	}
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
	if err := filetx.PublishNoReplace(part, dst); err != nil {
		_ = os.Remove(part)
		return err
	}
	return nil
}

// publishNoReplace 已迁入 filetx.PublishNoReplace（非覆盖发布核心原语）。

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
	_, err := copyFileWithModeCheckedAliveInto(srcPath, dstPath, mode, expect, alive, nil)
	return err
}

// copyFileWithModeCheckedAliveHash 在复制音频的同时流式计算完整 SHA-256：
// 整理落位只读一遍源文件就能拿到账本内容指纹，不再落位前后各全量读一次。
func copyFileWithModeCheckedAliveHash(srcPath, dstPath string, mode os.FileMode, expect os.FileInfo, alive func() bool) (string, error) {
	return copyFileWithModeCheckedAliveInto(srcPath, dstPath, mode, expect, alive, sha256.New())
}

func copyFileWithModeCheckedAliveInto(srcPath, dstPath string, mode os.FileMode, expect os.FileInfo, alive func() bool, h hash.Hash) (string, error) {
	if mode == 0 {
		mode = 0o644
	}
	src, err := os.Open(srcPath) // #nosec G304 -- srcPath 为规划器给出的待整理文件
	if err != nil {
		return "", &srcReadError{err: err}
	}
	defer src.Close()
	st, err := src.Stat()
	if err != nil {
		return "", &srcReadError{err: err}
	}
	if st.IsDir() {
		// Linux 的 io.Copy 可能走 copy_file_range，把 EISDIR 报成目标 write 错误；
		// 在进入复制前先识别源目录，统一按源读取错误处理。
		return "", &srcReadError{err: fmt.Errorf("源路径是目录：%s", srcPath)}
	}
	if expect != nil && !sameSourceSnapshot(expect, st) {
		return "", &srcReadError{err: fmt.Errorf("源文件在复制前已被替换或修改：%s", srcPath)}
	}

	// #nosec G304 -- dstPath 由规划器在音乐库根目录下拼出，且带固定中间后缀
	dst, err := os.OpenFile(dstPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode.Perm())
	if err != nil {
		return "", err
	}
	if err := copyFileContentWithHash(dst, src, alive, h); err != nil {
		_ = dst.Close()
		if errors.Is(err, ErrLeaseExpired) {
			_ = os.Remove(dstPath)
		}
		return "", err
	}
	if err := dst.Sync(); err != nil {
		_ = dst.Close()
		return "", err
	}
	if err := dst.Close(); err != nil {
		return "", err
	}
	// 复制完成后再次确认源快照：复制期间源被改写/截断时，已写入的半成品
	// 可能混合了新内容，调用方收到错误后会删掉半成品并保留源文件。
	if after, statErr := src.Stat(); statErr != nil || !sameSourceSnapshot(st, after) {
		if statErr != nil {
			return "", &srcReadError{err: statErr}
		}
		return "", &srcReadError{err: fmt.Errorf("源文件在复制期间已被修改：%s", srcPath)}
	}
	// 保留源文件修改时间：撤销/自动入库用 mtime 判断文件是否在撤销后又被改动，
	// 复制时间戳会变成“新文件”而被误判。部分文件系统不支持改时间，失败静默。
	_ = os.Chtimes(dstPath, st.ModTime(), st.ModTime())
	if h == nil {
		return "", nil
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// copyFileContentWithHash 在无租约时走 io.Copy 快路径（不计算哈希时
// Linux 上可走 copy_file_range），带租约时走逐块检查的
// copyOpenFileCheckedHash；需要哈希时逐块读取顺带写入哈希。
func copyFileContentWithHash(dst, src *os.File, alive func() bool, h hash.Hash) error {
	if alive == nil {
		var w io.Writer = dst
		if h != nil {
			// 计算哈希时无法走零拷贝快路径，逐块读取顺带写哈希。
			w = io.MultiWriter(dst, h)
		}
		if _, err := io.Copy(w, src); err != nil {
			var pe *fs.PathError
			if errors.As(err, &pe) && pe.Op == "read" {
				return &srcReadError{err: err}
			}
			return err
		}
		return nil
	}
	return copyOpenFileCheckedHash(dst, src, make([]byte, 64<<10), alive, h)
}

// copyOpenFileCheckedHash 按块复制已打开的源到目标，每轮读写前检查租约。
func copyOpenFileCheckedHash(dst, src *os.File, buf []byte, alive func() bool, h hash.Hash) error {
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
			if h != nil {
				_, _ = h.Write(buf[:n])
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

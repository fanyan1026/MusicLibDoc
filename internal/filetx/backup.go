package filetx

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// ErrTargetNotRegular 表示留底目标存在但不是普通文件（符号链接、目录等）。
var ErrTargetNotRegular = errors.New("filetx: 留底目标不是普通文件")

// BackupOptions 保存写入前留底的域策略。Prepare 在留底文件关闭后、返回调用方前执行，
// 用于对齐属主等平台属性。
type BackupOptions struct {
	Prepare func(stagePath string) error
}

// Backup 是目标文件写入前的一份同目录副本。原文件不存在时 StagePath 为空，
// 表示没有可还原的内容（新建文件失败由调用方删除半成品）。
type Backup struct {
	target string
	stage  string
}

// NewBackup 把 target 复制到同目录隐藏留底（.name.mltx-<12hex>）。
// target 不存在返回空留底且不报错；其它打开/复制/刷盘失败会清理半成品并返回错误。
func NewBackup(target string, opts BackupOptions) (*Backup, error) {
	before, err := os.Lstat(target)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &Backup{target: target}, nil
		}
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, fmt.Errorf("%w：%s", ErrTargetNotRegular, filepath.Base(target))
	}
	in, err := os.Open(target) // #nosec G304 -- target 为调用方已校验的待写目标文件
	if err != nil {
		return nil, err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || !os.SameFile(before, info) {
		return nil, fmt.Errorf("%w：打开后目标已变化：%s", ErrTargetNotRegular, filepath.Base(target))
	}
	stage, out, err := createBackupStage(target, info.Mode().Perm())
	if err != nil {
		return nil, err
	}
	if err := copyAndSyncStage(in, out); err != nil {
		_ = fileOps.remove(stage)
		return nil, err
	}
	if opts.Prepare != nil {
		if err := opts.Prepare(stage); err != nil {
			_ = fileOps.remove(stage)
			return nil, err
		}
	}
	return &Backup{target: target, stage: stage}, nil
}

func createBackupStage(target string, mode os.FileMode) (string, *os.File, error) {
	base := stageBaseName(filepath.Base(target))
	name := filepath.Join(filepath.Dir(target), "."+base+".mltx-"+core.RandHex(6))
	out, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode) // #nosec G304 -- 同目录派生留底名
	if err != nil {
		return "", nil, err
	}
	return name, out, nil
}

func copyAndSyncStage(in *os.File, out *os.File) error {
	if _, err := fileOps.copy(out, in); err != nil {
		_ = fileOps.close(out)
		return err
	}
	if err := fileOps.sync(out); err != nil {
		_ = fileOps.close(out)
		return err
	}
	return fileOps.close(out)
}

// StagePath 返回留底文件路径；原文件不存在时为空。
func (b *Backup) StagePath() string {
	if b == nil {
		return ""
	}
	return b.stage
}

// Restore 用留底原子覆盖回目标；rename 失败时退回整份复制。
// 还原失败时保留留底文件，调用方可把路径告知用户手工恢复。
func (b *Backup) Restore() error {
	if b == nil || b.stage == "" {
		return errors.New("filetx: no backup to restore")
	}
	if err := fileOps.renameRetry(b.stage, b.target); err != nil {
		return copyOver(b.stage, b.target)
	}
	syncDirQuiet(filepath.Dir(b.target))
	return nil
}

// Discard 清理留底文件；幂等，供校验通过或还原成功后调用。
func (b *Backup) Discard() {
	if b == nil || b.stage == "" {
		return
	}
	_ = fileOps.remove(b.stage)
}

func copyOver(src, dst string) error {
	in, err := os.Open(src) // #nosec G304 -- src 为同目录留底文件
	if err != nil {
		return err
	}
	defer in.Close()
	mode := os.FileMode(0o644)
	if info, statErr := in.Stat(); statErr == nil {
		mode = info.Mode().Perm()
	}
	out, err := openRestoreTarget(dst, mode)
	if err != nil {
		return err
	}
	if _, err := fileOps.copy(out, in); err != nil {
		_ = fileOps.close(out)
		return err
	}
	if err := fileOps.sync(out); err != nil {
		_ = fileOps.close(out)
		return err
	}
	if err := fileOps.close(out); err != nil {
		return err
	}
	syncDirQuiet(filepath.Dir(dst))
	return nil
}

// openRestoreTarget 以与 NewBackup 相同的非普通文件防护打开还原目标：
// 先 Lstat 拒绝软链/目录，打开后复核仍是同一个普通文件再截断写入；
// 目标原本不存在时用 O_EXCL 创建，避免并发出现的软链或同名文件被覆盖。
func openRestoreTarget(dst string, mode os.FileMode) (*os.File, error) {
	before, err := os.Lstat(dst)
	if errors.Is(err, os.ErrNotExist) {
		return os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode) // #nosec G304 -- dst 为待还原目标
	}
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, fmt.Errorf("%w：%s", ErrTargetNotRegular, filepath.Base(dst))
	}
	out, err := os.OpenFile(dst, os.O_WRONLY, 0) // #nosec G304 -- dst 为待还原目标，Lstat 已拒绝非普通文件
	if err != nil {
		return nil, err
	}
	info, err := out.Stat()
	if err != nil {
		_ = fileOps.close(out)
		return nil, err
	}
	if !info.Mode().IsRegular() || !os.SameFile(before, info) {
		_ = fileOps.close(out)
		return nil, fmt.Errorf("%w：打开后目标已变化：%s", ErrTargetNotRegular, filepath.Base(dst))
	}
	if err := out.Truncate(0); err != nil {
		_ = fileOps.close(out)
		return nil, err
	}
	return out, nil
}

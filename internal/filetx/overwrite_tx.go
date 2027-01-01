package filetx

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// OverwriteOps 允许测试注入发布/恢复失败；生产使用平台默认原语。
type OverwriteOps struct {
	Publish func(part, dst, backup string) error
	Restore func(backup, dst string) error
}

// OverwriteTx 封装一次「旧目标改名/硬链接备份 → 新文件发布 → 失败回滚」事务。
// 调用方只负责业务结果判定，不再自己拼设备份名、硬链接、回滚顺序。
type OverwriteTx struct {
	dst    string
	backup string
}

// OverwritePrepareError 区分备份名创建失败与旧目标备份失败，便于调用方保留
// 既有本地化错误码。
type OverwritePrepareError struct {
	Stage string // "name" 或 "backup"
	Err   error
}

func (e *OverwritePrepareError) Error() string { return e.Err.Error() }
func (e *OverwritePrepareError) Unwrap() error { return e.Err }

// OverwriteOutcome 是一次覆盖发布的结果与现场信息。
type OverwriteOutcome struct {
	Published      bool
	RolledBack     bool
	TargetMayBeNew bool
	Err            error
}

// PrepareOverwrite 为已存在的目标创建备份并把旧文件从目标位移出/硬链接备份。
// Linux/macOS 上优先硬链接保留目标原 inode，发布时用原子交换顶替；其它平台
// 或文件系统不支持硬链接时退回改名，为后续 no-replace 发布腾出目标名。
func PrepareOverwrite(dst string) (*OverwriteTx, error) {
	backup, err := overwriteBackupPath(dst)
	if err != nil {
		return nil, &OverwritePrepareError{Stage: "name", Err: err}
	}
	if linked, lerr := linkOverwriteBackup(dst, backup); lerr != nil {
		return nil, &OverwritePrepareError{Stage: "backup", Err: lerr}
	} else if linked {
		return &OverwriteTx{dst: dst, backup: backup}, nil
	}
	if err := fileOps.renameRetry(dst, backup); err != nil {
		return nil, &OverwritePrepareError{Stage: "backup", Err: err}
	}
	return &OverwriteTx{dst: dst, backup: backup}, nil
}

// Backup 返回旧文件备份路径。
func (tx *OverwriteTx) Backup() string {
	if tx == nil {
		return ""
	}
	return tx.backup
}

// Publish 发布新文件到目标位；失败时在这里完成回滚与现场判定：
//   - 交换未能回退：新文件已在目标位、挤出文件仍在 part，标记 TargetMayBeNew；
//   - 回滚成功（或硬链接备份与目标仍是同一旧文件）：RolledBack=true；
//   - 回滚失败且目标仍有文件：TargetMayBeNew=true；目标为空则保留 Backups 路径。
//
// 除交换未回退必须保留 part 交人工确认外，失败会清理 part。
func (tx *OverwriteTx) Publish(part string, ops *OverwriteOps) OverwriteOutcome {
	publish := PublishOverwrite
	restore := RestoreOverwrite
	if ops != nil {
		if ops.Publish != nil {
			publish = ops.Publish
		}
		if ops.Restore != nil {
			restore = ops.Restore
		}
	}
	err := publish(part, tx.dst, tx.backup)
	if err == nil {
		return OverwriteOutcome{Published: true}
	}
	if errors.Is(err, ErrExchangeUndoFailed) {
		return OverwriteOutcome{TargetMayBeNew: true, Err: err}
	}
	_ = fileOps.remove(part)
	if tx.backup != "" {
		if sameExistingFile(tx.backup, tx.dst) {
			// 硬链接备份与目标仍是同一旧文件（例如 Linux 交换发布在系统调用前失败）：
			// 目标本来就没被换过，删掉多余备份即视为回滚完成。
			_ = fileOps.remove(tx.backup)
			return OverwriteOutcome{RolledBack: true, Err: err}
		}
		if restore(tx.backup, tx.dst) == nil {
			return OverwriteOutcome{RolledBack: true, Err: err}
		}
	}
	if _, statErr := os.Stat(tx.dst); statErr == nil {
		return OverwriteOutcome{TargetMayBeNew: true, Err: err}
	}
	return OverwriteOutcome{Err: err}
}

// DiscardBackup 在发布成功后清理旧文件备份；清理失败只返回错误，不改变落位结果。
func (tx *OverwriteTx) DiscardBackup() error {
	if tx == nil || tx.backup == "" {
		return nil
	}
	err := os.Remove(tx.backup)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// RestoreBackup 在未发布直接放弃时把旧文件放回目标位。
func (tx *OverwriteTx) RestoreBackup(ops *OverwriteOps) error {
	if tx == nil || tx.backup == "" {
		return nil
	}
	restore := RestoreOverwrite
	if ops != nil && ops.Restore != nil {
		restore = ops.Restore
	}
	if sameExistingFile(tx.backup, tx.dst) {
		if err := os.Remove(tx.backup); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	return restore(tx.backup, tx.dst)
}

// overwriteBackupPath 生成覆盖前的旧文件暂存名：隐藏、带 .mldbak 标记、随机后缀。
// 不删除同名文件：用户自己恰好有同名文件时不能把它当成本次备份误删。
func overwriteBackupPath(dst string) (string, error) {
	ext := filepath.Ext(dst)
	stem := strings.TrimSuffix(filepath.Base(dst), ext)
	if len(ext) > 20 {
		stem, ext = filepath.Base(dst), ""
	}
	const budgetLimit = 230
	if budget := budgetLimit - len(ext); len(stem) > budget {
		stem = strings.TrimRight(truncateUTF8(stem, budget), " .")
	}
	if stem == "" {
		stem = "f"
	}
	f, err := os.CreateTemp(filepath.Dir(dst), "."+stem+".mldbak-*"+ext)
	if err != nil {
		return "", err
	}
	name := f.Name()
	if cerr := f.Close(); cerr != nil {
		_ = os.Remove(name)
		return "", cerr
	}
	if err := os.Remove(name); err != nil {
		return "", err
	}
	return name, nil
}

// linkOverwriteBackup 用硬链接给 src 建备份名，src 原样保留；只在支持原子交换
// 发布的平台（Linux/macOS）保留目标原位，其它平台需要先把旧文件改名挪走，为
// no-replace 发布腾出目标名，因此返回 linked=false 让调用方退回改名。
func linkOverwriteBackup(src, dst string) (bool, error) {
	if !overwriteSupportsExchange() {
		return false, nil
	}
	if err := os.Link(src, dst); err != nil {
		if errors.Is(err, os.ErrExist) {
			return false, err
		}
		return false, nil
	}
	return true, nil
}

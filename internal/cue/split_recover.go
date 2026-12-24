package cue

// CUE 覆盖/续切的崩溃恢复：旧正式文件先改名为隐藏备份，再把半成品发布为
// 正式文件。两步之间进程被杀会留下「正式名缺失、隐藏备份仍在」的状态；
// 这里在改名前落一份带 fsync 的恢复清单，启动/下次切分前按清单把备份改名回
// 正式名，避免用户看到整轨缺失又找不到可恢复的文件。

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

type cueRecoveryRecord struct {
	Dst string `json:"dst"`
	Bak string `json:"bak"`
}

// cueRecoveryDir 返回恢复清单目录。生产环境在数据目录下（启动时只列这个小
// 目录即可恢复，不遍历曲库）；测试未初始化数据目录时退到按进程隔离的临时目录。
func cueRecoveryDir() string {
	if d := store.DataDir(); d != "" {
		return filepath.Join(d, "cue-recovery")
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("musiclibdoc-cue-recovery-%d", os.Getpid()))
}

func cueRecoveryFile(dst string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(dst)))
	return filepath.Join(cueRecoveryDir(), hex.EncodeToString(sum[:16])+".json")
}

func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil { // #nosec G304 -- 仅打开应用自己的数据目录做目录项落盘
		_ = d.Sync()
		_ = d.Close()
	}
}

// writeCueRecoveryRecord 原子写入并 fsync 恢复清单，必须在把正式文件改名为
// 备份之前返回成功；清单没落盘就改名，断电/被杀仍会丢正式名。
func writeCueRecoveryRecord(dst, bak string) error {
	dir := cueRecoveryDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(cueRecoveryRecord{Dst: filepath.Clean(dst), Bak: filepath.Clean(bak)})
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".pending-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(b); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	final := cueRecoveryFile(dst)
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	syncDir(dir)
	return nil
}

func removeCueRecoveryRecord(dst string) error {
	err := os.Remove(cueRecoveryFile(dst))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err == nil {
		syncDir(cueRecoveryDir())
	}
	return err
}

// validCueRecoveryPair 防御被篡改/损坏的清单：只允许同目录下由 uniqueBackupPath
// 生成的隐藏 .mldbak 文件与正式目标配对，不能借恢复清单搬动任意路径。
func validCueRecoveryPair(dst, bak string) bool {
	if dst == "" || bak == "" || !filepath.IsAbs(dst) || !filepath.IsAbs(bak) {
		return false
	}
	if filepath.Dir(filepath.Clean(dst)) != filepath.Dir(filepath.Clean(bak)) {
		return false
	}
	base := filepath.Base(bak)
	return strings.HasPrefix(base, ".") && strings.Contains(base, ".mldbak-")
}

func recoverOneCueRecord(dst, bak string) error {
	if !validCueRecoveryPair(dst, bak) {
		return fmt.Errorf("忽略非法的 CUE 恢复清单：%s / %s", dst, bak)
	}
	dstInfo, dstErr := os.Stat(dst)
	bakInfo, bakErr := os.Stat(bak)
	switch {
	case dstErr == nil:
		// 正式目标已经存在：要么改名前就崩了，要么新文件已发布成功。
		// 如果备份也在，说明已发布或旧备份待清理，删除隐藏备份后收尾。
		if dstInfo.IsDir() {
			return fmt.Errorf("CUE 恢复目标被目录占用：%s", dst)
		}
		if bakErr == nil {
			if bakInfo.IsDir() {
				return fmt.Errorf("CUE 恢复备份是目录，拒绝删除：%s", bak)
			}
			if err := os.Remove(bak); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("清理 CUE 完成后的隐藏备份失败：%w", err)
			}
		} else if !errors.Is(bakErr, os.ErrNotExist) {
			return fmt.Errorf("检查 CUE 备份失败：%w", bakErr)
		}
	case errors.Is(dstErr, os.ErrNotExist):
		if bakErr == nil && !bakInfo.IsDir() {
			if err := atomicfs.RenameNoReplace(bak, dst); err != nil {
				return fmt.Errorf("恢复 CUE 旧分轨失败，备份仍在 %s：%w", bak, err)
			}
			store.Logf("WARN", "Recovered CUE split backup after interrupted overwrite: "+dst)
		} else if bakErr != nil && !errors.Is(bakErr, os.ErrNotExist) {
			return fmt.Errorf("检查 CUE 备份失败：%w", bakErr)
		}
	default:
		return fmt.Errorf("检查 CUE 正式目标失败：%w", dstErr)
	}
	return nil
}

// RecoverPending 扫描恢复清单目录，处理上次未收尾的覆盖提交。启动时与每次
// 切分前调用；单条失败不影响其它条，全部失败聚合返回。
func RecoverPending() error {
	dir := cueRecoveryDir()
	ents, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		raw, rerr := os.ReadFile(p) // #nosec G304 -- 读取应用自己的恢复清单目录
		if rerr != nil {
			errs = append(errs, rerr)
			continue
		}
		var rec cueRecoveryRecord
		if json.Unmarshal(raw, &rec) != nil {
			errs = append(errs, fmt.Errorf("忽略损坏的 CUE 恢复清单：%s", p))
			continue
		}
		if rerr := recoverOneCueRecord(rec.Dst, rec.Bak); rerr != nil {
			errs = append(errs, rerr)
			continue
		}
		if rerr := os.Remove(p); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			errs = append(errs, rerr)
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

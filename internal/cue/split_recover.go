package cue

// CUE 覆盖/续切的崩溃恢复：旧正式文件先改名为隐藏备份，再把半成品发布为
// 正式文件。两步之间进程被杀会留下「正式名缺失、隐藏备份仍在」的状态；
// 这里在改名前落一份带 fsync 的恢复清单，启动/下次切分前按清单把备份改名回
// 正式名，避免用户看到整轨缺失又找不到可恢复的文件。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

const (
	cueRecoveryPending    = "pending"
	cueRecoveryPublishing = "publishing"
	cueRecoveryPublished  = "published"
	cueRecoveryRollback   = "rollback"
	// 超龄的写入临时文件直接清掉；刚创建的可能属于正在进行的写入。
	cueRecoveryTempMaxAge = time.Hour
	// 目标目录离线时低频重试，挂载恢复后无需重启应用或再次切分。
	cueRecoveryRetryInterval = 5 * time.Minute
)

// cueRecoveryMu 串行化 CUE 切分与恢复扫描：避免一个切分刚写入 pending 清单、
// 还没把正式文件改名为备份时，另一个切分的 RecoverPending 把清单当过期删掉。
var cueRecoveryMu sync.Mutex

// cueRetryWarned 记录每个保留清单上次已告警的错误签名（仅在 cueRecoveryMu
// 内访问），避免目标长时间离线时周期重试每 5 分钟重复刷同一条 WARN。
var cueRetryWarned = map[string]string{}

func logCueRetryOnce(path, sig, msg string) {
	if cueRetryWarned[path] == sig {
		return
	}
	cueRetryWarned[path] = sig
	store.Logf("WARN", msg)
}

func clearCueRetryWarn(path string) {
	delete(cueRetryWarned, path)
}

type cueRecoveryRecord struct {
	Dst     string `json:"dst"`
	Bak     string `json:"bak"`
	Tmp     string `json:"tmp,omitempty"`
	TmpSize int64  `json:"tmp_size,omitempty"`
	TmpMod  int64  `json:"tmp_mod_unix_nano,omitempty"`
	State   string `json:"state,omitempty"`
}

func validCueRecoveryState(state string) bool {
	switch state {
	case "", cueRecoveryPending, cueRecoveryPublishing, cueRecoveryPublished, cueRecoveryRollback:
		return true
	}
	return false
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

func writeCueRecordFile(final string, rec cueRecoveryRecord) error {
	dir := filepath.Dir(final)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(rec)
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
	if err := atomicfs.RenameRetry(tmp, final); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	syncDir(dir)
	return nil
}

// writeCueRecoveryRecord 原子写入并 fsync 恢复清单，必须在把正式文件改名为
// 备份之前返回成功；清单没落盘就改名，断电/被杀仍会丢正式名。
func writeCueRecoveryRecord(dst, bak string) error {
	return writeCueRecoveryRecordState(dst, bak, cueRecoveryPending)
}

func writeCueRecoveryRecordState(dst, bak, state string) error {
	if !validCueRecoveryState(state) {
		return fmt.Errorf("非法的 CUE 恢复清单状态：%q", state)
	}
	rec := cueRecoveryRecord{Dst: filepath.Clean(dst), Bak: filepath.Clean(bak), State: state}
	return writeCueRecordFile(cueRecoveryFile(dst), rec)
}

// writeCueRecoveryCommitRecord 在覆盖/续切提交前记录中间态文件路径，发布成功后
// 临时文件被 rename 掉；恢复时据此区分「已发布但没来得及标 published」与冲突。
func writeCueRecoveryCommitRecord(dst, bak, tmp string) error {
	rec := cueRecoveryRecord{
		Dst:   filepath.Clean(dst),
		Bak:   filepath.Clean(bak),
		Tmp:   filepath.Clean(tmp),
		State: cueRecoveryPending,
	}
	if info, err := os.Stat(tmp); err == nil && !info.IsDir() {
		rec.TmpSize = info.Size()
		rec.TmpMod = info.ModTime().UnixNano()
	}
	return writeCueRecordFile(cueRecoveryFile(dst), rec)
}

// updateCueRecoveryState 原地更新清单状态，保留 Dst/Bak；清单已不存在时视为成功。
func updateCueRecoveryState(dst, state string) error {
	if !validCueRecoveryState(state) {
		return fmt.Errorf("非法的 CUE 恢复清单状态：%q", state)
	}
	final := cueRecoveryFile(dst)
	raw, err := os.ReadFile(final) // #nosec G304 -- 固定应用数据目录下的清单文件
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var rec cueRecoveryRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return err
	}
	rec.State = state
	return writeCueRecordFile(final, rec)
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
// 生成的、备份名严格由目标文件名派生的隐藏 .mldbak 文件与正式目标配对。
func validCueRecoveryPair(dst, bak string) bool {
	if dst == "" || bak == "" || !filepath.IsAbs(dst) || !filepath.IsAbs(bak) {
		return false
	}
	cleanDst, cleanBak := filepath.Clean(dst), filepath.Clean(bak)
	if filepath.Dir(cleanDst) != filepath.Dir(cleanBak) {
		return false
	}
	base := filepath.Base(cleanDst)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	prefix := "." + stem + ".mldbak-"
	bakBase := filepath.Base(cleanBak)
	if !strings.HasPrefix(bakBase, prefix) || !strings.HasSuffix(bakBase, ext) {
		return false
	}
	mid := strings.TrimSuffix(strings.TrimPrefix(bakBase, prefix), ext)
	return mid != "" && !strings.ContainsAny(mid, `/\`)
}

func validCueRecoveryTmp(dst, tmp string) bool {
	if dst == "" || tmp == "" || !filepath.IsAbs(dst) || !filepath.IsAbs(tmp) {
		return false
	}
	cleanDst, cleanTmp := filepath.Clean(dst), filepath.Clean(tmp)
	if filepath.Dir(cleanDst) != filepath.Dir(cleanTmp) {
		return false
	}
	base := filepath.Base(cleanDst)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	prefix := "." + stem + partSuffix + "-"
	tmpBase := filepath.Base(cleanTmp)
	if !strings.HasPrefix(tmpBase, prefix) || !strings.HasSuffix(tmpBase, ext) {
		return false
	}
	mid := strings.TrimSuffix(strings.TrimPrefix(tmpBase, prefix), ext)
	return mid != "" && !strings.ContainsAny(mid, `/\`)
}

func recoverOneCueRecord(rec cueRecoveryRecord) error {
	if !validCueRecoveryPair(rec.Dst, rec.Bak) {
		return fmt.Errorf("忽略非法的 CUE 恢复清单：%s / %s", rec.Dst, rec.Bak)
	}
	if !validCueRecoveryState(rec.State) {
		return fmt.Errorf("忽略未知状态的 CUE 恢复清单：%q", rec.State)
	}
	dstInfo, dstErr := os.Stat(rec.Dst)
	bakInfo, bakErr := os.Stat(rec.Bak)
	if dstErr != nil && !errors.Is(dstErr, os.ErrNotExist) {
		return fmt.Errorf("检查 CUE 正式目标失败：%w", dstErr)
	}
	if bakErr != nil && !errors.Is(bakErr, os.ErrNotExist) {
		return fmt.Errorf("检查 CUE 备份失败：%w", bakErr)
	}
	if errors.Is(dstErr, os.ErrNotExist) {
		if err := restoreCueBackup(rec.Dst, rec.Bak, bakInfo, bakErr); err != nil {
			return err
		}
		// 旧文件已改名为备份、尚未标 publishing 就被杀时状态是 pending；
		// 恢复旧文件后统一清掉己方隐藏半成品，避免 .mldpart-* 永久残留。
		if validCueRecoveryTmp(rec.Dst, rec.Tmp) {
			_ = os.Remove(rec.Tmp)
		}
		return nil
	}
	if dstInfo.IsDir() {
		return fmt.Errorf("CUE 恢复目标被目录占用：%s", rec.Dst)
	}
	if errors.Is(bakErr, os.ErrNotExist) {
		// 还没把旧文件改名成备份就中断：正式文件未动，顺手清掉己方半成品。
		if validCueRecoveryTmp(rec.Dst, rec.Tmp) {
			_ = os.Remove(rec.Tmp)
		}
		return nil
	}
	if bakInfo.IsDir() {
		return fmt.Errorf("CUE 恢复备份是目录，拒绝删除：%s", rec.Bak)
	}
	if rec.State == cueRecoveryPublishing {
		if handled, err := resolveCuePublishingBackup(rec, dstInfo); handled {
			return err
		}
	}
	// 回滚中/冲突：目标位置已有文件，不能删旧备份；保留清单等用户处理或目标消失后恢复。
	if rec.State == cueRecoveryRollback {
		return fmt.Errorf("CUE 回滚未完成且目标位置已有文件，旧备份保留在 %s", rec.Bak)
	}
	// pending/publishing 状态且目标和备份同时在：无法确定新目标来源，
	// 保留备份和清单，宁可让用户确认也不静默删除旧分轨。
	if rec.State == cueRecoveryPending || rec.State == cueRecoveryPublishing {
		return fmt.Errorf("CUE 恢复清单状态不确定（目标与备份均存在），旧备份保留在 %s", rec.Bak)
	}
	// published 或旧版本无 state 的已发布记录：新目标已生效，清理隐藏备份。
	return removeCueBackupAfterPublish(rec.Bak)
}

// resolveCuePublishingBackup 处理 publishing 且目标、备份同时在的恢复分支：
// 临时文件仍在说明发布未完成，返回 false 保留冲突；临时文件消失时必须核对
// 目标大小/修改时间与提交前记录一致，才按已发布删旧备份，否则保留备份人工确认。
func resolveCuePublishingBackup(rec cueRecoveryRecord, dstInfo os.FileInfo) (bool, error) {
	if rec.Tmp == "" || !validCueRecoveryTmp(rec.Dst, rec.Tmp) {
		return false, nil
	}
	if _, tmpErr := os.Stat(rec.Tmp); errors.Is(tmpErr, os.ErrNotExist) {
		if !cuePublishedMatches(rec, dstInfo) {
			return true, fmt.Errorf("CUE 发布临时文件已消失，但正式文件与待发布文件不一致，旧备份保留在 %s", rec.Bak)
		}
		return true, removeCueBackupAfterPublish(rec.Bak)
	} else if tmpErr != nil {
		return true, fmt.Errorf("检查 CUE 发布临时文件失败：%w", tmpErr)
	}
	return false, nil
}

func cuePublishedMatches(rec cueRecoveryRecord, dstInfo os.FileInfo) bool {
	if rec.TmpSize <= 0 || rec.TmpMod == 0 {
		return false // 旧清单/异常清单缺少待发布文件指纹：宁可保留备份人工确认
	}
	return dstInfo.Size() == rec.TmpSize && dstInfo.ModTime().UnixNano() == rec.TmpMod
}

func removeCueBackupAfterPublish(bak string) error {
	if err := os.Remove(bak); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("清理 CUE 完成后的隐藏备份失败：%w", err)
	}
	return nil
}

func restoreCueBackup(dst, bak string, bakInfo os.FileInfo, bakErr error) error {
	if bakErr != nil || bakInfo == nil {
		// 目标目录本身不存在（外接盘离线/挂载未到位）时不能当成清单过期删掉，
		// 保留清单等目录重新可达后再恢复；目录存在且两个文件都没了才清理清单。
		parent := filepath.Dir(dst)
		if pi, perr := os.Stat(parent); perr != nil || !pi.IsDir() {
			return fmt.Errorf("CUE 目标目录暂不可达，保留恢复清单：%s", parent)
		}
		return nil
	}
	if bakInfo.IsDir() {
		return fmt.Errorf("CUE 恢复备份是目录，拒绝移动：%s", bak)
	}
	if err := atomicfs.RenameNoReplace(bak, dst); err != nil {
		return fmt.Errorf("恢复 CUE 旧分轨失败，备份仍在 %s：%w", bak, err)
	}
	store.Logf("WARN", "Recovered CUE split backup after interrupted overwrite: "+dst)
	return nil
}

func quarantineCueRecord(dir, path, reason string) {
	clearCueRetryWarn(path)
	target := fmt.Sprintf("%s.bad-%d", path, time.Now().UnixNano())
	if err := atomicfs.RenameRetry(path, target); err != nil {
		store.Logf("WARN", "隔离非法 CUE 恢复清单失败: "+path+" : "+err.Error())
		return
	}
	syncDir(dir)
	store.Logf("WARN", "已隔离非法 CUE 恢复清单（"+reason+"）："+target)
}

func cleanupStaleCueTemp(dir, path string, e os.DirEntry, now time.Time) {
	info, err := e.Info()
	if err != nil || now.Sub(info.ModTime()) <= cueRecoveryTempMaxAge {
		return
	}
	if err := os.Remove(path); err == nil {
		syncDir(dir)
		store.Logf("WARN", "清理超龄 CUE 恢复临时文件: "+path)
	}
}

func processCueRecordFile(dir, path string) {
	raw, err := os.ReadFile(path) // #nosec G304 -- 读取应用自己的恢复清单目录
	if err != nil {
		logCueRetryOnce(path, "read:"+err.Error(), "读取 CUE 恢复清单失败（保留）: "+path+" : "+err.Error())
		return
	}
	var rec cueRecoveryRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		quarantineCueRecord(dir, path, "损坏的 JSON")
		return
	}
	if !validCueRecoveryPair(rec.Dst, rec.Bak) {
		quarantineCueRecord(dir, path, "非法的路径配对")
		return
	}
	if !validCueRecoveryState(rec.State) {
		quarantineCueRecord(dir, path, "未知的状态 "+rec.State)
		return
	}
	if err := recoverOneCueRecord(rec); err != nil {
		// 外接盘离线/权限不足等暂不可达：保留清单稍后重试，但不能阻塞其它目录切分。
		logCueRetryOnce(path, err.Error(), fmt.Sprintf(
			"CUE 恢复清单暂未处理（保留，不阻塞切分）：清单=%s；正式文件=%s；旧备份=%s；中间文件=%s；原因=%v；"+
				"若确认保留正式文件，可删除旧备份和清单；若需恢复旧备份，先移走正式文件后重启应用",
			path, rec.Dst, rec.Bak, rec.Tmp, err))
		return
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		logCueRetryOnce(path, "remove:"+err.Error(), "清理 CUE 恢复清单失败: "+path+" : "+err.Error())
		return
	}
	clearCueRetryWarn(path)
	syncDir(dir)
}

// RecoverPending 扫描恢复清单目录，尽量处理上次未收尾的覆盖提交。启动时与
// 每次切分前调用；损坏/非法清单隔离并告警，目标暂不可达或待人工确认的清单
// 保留重试，均不阻塞其它目录的 CUE 切分。只有清单目录本身读不了才返回错误。
func RecoverPending() error {
	cueRecoveryMu.Lock()
	defer cueRecoveryMu.Unlock()
	return recoverPendingLocked()
}

// StartRecoveryRetry 在服务生命周期内周期重试未收尾的 CUE 恢复清单。
// 目标目录离线时清单原样保留，挂载恢复后自动搬回，无需重启应用。
func StartRecoveryRetry(ctx context.Context) {
	go recoveryRetryLoop(ctx, cueRecoveryRetryInterval)
}

func recoveryRetryLoop(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = cueRecoveryRetryInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := RecoverPending(); err != nil {
				store.Logf("WARN", "周期重试恢复 CUE 恢复清单失败: "+err.Error())
			}
		}
	}
}

func recoverPendingLocked() error {
	dir := cueRecoveryDir()
	ents, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		clear(cueRetryWarned)
		return nil
	}
	if err != nil {
		return err
	}
	now := time.Now()
	seen := make(map[string]bool, len(ents))
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		path := filepath.Join(dir, name)
		switch {
		case strings.HasPrefix(name, ".pending-"):
			cleanupStaleCueTemp(dir, path, e, now)
		case strings.HasSuffix(name, ".json"):
			seen[path] = true
			processCueRecordFile(dir, path)
		}
	}
	// 清单被外部删除后，对应告警签名也要清掉，避免长驻进程里只增不减，
	// 也避免同一路径的新清单复用旧签名而漏报。
	for path := range cueRetryWarned {
		if !seen[path] {
			delete(cueRetryWarned, path)
		}
	}
	return nil
}

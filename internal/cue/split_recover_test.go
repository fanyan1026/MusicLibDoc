package cue

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func isolateCueRecoveryDir(t *testing.T) {
	t.Helper()
	old, had := os.LookupEnv("TRIM_PKGVAR")
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()
	t.Cleanup(func() {
		if had {
			_ = os.Setenv("TRIM_PKGVAR", old)
		} else {
			_ = os.Unsetenv("TRIM_PKGVAR")
		}
		store.InitPathsForTest()
	})
}

// 模拟两次 rename 之间进程被杀：正式名缺失、隐藏备份仍在，启动恢复必须把
// 旧分轨搬回正式名并清掉清单。
func TestRecoverPendingRestoresBackupWhenTargetMissing(t *testing.T) {
	isolateCueRecoveryDir(t)
	out := t.TempDir()
	dst := filepath.Join(out, "01 - 第一首.flac")
	bak := filepath.Join(out, ".01 - 第一首.mldbak-abc.flac")
	if err := os.WriteFile(bak, []byte("旧分轨"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeCueRecoveryRecord(dst, bak); err != nil {
		t.Fatalf("写恢复清单失败：%v", err)
	}
	if err := RecoverPending(); err != nil {
		t.Fatalf("恢复失败：%v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "旧分轨" {
		t.Fatalf("正式分轨名应恢复为旧文件：%q err=%v", got, err)
	}
	if _, err := os.Stat(bak); !os.IsNotExist(err) {
		t.Fatalf("备份应改名回正式名：%v", err)
	}
	if _, err := os.Stat(cueRecoveryFile(dst)); !os.IsNotExist(err) {
		t.Fatalf("处理完成后清单应删除：%v", err)
	}
}

// 新文件已发布、只差删备份时被杀：保留正式新文件并清掉隐藏备份与清单。
func TestRecoverPendingKeepsPublishedTargetAndCleansBackup(t *testing.T) {
	isolateCueRecoveryDir(t)
	out := t.TempDir()
	dst := filepath.Join(out, "01 - 第一首.flac")
	bak := filepath.Join(out, ".01 - 第一首.mldbak-def.flac")
	if err := os.WriteFile(dst, []byte("新分轨"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bak, []byte("旧分轨"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeCueRecoveryRecordState(dst, bak, cueRecoveryPublished); err != nil {
		t.Fatal(err)
	}
	if err := RecoverPending(); err != nil {
		t.Fatalf("恢复失败：%v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "新分轨" {
		t.Fatalf("已发布的新分轨不能被覆盖：%q err=%v", got, err)
	}
	if _, err := os.Stat(bak); !os.IsNotExist(err) {
		t.Fatalf("已发布后旧备份应清理：%v", err)
	}
}

// 损坏/伪造的清单不能借恢复机制搬动任意路径。
func TestCueRecoveryRejectsForeignPaths(t *testing.T) {
	validDir := t.TempDir()
	validDst := filepath.Join(validDir, "a.flac")
	validBak := filepath.Join(validDir, ".a.mldbak-1.flac")
	if !validCueRecoveryPair(validDst, validBak) {
		t.Fatal("同目录隐藏备份应被允许")
	}
	other := t.TempDir()
	noBak := filepath.Join(validDir, "a.flac.bak")
	forged := filepath.Join(validDir, ".b.mldbak-1.flac")
	cases := [][2]string{
		{validDst, filepath.Join(other, ".a.mldbak-1.flac")},
		{validDst, noBak},
		{validDst, forged},
		{filepath.Join("relative", "a.flac"), validBak},
		{validDst, ""},
	}
	for _, c := range cases {
		if validCueRecoveryPair(c[0], c[1]) {
			t.Fatalf("不应允许非法恢复对：%v", c)
		}
	}
	// 损坏 JSON 被隔离，不崩溃也不再全局阻塞恢复；同目录其它有效清单照常处理。
	isolateCueRecoveryDir(t)
	dir := cueRecoveryDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte("{oops"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RecoverPending(); err != nil {
		t.Fatalf("损坏清单不应阻塞恢复：%v", err)
	}
	if _, err := os.Stat(bad); !os.IsNotExist(err) {
		t.Fatalf("损坏清单应被改名隔离：%v", err)
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	quarantined := false
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "bad.json.bad-") {
			quarantined = true
		}
	}
	if !quarantined {
		t.Fatal("应留下隔离后的 .bad-* 清单文件")
	}
}

func TestRecoverPendingIsolatesBadRecordButRecoversOthers(t *testing.T) {
	isolateCueRecoveryDir(t)
	dir := cueRecoveryDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bad.json"), []byte("{oops"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	dst := filepath.Join(out, "02 - 第二首.flac")
	bak := filepath.Join(out, ".02 - 第二首.mldbak-x.flac")
	if err := os.WriteFile(bak, []byte("旧分轨2"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeCueRecoveryRecord(dst, bak); err != nil {
		t.Fatal(err)
	}
	if err := RecoverPending(); err != nil {
		t.Fatalf("恢复失败：%v", err)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "旧分轨2" {
		t.Fatalf("有效清单应照常恢复：%q err=%v", got, err)
	}
}

func TestRecoverPendingKeepsUnrecoverableRecordWithoutBlocking(t *testing.T) {
	isolateCueRecoveryDir(t)
	out := t.TempDir()
	blockedDir := filepath.Join(out, "03 - 第三首.flac")
	if err := os.Mkdir(blockedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	blockedBak := filepath.Join(out, ".03 - 第三首.mldbak-dir.flac")
	if err := os.WriteFile(blockedBak, []byte("旧分轨3"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeCueRecoveryRecordState(blockedDir, blockedBak, cueRecoveryPending); err != nil {
		t.Fatal(err)
	}
	okDst := filepath.Join(out, "04 - 第四首.flac")
	okBak := filepath.Join(out, ".04 - 第四首.mldbak-ok.flac")
	if err := os.WriteFile(okBak, []byte("旧分轨4"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeCueRecoveryRecord(okDst, okBak); err != nil {
		t.Fatal(err)
	}
	if err := RecoverPending(); err != nil {
		t.Fatalf("单条不可恢复记录不应阻塞其它目录：%v", err)
	}
	if _, err := os.Stat(cueRecoveryFile(blockedDir)); err != nil {
		t.Fatalf("不可恢复记录的清单应保留重试：%v", err)
	}
	if got, err := os.ReadFile(okDst); err != nil || string(got) != "旧分轨4" {
		t.Fatalf("其它记录应正常恢复：%q err=%v", got, err)
	}
}

func TestRecoverPendingKeepsRollbackBackupWhenTargetOccupied(t *testing.T) {
	isolateCueRecoveryDir(t)
	out := t.TempDir()
	dst := filepath.Join(out, "05 - 第五首.flac")
	bak := filepath.Join(out, ".05 - 第五首.mldbak-r.flac")
	if err := os.WriteFile(dst, []byte("占位新文件"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bak, []byte("旧分轨5"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeCueRecoveryRecordState(dst, bak, cueRecoveryRollback); err != nil {
		t.Fatal(err)
	}
	if err := RecoverPending(); err != nil {
		t.Fatalf("回滚冲突记录不应阻塞启动：%v", err)
	}
	if _, err := os.Stat(bak); err != nil {
		t.Fatalf("回滚未完成时旧备份必须保留：%v", err)
	}
	if _, err := os.Stat(cueRecoveryFile(dst)); err != nil {
		t.Fatalf("回滚冲突的清单应保留待人工处理：%v", err)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "占位新文件" {
		t.Fatalf("不能覆盖提交窗口中出现的文件：%q err=%v", got, err)
	}
}

func TestRecoverPendingKeepsRecordWhenTargetDirUnavailable(t *testing.T) {
	isolateCueRecoveryDir(t)
	out := t.TempDir()
	missingDir := filepath.Join(out, "offline-drive")
	dst := filepath.Join(missingDir, "07 - 第七首.flac")
	bak := filepath.Join(missingDir, ".07 - 第七首.mldbak-o.flac")
	if err := writeCueRecoveryRecord(dst, bak); err != nil {
		t.Fatal(err)
	}
	if err := RecoverPending(); err != nil {
		t.Fatalf("目录暂不可达不应阻塞启动：%v", err)
	}
	if _, err := os.Stat(cueRecoveryFile(dst)); err != nil {
		t.Fatalf("目标目录不可达时应保留清单：%v", err)
	}
}

// 目标目录离线时清单保留；挂载恢复后周期重试自动搬回，无需重启或再次切分。
func TestRecoveryRetryRestoresWhenTargetBecomesAvailable(t *testing.T) {
	isolateCueRecoveryDir(t)
	out := t.TempDir()
	offlineDir := filepath.Join(out, "offline-drive")
	dst := filepath.Join(offlineDir, "07 - 第七首.flac")
	bak := filepath.Join(offlineDir, ".07 - 第七首.mldbak-r.flac")
	if err := writeCueRecoveryRecord(dst, bak); err != nil {
		t.Fatal(err)
	}
	if err := RecoverPending(); err != nil {
		t.Fatalf("目标离线时恢复不应报错：%v", err)
	}
	if _, err := os.Stat(cueRecoveryFile(dst)); err != nil {
		t.Fatalf("目标离线时清单必须保留：%v", err)
	}

	// 整个目录和备份一起出现（真实挂载恢复时不会有中间空窗），再交给周期重试。
	if err := os.MkdirAll(offlineDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bak, []byte("旧分轨"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		recoveryRetryLoop(ctx, 20*time.Millisecond)
	}()
	defer func() {
		cancel()
		<-done
	}()

	deadline := time.Now().Add(3 * time.Second)
	for {
		_, dstErr := os.Stat(dst)
		_, recErr := os.Stat(cueRecoveryFile(dst))
		if dstErr == nil && os.IsNotExist(recErr) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("目标恢复可用后周期重试未完成恢复：dst=%v rec=%v", dstErr, recErr)
		}
		time.Sleep(20 * time.Millisecond)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "旧分轨" {
		t.Fatalf("恢复内容不对：%q err=%v", got, err)
	}
}

func TestStartRecoveryRetryStopsOnCancel(t *testing.T) {
	isolateCueRecoveryDir(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := StartRecoveryRetry(ctx)
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("取消后恢复重试循环应及时退出并关闭完成通道")
	}
}

func TestRecoverPendingCleansStaleTempFiles(t *testing.T) {
	isolateCueRecoveryDir(t)
	dir := cueRecoveryDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	oldTmp := filepath.Join(dir, ".pending-old")
	newTmp := filepath.Join(dir, ".pending-new")
	if err := os.WriteFile(oldTmp, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newTmp, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(oldTmp, time.Now().Add(-2*time.Hour), time.Now().Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := RecoverPending(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(oldTmp); !os.IsNotExist(err) {
		t.Fatalf("超龄临时文件应清理：%v", err)
	}
	if _, err := os.Stat(newTmp); err != nil {
		t.Fatalf("新鲜临时文件应保留：%v", err)
	}
}

func TestCleanupCuePublishedBackupRemovesBackupAndRecord(t *testing.T) {
	isolateCueRecoveryDir(t)
	out := t.TempDir()
	dst := filepath.Join(out, "08 - 第八首.flac")
	bak := filepath.Join(out, ".08 - 第八首.mldbak-p.flac")
	if err := os.WriteFile(dst, []byte("新分轨8"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bak, []byte("旧分轨8"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeCueRecoveryRecord(dst, bak); err != nil {
		t.Fatal(err)
	}
	cleanupCuePublishedBackup(dst, bak)
	if _, err := os.Stat(bak); !os.IsNotExist(err) {
		t.Fatalf("发布后应清理旧备份：%v", err)
	}
	if _, err := os.Stat(cueRecoveryFile(dst)); !os.IsNotExist(err) {
		t.Fatalf("发布后应清理恢复清单：%v", err)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "新分轨8" {
		t.Fatalf("正式分轨不能被动：%q err=%v", got, err)
	}
}

func TestRollbackCueCommitRestoresBackupAndRemovesRecord(t *testing.T) {
	isolateCueRecoveryDir(t)
	out := t.TempDir()
	dst := filepath.Join(out, "09 - 第九首.flac")
	bak := filepath.Join(out, ".09 - 第九首.mldbak-ok.flac")
	if err := os.WriteFile(bak, []byte("旧分轨9"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeCueRecoveryRecord(dst, bak); err != nil {
		t.Fatal(err)
	}
	if err := rollbackCueCommit(dst, bak, "", 9, os.ErrExist); err != nil {
		t.Fatalf("回滚应成功：%v", err)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "旧分轨9" {
		t.Fatalf("正式名应恢复为旧分轨：%q err=%v", got, err)
	}
	if _, err := os.Stat(cueRecoveryFile(dst)); !os.IsNotExist(err) {
		t.Fatalf("回滚成功后应清理清单：%v", err)
	}
}

func TestRecoverPendingPendingRecordKeepsConflictFiles(t *testing.T) {
	isolateCueRecoveryDir(t)
	out := t.TempDir()
	dst := filepath.Join(out, "10 - 第十首.flac")
	bak := filepath.Join(out, ".10 - 第十首.mldbak-c.flac")
	if err := os.WriteFile(dst, []byte("新目标"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bak, []byte("旧分轨10"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeCueRecoveryRecord(dst, bak); err != nil {
		t.Fatal(err)
	}
	if err := RecoverPending(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(bak); err != nil {
		t.Fatalf("状态不确定时旧备份必须保留：%v", err)
	}
	if _, err := os.Stat(cueRecoveryFile(dst)); err != nil {
		t.Fatalf("状态不确定时清单必须保留：%v", err)
	}
	raw, err := os.ReadFile(dst)
	if err != nil || string(raw) != "新目标" {
		t.Fatalf("不能删除或覆盖目标：%q err=%v", raw, err)
	}
}

func TestCleanupCuePublishedBackupToleratesManifestErrors(t *testing.T) {
	isolateCueRecoveryDir(t)
	out := t.TempDir()
	dst := filepath.Join(out, "11 - 第十一首.flac")
	bak := filepath.Join(out, ".11 - 第十一首.mldbak-e.flac")
	if err := os.WriteFile(dst, []byte("新分轨11"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bak, []byte("旧分轨11"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifestDir := cueRecoveryFile(dst)
	if err := os.MkdirAll(manifestDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(manifestDir, "keep"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cleanupCuePublishedBackup(dst, bak)
	if _, err := os.Stat(bak); !os.IsNotExist(err) {
		t.Fatalf("清单读写失败也不应阻止删除已发布后的旧备份：%v", err)
	}
}

func TestCleanupCuePublishedBackupRetriesLaterWhenBackupRemoveFails(t *testing.T) {
	isolateCueRecoveryDir(t)
	out := t.TempDir()
	dst := filepath.Join(out, "12 - 第十二首.flac")
	bakDir := filepath.Join(out, ".12 - 第十二首.mldbak-d.flac")
	if err := os.WriteFile(dst, []byte("新分轨12"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(bakDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bakDir, "keep"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cleanupCuePublishedBackup(dst, bakDir)
	if _, err := os.Stat(bakDir); err != nil {
		t.Fatalf("删除失败的隐藏目录应保留：%v", err)
	}
}

func TestRollbackCueCommitToleratesCorruptManifest(t *testing.T) {
	isolateCueRecoveryDir(t)
	out := t.TempDir()
	dst := filepath.Join(out, "13 - 第十三首.flac")
	bak := filepath.Join(out, ".13 - 第十三首.mldbak-c.flac")
	if err := os.WriteFile(bak, []byte("旧分轨13"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cueRecoveryDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cueRecoveryFile(dst), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := rollbackCueCommit(dst, bak, "", 13, os.ErrExist); err != nil {
		t.Fatalf("清单损坏不应阻止回滚旧文件：%v", err)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "旧分轨13" {
		t.Fatalf("旧分轨应恢复到正式名：%q err=%v", got, err)
	}
}

func TestRecoverPendingQuarantinesUnknownStateWithoutDeletingBackup(t *testing.T) {
	isolateCueRecoveryDir(t)
	out := t.TempDir()
	dst := filepath.Join(out, "15 - 第十五首.flac")
	bak := filepath.Join(out, ".15 - 第十五首.mldbak-u.flac")
	if err := os.WriteFile(dst, []byte("占位新目标"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bak, []byte("旧分轨15"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cueRecoveryDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(cueRecoveryRecord{Dst: dst, Bak: bak, State: "future-state"})
	if err != nil {
		t.Fatal(err)
	}
	bad := cueRecoveryFile(dst)
	if err := os.WriteFile(bad, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RecoverPending(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(bak); err != nil {
		t.Fatalf("未知状态绝不能被当成 published 删除旧备份：%v", err)
	}
	if _, err := os.Stat(bad); !os.IsNotExist(err) {
		t.Fatalf("未知状态清单应被隔离：%v", err)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "占位新目标" {
		t.Fatalf("正式文件不能被动：%q err=%v", got, err)
	}
}

func TestRecoverPendingPublishingWithTmpGoneConvergesAsPublished(t *testing.T) {
	isolateCueRecoveryDir(t)
	out := t.TempDir()
	dst := filepath.Join(out, "16 - 第十六首.flac")
	bak := filepath.Join(out, ".16 - 第十六首.mldbak-pub.flac")
	tmp := filepath.Join(out, ".16 - 第十六首.mldpart-gone.flac")
	if err := os.WriteFile(dst, []byte("新分轨16"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bak, []byte("旧分轨16"), 0o600); err != nil {
		t.Fatal(err)
	}
	dstInfo, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(cueRecoveryRecord{
		Dst: dst, Bak: bak, Tmp: tmp, State: cueRecoveryPublishing,
		TmpSize: dstInfo.Size(), TmpMod: dstInfo.ModTime().UnixNano(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cueRecoveryDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	record := cueRecoveryFile(dst)
	if err := os.WriteFile(record, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RecoverPending(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(bak); !os.IsNotExist(err) {
		t.Fatalf("已发布但没标 published 的旧备份应收敛清理：%v", err)
	}
	if _, err := os.Stat(record); !os.IsNotExist(err) {
		t.Fatalf("收敛后应清理清单：%v", err)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "新分轨16" {
		t.Fatalf("应保留已发布的新分轨：%q err=%v", got, err)
	}
}

func TestRecoverPendingPublishingBeforeRenameRestoresOldAndCleansTmp(t *testing.T) {
	isolateCueRecoveryDir(t)
	out := t.TempDir()
	dst := filepath.Join(out, "17 - 第十七首.flac")
	bak := filepath.Join(out, ".17 - 第十七首.mldbak-old.flac")
	tmp := filepath.Join(out, ".17 - 第十七首.mldpart-live.flac")
	if err := os.WriteFile(bak, []byte("旧分轨17"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tmp, []byte("半成品"), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(cueRecoveryRecord{
		Dst: dst, Bak: bak, Tmp: tmp, State: cueRecoveryPublishing,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cueRecoveryDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cueRecoveryFile(dst), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RecoverPending(); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "旧分轨17" {
		t.Fatalf("未发布时应恢复旧分轨：%q err=%v", got, err)
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatalf("恢复旧分轨后应清理隐藏半成品：%v", err)
	}
	if _, err := os.Stat(cueRecoveryFile(dst)); !os.IsNotExist(err) {
		t.Fatalf("恢复成功后应清理清单：%v", err)
	}
}

func TestCueRecoveryRejectsUnknownStateWrites(t *testing.T) {
	isolateCueRecoveryDir(t)
	out := t.TempDir()
	dst := filepath.Join(out, "18 - 第十八首.flac")
	bak := filepath.Join(out, ".18 - 第十八首.mldbak-x.flac")
	if err := writeCueRecoveryRecordState(dst, bak, "future-state"); err == nil {
		t.Fatal("未知状态不应允许写入清单")
	}
	if err := updateCueRecoveryState(dst, "future-state"); err == nil {
		t.Fatal("未知状态不应允许更新清单")
	}
}

func TestValidCueRecoveryTmpRejectsForgedPaths(t *testing.T) {
	out := t.TempDir()
	dst := filepath.Join(out, "a.flac")
	other := t.TempDir()
	valid := filepath.Join(out, ".a.mldpart-1.flac")
	if !validCueRecoveryTmp(dst, valid) {
		t.Fatal("同目录隐藏半成品应被允许")
	}
	cases := []string{
		"",
		filepath.Join("relative", ".a.mldpart-1.flac"),
		filepath.Join(other, ".a.mldpart-1.flac"),
		filepath.Join(out, ".b.mldpart-1.flac"),
		filepath.Join(out, ".a.mldbak-1.flac"),
		filepath.Join(out, ".a.mldpart-1.wav"),
	}
	for _, tmp := range cases {
		if validCueRecoveryTmp(dst, tmp) {
			t.Fatalf("非法临时文件路径不应允许：%s", tmp)
		}
	}
}

func TestRecoverPendingPublishingConflictWithTmpStillPresent(t *testing.T) {
	isolateCueRecoveryDir(t)
	out := t.TempDir()
	dst := filepath.Join(out, "19 - 第十九首.flac")
	bak := filepath.Join(out, ".19 - 第十九首.mldbak-live.flac")
	tmp := filepath.Join(out, ".19 - 第十九首.mldpart-live.flac")
	if err := os.WriteFile(dst, []byte("占位新目标"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bak, []byte("旧分轨19"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tmp, []byte("半成品"), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(cueRecoveryRecord{
		Dst: dst, Bak: bak, Tmp: tmp, State: cueRecoveryPublishing,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cueRecoveryDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cueRecoveryFile(dst), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RecoverPending(); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{bak, tmp, cueRecoveryFile(dst)} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("冲突未明时不能清理任何文件 %s：%v", p, err)
		}
	}
}

func TestRecoverPendingBeforeBackupRenameCleansTmp(t *testing.T) {
	isolateCueRecoveryDir(t)
	out := t.TempDir()
	dst := filepath.Join(out, "20 - 第二十首.flac")
	bak := filepath.Join(out, ".20 - 第二十首.mldbak-unused.flac")
	tmp := filepath.Join(out, ".20 - 第二十首.mldpart-pre.flac")
	if err := os.WriteFile(dst, []byte("旧分轨20"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tmp, []byte("半成品"), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(cueRecoveryRecord{
		Dst: dst, Bak: bak, Tmp: tmp, State: cueRecoveryPending,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cueRecoveryDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cueRecoveryFile(dst), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RecoverPending(); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "旧分轨20" {
		t.Fatalf("正式文件不能被动：%q err=%v", got, err)
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatalf("未备份前的半成品应清理：%v", err)
	}
	if _, err := os.Stat(cueRecoveryFile(dst)); !os.IsNotExist(err) {
		t.Fatalf("过期清单应清理：%v", err)
	}
}

func TestRecoverPendingPublishingTmpGoneConflictKeepsBackup(t *testing.T) {
	cases := []struct {
		name string
		size int64
		mod  int64
	}{
		{name: "missing-fingerprint"},
		{name: "mismatched-fingerprint", size: 999, mod: time.Now().Add(-time.Hour).UnixNano()},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			isolateCueRecoveryDir(t)
			out := t.TempDir()
			dst := filepath.Join(out, "21 - 第二十一首"+tc.name+".flac")
			bak := filepath.Join(out, ".21 - 第二十一首"+tc.name+".mldbak-c.flac")
			tmp := filepath.Join(out, ".21 - 第二十一首"+tc.name+".mldpart-gone.flac")
			if err := os.WriteFile(dst, []byte("foreign conflict"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(bak, []byte("旧分轨21"), 0o600); err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(cueRecoveryRecord{
				Dst: dst, Bak: bak, Tmp: tmp, State: cueRecoveryPublishing,
				TmpSize: tc.size, TmpMod: tc.mod,
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(cueRecoveryDir(), 0o700); err != nil {
				t.Fatal(err)
			}
			record := cueRecoveryFile(dst)
			if err := os.WriteFile(record, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := RecoverPending(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(bak); err != nil {
				t.Fatalf("case %d 冲突场景不能把旧备份当已发布删除：%v", i, err)
			}
			if _, err := os.Stat(record); err != nil {
				t.Fatalf("case %d 冲突场景必须保留清单待人工确认：%v", i, err)
			}
			if got, err := os.ReadFile(dst); err != nil || string(got) != "foreign conflict" {
				t.Fatalf("case %d 不能覆盖冲突目标：%q err=%v", i, got, err)
			}
		})
	}
}

func TestRecoverPendingPendingWithMissingTargetRestoresAndCleansTmp(t *testing.T) {
	isolateCueRecoveryDir(t)
	out := t.TempDir()
	dst := filepath.Join(out, "22 - 第二十二首.flac")
	bak := filepath.Join(out, ".22 - 第二十二首.mldbak-p.flac")
	tmp := filepath.Join(out, ".22 - 第二十二首.mldpart-p.flac")
	if err := os.WriteFile(bak, []byte("旧分轨22"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tmp, []byte("半成品"), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(cueRecoveryRecord{
		Dst: dst, Bak: bak, Tmp: tmp, State: cueRecoveryPending,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cueRecoveryDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cueRecoveryFile(dst), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RecoverPending(); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "旧分轨22" {
		t.Fatalf("pending 状态目标缺失应恢复旧分轨：%q err=%v", got, err)
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatalf("恢复旧分轨后 pending 状态的隐藏半成品也应清理：%v", err)
	}
	if _, err := os.Stat(cueRecoveryFile(dst)); !os.IsNotExist(err) {
		t.Fatalf("恢复成功后应清理清单：%v", err)
	}
}

func TestRollbackCueCommitKeepsTmpWhenStateUpdateFails(t *testing.T) {
	isolateCueRecoveryDir(t)
	out := t.TempDir()
	dst := filepath.Join(out, "23 - 第二十三首.flac")
	bak := filepath.Join(out, ".23 - 第二十三首.mldbak-r.flac")
	tmp := filepath.Join(out, ".23 - 第二十三首.mldpart-r.flac")
	if err := os.WriteFile(dst, []byte("foreign conflict"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bak, []byte("旧分轨23"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tmp, []byte("半成品"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifestDir := cueRecoveryFile(dst)
	if err := os.MkdirAll(manifestDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(manifestDir, "keep"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := rollbackCueCommit(dst, bak, tmp, 23, os.ErrExist); err == nil {
		t.Fatal("清单更新失败且回滚目标被占用时应返回错误")
	}
	if _, err := os.Stat(tmp); err != nil {
		t.Fatalf("清单回滚状态写入失败时必须保留 tmp：%v", err)
	}
	if _, err := os.Stat(bak); err != nil {
		t.Fatalf("旧备份必须保留：%v", err)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "foreign conflict" {
		t.Fatalf("冲突目标不能被覆盖：%q err=%v", got, err)
	}
}

func TestRollbackCueCommitRestoresBackupAndCleansTmpAfterStateFailure(t *testing.T) {
	isolateCueRecoveryDir(t)
	out := t.TempDir()
	dst := filepath.Join(out, "25 - 第二十五首.flac")
	bak := filepath.Join(out, ".25 - 第二十五首.mldbak-r.flac")
	tmp := filepath.Join(out, ".25 - 第二十五首.mldpart-r.flac")
	if err := os.WriteFile(bak, []byte("旧分轨25"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tmp, []byte("半成品"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifestDir := cueRecoveryFile(dst)
	if err := os.MkdirAll(manifestDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(manifestDir, "keep"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := rollbackCueCommit(dst, bak, tmp, 25, os.ErrExist); err != nil {
		t.Fatalf("旧备份成功恢复时不应返回错误：%v", err)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "旧分轨25" {
		t.Fatalf("应恢复旧分轨：%q err=%v", got, err)
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatalf("旧备份已恢复后应清理 tmp：%v", err)
	}
}

func TestRecoverPendingRestoredBackupWithResidualRecordConverges(t *testing.T) {
	for _, state := range []string{cueRecoveryPending, cueRecoveryPublishing} {
		t.Run(state, func(t *testing.T) {
			isolateCueRecoveryDir(t)
			out := t.TempDir()
			dst := filepath.Join(out, "26 - 第二十六首"+state+".flac")
			bak := filepath.Join(out, ".26 - 第二十六首"+state+".mldbak-r.flac")
			tmp := filepath.Join(out, ".26 - 第二十六首"+state+".mldpart-r.flac")
			if err := os.WriteFile(dst, []byte("已恢复旧分轨"), 0o600); err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(cueRecoveryRecord{
				Dst: dst, Bak: bak, Tmp: tmp, State: state,
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(cueRecoveryDir(), 0o700); err != nil {
				t.Fatal(err)
			}
			record := cueRecoveryFile(dst)
			if err := os.WriteFile(record, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := RecoverPending(); err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(dst); err != nil || string(got) != "已恢复旧分轨" {
				t.Fatalf("已恢复的旧分轨不应被改动：%q err=%v", got, err)
			}
			if _, err := os.Stat(record); !os.IsNotExist(err) {
				t.Fatalf("备份缺失且 tmp 已清的残留清单应收敛清理：%v", err)
			}
		})
	}
}

func TestWriteCueRecoveryCommitRecordStoresTmpFingerprint(t *testing.T) {
	isolateCueRecoveryDir(t)
	out := t.TempDir()
	dst := filepath.Join(out, "24 - 第二十四首.flac")
	bak := filepath.Join(out, ".24 - 第二十四首.mldbak-p.flac")
	tmp := filepath.Join(out, ".24 - 第二十四首.mldpart-p.flac")
	if err := os.WriteFile(tmp, []byte("half-ready"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeCueRecoveryCommitRecord(dst, bak, tmp); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(cueRecoveryFile(dst))
	if err != nil {
		t.Fatal(err)
	}
	var rec cueRecoveryRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if rec.TmpSize != info.Size() || rec.TmpMod != info.ModTime().UnixNano() {
		t.Fatalf("清单应记录待发布文件大小与修改时间：%+v", rec)
	}
}

func TestRecoverPendingRejectsDirectoryBackup(t *testing.T) {
	isolateCueRecoveryDir(t)
	out := t.TempDir()
	dst := filepath.Join(out, "14 - 第十四首.flac")
	bakDir := filepath.Join(out, ".14 - 第十四首.mldbak-d.flac")
	if err := os.MkdirAll(bakDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeCueRecoveryRecord(dst, bakDir); err != nil {
		t.Fatal(err)
	}
	if err := RecoverPending(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("目录备份不应被当成文件恢复：%v", err)
	}
	if _, err := os.Stat(cueRecoveryFile(dst)); err != nil {
		t.Fatalf("未处理的目录备份清单应保留：%v", err)
	}
}

func TestRollbackCueCommitKeepsRecordOnFailure(t *testing.T) {
	isolateCueRecoveryDir(t)
	out := t.TempDir()
	dst := filepath.Join(out, "06 - 第六首.flac")
	bak := filepath.Join(out, ".06 - 第六首.mldbak-f.flac")
	if err := os.WriteFile(dst, []byte("新占位"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bak, []byte("旧分轨6"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeCueRecoveryRecord(dst, bak); err != nil {
		t.Fatal(err)
	}
	if err := rollbackCueCommit(dst, bak, "", 1, os.ErrExist); err == nil {
		t.Fatal("目标被占用时回滚应失败")
	}
	raw, err := os.ReadFile(cueRecoveryFile(dst))
	if err != nil {
		t.Fatalf("回滚失败后清单必须保留：%v", err)
	}
	if !strings.Contains(string(raw), cueRecoveryRollback) {
		t.Fatalf("清单应标记 rollback 状态：%s", raw)
	}
	if _, err := os.Stat(bak); err != nil {
		t.Fatalf("回滚失败后旧备份必须保留：%v", err)
	}
}

func TestRecoverPendingPrunesMissingRetryWarnings(t *testing.T) {
	isolateCueRecoveryDir(t)
	out := t.TempDir()
	missingDir := filepath.Join(out, "offline-drive")
	dst := filepath.Join(missingDir, "05 - 第五首.flac")
	bak := filepath.Join(missingDir, ".05 - 第五首.mldbak-p.flac")
	if err := writeCueRecoveryRecord(dst, bak); err != nil {
		t.Fatal(err)
	}
	retainedPath := cueRecoveryFile(dst)
	stalePath := filepath.Join(cueRecoveryDir(), "removed-record.json")
	cueRecoveryMu.Lock()
	cueRetryWarned[retainedPath] = "offline"
	cueRetryWarned[stalePath] = "old-error"
	cueRecoveryMu.Unlock()

	if err := RecoverPending(); err != nil {
		t.Fatalf("恢复扫描不应因清理旧告警而失败：%v", err)
	}
	cueRecoveryMu.Lock()
	_, retained := cueRetryWarned[retainedPath]
	_, stale := cueRetryWarned[stalePath]
	cueRecoveryMu.Unlock()
	if !retained {
		t.Fatal("仍存在清单的告警签名不应被清理")
	}
	if stale {
		t.Fatal("清单已不存在时应清理对应告警签名")
	}
}

package store

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestTxDerivedDetailCodeCoversAllBases(t *testing.T) {
	for _, base := range txDetailBaseCodes {
		if got := txDerivedDetailCode(base, true, false); got != base+txDetailRestoredSuffix {
			t.Fatalf("%s 还原状态应为 %s，得到 %s", base, base+txDetailRestoredSuffix, got)
		}
		if got := txDerivedDetailCode(base, false, true); got != base+txDetailDeletedSuffix {
			t.Fatalf("%s 删除状态应为 %s，得到 %s", base, base+txDetailDeletedSuffix, got)
		}
		if got := txDerivedDetailCode(base, false, false); got != base {
			t.Fatalf("%s 无状态不应改码，得到 %s", base, got)
		}
	}
	if got := txDerivedDetailCode("other_code", true, false); got != "other_code" {
		t.Fatalf("非事务码不应派生后缀，得到 %s", got)
	}
}

func TestTxWriteSuccessLeavesNoStage(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(p, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := TxWrite(p, func() error { return os.WriteFile(p, []byte("new"), 0o644) }, func(path string) error {
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if string(b) != "new" {
			return errors.New("内容不符")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("写入应成功: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".*.mltx-*")); len(left) != 0 {
		t.Fatalf("成功后不应残留留底: %v", left)
	}
}

func TestCaptureOpenTxFileIDDoesNotAdoptReplacement(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "fresh.lrc")
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	owned, err := captureOpenTxFileID(f)
	if err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	// 先把旧文件改名留作另一个路径，避免 Linux tmpfs/overlayfs 在 Remove 后
	// 立刻复用同一 inode，让断言稳定验证“身份不同”而不是依赖 inode 分配。
	if err := os.Rename(p, filepath.Join(dir, "previous.lrc")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("other"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := removeNewFileIfOwned(p, owned); !errors.Is(err, errNewFileReplaced) {
		t.Fatalf("路径被替换后应拒绝删除，得到 %v", err)
	}
	if b, err := os.ReadFile(p); err != nil || string(b) != "other" {
		t.Fatalf("并发写入者文件被误删：content=%q err=%v", b, err)
	}
}

func TestTxWriteRollbackRestoresContentAndMode(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(p, []byte("old"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o640); err != nil {
		t.Fatal(err)
	}
	err := TxWrite(p, func() error { return os.WriteFile(p, []byte("half"), 0o600) }, func(path string) error {
		return core.NewDetailError("lrc_readback_io", errors.New("读回不一致"), map[string]any{"path": "song.lrc"})
	})
	if err == nil || !strings.Contains(err.Error(), "已自动还原") {
		t.Fatalf("应报已自动还原，得到 %v", err)
	}
	de, ok := core.DetailErrorOf(err)
	if !ok || de.Code != "lrc_readback_io_restored" {
		t.Fatalf("事务包装后 code 应保留并带还原状态，得到 %#v", de)
	}
	if de.Params["tx_restored"] != true || de.Params["tx_deleted"] != false {
		t.Fatalf("事务状态参数 = %#v", de.Params)
	}
	b, rerr := os.ReadFile(p)
	if rerr != nil {
		t.Fatal(rerr)
	}
	if string(b) != "old" {
		t.Fatalf("还原后内容应为 old，得到 %q", b)
	}
	if runtime.GOOS != "windows" { // Windows 只支持只读位，权限断言在 Linux 上验证
		if info, serr := os.Stat(p); serr == nil {
			if perm := info.Mode().Perm(); perm != 0o640 {
				t.Fatalf("还原后权限应保持 0640，得到 %04o", perm)
			}
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".*.mltx-*")); len(left) != 0 {
		t.Fatalf("还原成功后不应残留留底: %v", left)
	}
}

func TestTxWriteWriteErrorAlsoRollsBack(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(p, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := TxWrite(p, func() error { return errors.New("磁盘满") }, nil)
	if err == nil {
		t.Fatal("写入失败应返回错误")
	}
	b, _ := os.ReadFile(p)
	if string(b) != "old" {
		t.Fatalf("写入失败应还原原内容，得到 %q", b)
	}
}

func TestTxWriteNewFileFailureRemovesPartial(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "fresh.lrc")
	err := TxWrite(p, func() error {
		if err := os.WriteFile(p, []byte("partial"), 0o644); err != nil {
			return err
		}
		return errors.New("写到一半失败")
	}, nil)
	if err == nil {
		t.Fatal("应返回错误")
	}
	if _, serr := os.Stat(p); !os.IsNotExist(serr) {
		t.Fatalf("新建失败应删掉半成品，仍存在: %v", serr)
	}
}

func TestTxWriteWriteFailureKeepsConcurrentPublishedFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "fresh.lrc")
	played := filepath.Join(dir, "other.tmp")
	err := TxWrite(p, func() error {
		if err := os.WriteFile(played, []byte("concurrent"), 0o644); err != nil {
			return err
		}
		if err := os.Rename(played, p); err != nil {
			return err
		}
		return errors.New("本次写入失败")
	}, nil)
	if err == nil {
		t.Fatal("应返回写入错误")
	}
	b, rerr := os.ReadFile(p)
	if rerr != nil || string(b) != "concurrent" {
		t.Fatalf("并发写入者发布的文件被误删：content=%q err=%v", b, rerr)
	}
	if !strings.Contains(err.Error(), "未删除") {
		t.Fatalf("错误信息应说明未删除并发文件，得到 %v", err)
	}
}

func TestTxWriteVerifyFailureKeepsConcurrentReplacement(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "fresh.lrc")
	verr := core.NewDetailError("lrc_write_verify_failed", errors.New("校验失败"), nil)
	err := TxWrite(p, func() error { return os.WriteFile(p, []byte("ours"), 0o644) }, func(path string) error {
		tmp := path + ".other"
		if werr := os.WriteFile(tmp, []byte("concurrent"), 0o644); werr != nil {
			return werr
		}
		if rerr := os.Rename(tmp, path); rerr != nil {
			return rerr
		}
		return verr
	})
	if err == nil {
		t.Fatal("应返回校验错误")
	}
	b, rerr := os.ReadFile(p)
	if rerr != nil || string(b) != "concurrent" {
		t.Fatalf("校验失败清理误删并发替换的文件：content=%q err=%v", b, rerr)
	}
	de, ok := core.DetailErrorOf(err)
	if !ok || de.Params["tx_deleted"] != false {
		t.Fatalf("保留并发文件时 tx_deleted 必须为 false：%#v", de)
	}
}

func TestTxWriteVerifyFailureOnNewFileSaysCannotRestore(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "fresh.lrc")
	err := TxWrite(p, func() error { return os.WriteFile(p, []byte("x"), 0o644) }, func(string) error {
		return errors.New("校验失败")
	})
	if err == nil || !strings.Contains(err.Error(), "无法自动还原") {
		t.Fatalf("新建文件校验失败应说明无法还原，得到 %v", err)
	}
	if _, serr := os.Stat(p); !os.IsNotExist(serr) {
		t.Fatalf("新建文件校验失败应删掉半成品，仍存在: %v", serr)
	}
}

// 新建文件校验失败但半成品删不掉（这里换成非空目录让 Remove 必失败）：
// 错误信息必须如实说明删除失败并给出路径，不能谎称“已删除新建文件”。
func TestTxWriteVerifyFailureReportsRemoveError(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "fresh.lrc")
	err := TxWrite(p, func() error { return os.WriteFile(p, []byte("x"), 0o644) }, func(string) error {
		if rerr := os.Remove(p); rerr != nil {
			return rerr
		}
		if merr := os.Mkdir(p, 0o755); merr != nil {
			return merr
		}
		if werr := os.WriteFile(filepath.Join(p, "held"), []byte("x"), 0o644); werr != nil {
			return werr
		}
		return core.NewDetailError("lrc_write_verify_failed", errors.New("校验失败"), nil)
	})
	if err == nil || !strings.Contains(err.Error(), "新建文件删除失败") || !strings.Contains(err.Error(), p) {
		t.Fatalf("删除半成品失败应如实报错并带路径，得到 %v", err)
	}
	if strings.Contains(err.Error(), "已删除新建文件") {
		t.Fatalf("删除失败时不能声称已删除新建文件：%v", err)
	}
	de, ok := core.DetailErrorOf(err)
	if !ok || de.Code != "lrc_write_verify_failed" {
		t.Fatalf("删除失败时 detail_code 应退回基础码，得到 %#v", de)
	}
	if de.Params["tx_deleted"] != false || de.Params["tx_restored"] != false {
		t.Fatalf("文件仍在盘上时 tx_deleted/tx_restored 都应为 false：%#v", de.Params)
	}
}

// 还原本身失败时（这里把原路径换成一个同名目录，rename 与整份复制都会失败），
// 唯一一份原内容必须留在留底文件里，并提示路径，不能跟着一起删掉。
func TestTxWriteKeepsStageWhenRestoreFails(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(p, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := TxWrite(p, func() error {
		if rerr := os.Remove(p); rerr != nil {
			return rerr
		}
		if merr := os.Mkdir(p, 0o755); merr != nil {
			return merr
		}
		return errors.New("写入失败")
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "原内容保留在") {
		t.Fatalf("还原失败应提示留底位置，得到 %v", err)
	}
	left, _ := filepath.Glob(filepath.Join(dir, ".*.mltx-*"))
	if len(left) == 0 {
		t.Fatal("还原失败时留底不能被删除")
	}
	b, _ := os.ReadFile(left[0])
	if string(b) != "old" {
		t.Fatalf("留底内容应为原始内容，得到 %q", b)
	}
}

// 写入时只清同目录的超龄留底：启动时不再全库 WalkDir 找崩溃残骸。
func TestTxWriteSweepsStaleStageInSameDir(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(p, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(dir, ".song.lrc.mltx-0123456789ab")
	fresh := filepath.Join(dir, ".song.lrc.mltx-abcdefabcdef")
	for _, name := range []string{stale, fresh} {
		if err := os.WriteFile(name, []byte("stage"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	oldTime := time.Now().Add(-(TxSweepMaxAge + time.Hour))
	if err := os.Chtimes(stale, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	if err := TxWrite(p, func() error { return os.WriteFile(p, []byte("new"), 0o644) }, nil); err != nil {
		t.Fatalf("写入应成功: %v", err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("超龄同目录留底应被清掉: %v", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("新鲜留底不能删，避免误删正在写入的副本: %v", err)
	}
}

// 超龄清扫要覆盖各类写入 staging 残骸，但不能误删覆盖前备份和 CUE 恢复半成品。
func TestTxWriteSweepsStaleWriteTempVariants(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(p, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	stale := []string{
		".ldtag-old.flac",
		".ldtmp-old.flac",
		".song.123456.mldtmp.mp3",
		".mldpublish-123456",
		".mldmove-abcdef",
		".songloft-tag-old.flac",
		".mld-write-test-old",
	}
	kept := []string{
		".ldtag-fresh.flac",
		".song.mldbak-old.flac",
		".song.mldpart-old.flac",
		".user-hidden-file",
	}
	oldTime := time.Now().Add(-(TxSweepMaxAge + time.Hour))
	for _, name := range append(append([]string{}, stale...), kept...) {
		full := filepath.Join(dir, name)
		if err := os.WriteFile(full, []byte("tmp"), 0o644); err != nil {
			t.Fatal(err)
		}
		if name != ".ldtag-fresh.flac" {
			if err := os.Chtimes(full, oldTime, oldTime); err != nil {
				t.Fatal(err)
			}
		}
	}
	// 目录即使名字像临时文件也不能被当成普通文件删掉。
	oldDir := filepath.Join(dir, ".mldpublish-dir")
	if err := os.Mkdir(oldDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(oldDir, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	if err := TxWrite(p, func() error { return os.WriteFile(p, []byte("new"), 0o644) }, nil); err != nil {
		t.Fatalf("写入应成功: %v", err)
	}
	for _, name := range stale {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("超龄 staging 临时文件应清理：%s err=%v", name, err)
		}
	}
	for _, name := range kept {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("不能误删保留文件：%s err=%v", name, err)
		}
	}
	if st, err := os.Stat(oldDir); err != nil || !st.IsDir() {
		t.Fatalf("目录不能被清扫：err=%v", err)
	}
}

// 新格式 .ldtag-t<时间戳>-* 按创建时间判断，不依赖可能继承原文件的 ModTime。
func TestWriteTempNameCoversTagAndProbePrefixes(t *testing.T) {
	for _, name := range []string{".songloft-tag-x", ".mld-write-test-x", ".a.mldtmp-123"} {
		if !IsWriteTempName(name) || !isSweepableTxTempName(name) {
			t.Fatalf("应识别为可清扫临时文件：%s", name)
		}
	}
	for _, name := range []string{"songloft-tag-x", ".mldbak-keep", ".mldpart-keep"} {
		if isSweepableTxTempName(name) {
			t.Fatalf("不应按超龄盲删：%s", name)
		}
	}
}

func TestSweepStaleWriteTempsUsesLdtagCreationTime(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	old := now.Add(-(TxSweepMaxAge + time.Hour))
	staleByTime := filepath.Join(dir, ".ldtag-t"+strconv.FormatInt(old.UnixNano(), 10)+"-abc.flac")
	activeByTime := filepath.Join(dir, ".ldtag-t"+strconv.FormatInt(now.UnixNano(), 10)+"-abc.flac")
	legacyStale := filepath.Join(dir, ".ldtag-legacy-old.flac")
	for _, name := range []string{staleByTime, activeByTime, legacyStale} {
		if err := os.WriteFile(name, []byte("tmp"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// staleByTime 的 mtime 很新，仍应按文件名时间判超龄；activeByTime 的 mtime
	// 模拟硬链接继承的旧时间，仍应按文件名时间保留。
	if err := os.Chtimes(legacyStale, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(activeByTime, old, old); err != nil {
		t.Fatal(err)
	}
	MaybeSweepStaleWriteTemps(dir)
	for _, name := range []string{staleByTime, legacyStale} {
		if _, err := os.Stat(name); !os.IsNotExist(err) {
			t.Fatalf("应清理超龄 staging：%s err=%v", name, err)
		}
	}
	if _, err := os.Stat(activeByTime); err != nil {
		t.Fatalf("新时间戳 staging 即使继承旧 mtime 也不应被清理：%v", err)
	}
}

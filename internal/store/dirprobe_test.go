package store

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// testDirProbeAt 读上次体检完成时间（测试与实现在同一个包，直接读状态即可）。
func testDirProbeAt() time.Time {
	dirProbeMu.Lock()
	defer dirProbeMu.Unlock()
	return dirProbeAt
}

func waitProbeDone(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !DirProbeRunning() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("体检未在 5 秒内结束")
}

func TestCheckDirAccess(t *testing.T) {
	dir := t.TempDir()
	if err := CheckDirAccess(dir, true); err != nil {
		t.Fatalf("临时目录应可读写：%v", err)
	}
	missing := filepath.Join(dir, "missing")
	if err := CheckDirAccess(missing, false); err == nil {
		t.Fatal("不存在的目录应返回错误")
	}
	// 检查不应留下临时文件。
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), dirProbeFilePrefix) {
			t.Fatalf("探测临时文件未清理：%s", e.Name())
		}
	}
}

func TestDescribeFSAccessErrorPermission(t *testing.T) {
	err := fmt.Errorf("open: %w", fs.ErrPermission)
	msg := DescribeFSAccessError(err, "/vol1/music", true)
	if !strings.Contains(msg, "访问权限") || !strings.Contains(msg, "/vol1/music") {
		t.Fatalf("权限错误提示缺少目录或授权指引：%s", msg)
	}
	if !strings.Contains(msg, "写入") {
		t.Fatalf("写检查应提示「写入」：%s", msg)
	}
	msg = DescribeFSAccessError(err, "/vol1/music", false)
	if !strings.Contains(msg, "读取") {
		t.Fatalf("读检查应提示「读取」：%s", msg)
	}
}

func TestDescribeFSAccessErrorNotExist(t *testing.T) {
	msg := DescribeFSAccessError(fs.ErrNotExist, "/vol1/gone", false)
	if !strings.Contains(msg, "不存在") {
		t.Fatalf("不存在的目录应明确提示：%s", msg)
	}
}

// 子目录不设上限：以前 500 个就截断，大库永远体检不全。
func TestProbeOneRootFullNoTruncation(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 20; i++ {
		if err := os.MkdirAll(filepath.Join(root, fmt.Sprintf("d%02d", i)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	p := probeOneRootFull(root, map[string]bool{})
	if !p.Readable || !p.Writable {
		t.Fatalf("临时根目录应可读写：%+v", p)
	}
	if p.SubTotal != 20 || p.Checked != 21 {
		t.Fatalf("应完整检查 21 个目录，实际子目录 %d / 已检查 %d", p.SubTotal, p.Checked)
	}
	if len(p.Failed) != 0 {
		t.Fatalf("不应有失败目录：%+v", p.Failed)
	}
	if p.At == "" {
		t.Fatal("完成时间不能为空")
	}
}

func TestProbeOneRootFullSkipsHiddenAndExcluded(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{".hidden", "@eaDir", "album"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	p := probeOneRootFull(root, map[string]bool{"@eaDir": true})
	if p.SubTotal != 1 {
		t.Fatalf("隐藏/排除目录不应计入：sub_total=%d", p.SubTotal)
	}
}

func TestStartDirProbeRejectsConcurrent(t *testing.T) {
	// 隔离数据目录：StartDirProbe 会读真实配置。开发机上若配置了大曲库，
	// 这条用例会跑去体检整个音乐库，既慢又不稳定。
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	InitPathsForTest()
	if !dirProbeBusy.TryLock() {
		t.Fatal("锁被占用：用例之间不应有体检在跑")
	}
	if StartDirProbe() {
		dirProbeBusy.Unlock()
		t.Fatal("已有一轮在跑时不应再启动")
	}
	dirProbeBusy.Unlock()
	if !StartDirProbe() {
		t.Fatal("空闲时应能启动体检")
	}
	waitProbeDone(t)
}

// 体检被取消时不得覆盖上一次结果，也不能写入不完整的时间戳。
func TestCancelKeepsPreviousResult(t *testing.T) {
	dirProbeMu.Lock()
	dirProbeResults = []DirProbe{{Dir: "/prev", Readable: true}}
	dirProbeAt = time.Now()
	oldAt := dirProbeAt
	dirProbeMu.Unlock()
	t.Cleanup(func() {
		dirProbeMu.Lock()
		dirProbeResults = nil
		dirProbeAt = time.Time{}
		dirProbeMu.Unlock()
	})

	dirProbeCancel.Store(true)
	runFullDirProbe(Obj{"music_dirs": []interface{}{t.TempDir()}})
	dirProbeCancel.Store(false)

	if !testDirProbeAt().Equal(oldAt) {
		t.Fatal("取消后不应更新时间戳")
	}
	got := DirProbeResults()
	if len(got) != 1 || got[0].Dir != "/prev" {
		t.Fatalf("取消后应保留上一次结果：%+v", got)
	}
}

func TestDirProbeResultsCapped(t *testing.T) {
	var failed []DirProbeFailure
	for i := 0; i < 5; i++ {
		failed = append(failed, DirProbeFailure{Dir: fmt.Sprintf("/x/%d", i), Reason: "permission denied"})
	}
	dirProbeMu.Lock()
	dirProbeResults = []DirProbe{{Dir: "/x", Failed: failed}}
	dirProbeMu.Unlock()
	t.Cleanup(func() {
		dirProbeMu.Lock()
		dirProbeResults = nil
		dirProbeMu.Unlock()
	})

	got := DirProbeResultsCapped(2)
	if len(got) != 1 {
		t.Fatalf("根数量错误：%d", len(got))
	}
	if len(got[0].Failed) != 2 || got[0].FailedTotal != 5 || !got[0].FailedTruncated {
		t.Fatalf("截断结果错误：len=%d total=%d truncated=%v",
			len(got[0].Failed), got[0].FailedTotal, got[0].FailedTruncated)
	}
	// 截断只作用于返回副本，内部完整清单必须保留，供下载接口使用。
	if full := DirProbeResults(); len(full[0].Failed) != 5 {
		t.Fatalf("内部完整结果被截断：%d", len(full[0].Failed))
	}
	// limit<=0 不截断，但仍要填真实总数。
	if all := DirProbeResultsCapped(0); len(all[0].Failed) != 5 || all[0].FailedTotal != 5 || all[0].FailedTruncated {
		t.Fatal("limit<=0 时不应截断")
	}
}

func TestWrapDirWriteErrorIdempotent(t *testing.T) {
	orig := &os.PathError{Op: "open", Path: "/music/a.lrc", Err: fs.ErrPermission}
	once := WrapDirWriteError(orig, "/music/a.lrc")
	twice := WrapDirWriteError(once, "/music/a.lrc")
	if once.Error() != twice.Error() {
		t.Fatalf("重复包装不应改变文案：\n一次：%s\n两次：%s", once.Error(), twice.Error())
	}
	if !errors.Is(twice, fs.ErrPermission) {
		t.Fatal("包装后仍必须能用 errors.Is 判断权限错误")
	}
	if n := strings.Count(twice.Error(), "访问权限"); n != 1 {
		t.Fatalf("授权提示应只出现一次，实际 %d 次：%s", n, twice.Error())
	}
}

// 保存配置超时后，worker 迟到的失败结果必须转成 pending，供设置页下次拉取展示。
func TestDirCheckPendingWarnings(t *testing.T) {
	dirCheckMu.Lock()
	oldWait, oldFn := dirCheckWait, dirCheckFn
	dirCheckWait = 20 * time.Millisecond
	dirCheckFn = func(dirs []string) []string {
		time.Sleep(80 * time.Millisecond) // 故意晚于等待超时
		return []string{"late-warn"}
	}
	dirCheckMu.Unlock()
	t.Cleanup(func() {
		dirCheckMu.Lock()
		dirCheckWait, dirCheckFn = oldWait, oldFn
		dirCheckMu.Unlock()
	})

	warns := waitDirCheck([]string{"/late"})
	if len(warns) != 1 || !strings.Contains(warns[0], "超时") {
		t.Fatalf("调用方应先拿到超时提示，实际 %v", warns)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if w := TakePendingDirWarnings(); len(w) > 0 {
			if w[0] != "late-warn" {
				t.Fatalf("pending 内容异常：%v", w)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("超时未接收的检查结果应进入 pending")
}

// 看门狗：单批检查卡死超过阈值后放弃该代 worker，队列交给新 worker；
// 存储真正离线时最多放弃 dirCheckMaxStuck 个，之后新保存直接拿到明确提示。
func TestDirCheckWatchdogAbandonsStuckWorker(t *testing.T) {
	block := make(chan struct{})
	var calls int32
	dirCheckMu.Lock()
	oldAfter, oldMax, oldFn := dirCheckStuckAfter, dirCheckMaxStuck, dirCheckFn
	dirCheckStuckAfter, dirCheckMaxStuck = 40*time.Millisecond, 2
	dirCheckFn = func(dirs []string) []string {
		if atomic.AddInt32(&calls, 1) == 1 {
			<-block
			return nil
		}
		return []string{"fake-warn"}
	}
	dirCheckMu.Unlock()
	t.Cleanup(func() {
		dirCheckMu.Lock()
		dirCheckStuckAfter, dirCheckMaxStuck, dirCheckFn = oldAfter, oldMax, oldFn
		dirCheckQueue = nil
		dirCheckRunning = false
		dirCheckGen++
		dirCheckInFlight = nil
		dirCheckAbandoned = 0
		dirCheckPending = nil
		dirCheckMu.Unlock()
		close(block)
	})

	_ = enqueueDirCheck([]string{"/stuck"}, true)
	// tick ≈ max(40ms/3, 5ms)，300ms 留足余量（-race 下也稳）。
	time.Sleep(300 * time.Millisecond)

	b := enqueueDirCheck([]string{"/ok"}, false)
	if b == nil {
		t.Fatal("放弃卡死 worker 后应允许新批次")
	}
	select {
	case <-b.ready:
		b.mu.Lock()
		w := b.result
		b.mu.Unlock()
		if len(w) != 1 || w[0] != "fake-warn" {
			t.Fatalf("新 worker 结果异常：%v", w)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("卡死 worker 被放弃后，新批次应由新 worker 执行")
	}
}

// 配额用尽后保存立即得到明确提示；卡死的 worker 返回（存储恢复）后
// 检查能力自动恢复，不会因为历史卡死次数而永久关闭。
func TestDirCheckGiveUpAndRecover(t *testing.T) {
	var calls int32
	var once sync.Once
	block := make(chan struct{})
	release := func() { once.Do(func() { close(block) }) }

	dirCheckMu.Lock()
	oldAfter, oldMax, oldFn := dirCheckStuckAfter, dirCheckMaxStuck, dirCheckFn
	dirCheckStuckAfter, dirCheckMaxStuck = 40*time.Millisecond, 1
	dirCheckFn = func(dirs []string) []string {
		if atomic.AddInt32(&calls, 1) == 1 {
			<-block
			return nil
		}
		return []string{"fake-warn"}
	}
	dirCheckMu.Unlock()
	t.Cleanup(func() {
		dirCheckMu.Lock()
		dirCheckStuckAfter, dirCheckMaxStuck, dirCheckFn = oldAfter, oldMax, oldFn
		dirCheckQueue = nil
		dirCheckRunning = false
		dirCheckGen++
		dirCheckInFlight = nil
		dirCheckAbandoned = 0
		dirCheckPending = nil
		dirCheckMu.Unlock()
		release()
	})

	_ = enqueueDirCheck([]string{"/stuck"}, true)
	time.Sleep(300 * time.Millisecond) // 看门狗判定卡死，唯一配额被占用

	warns := waitDirCheck([]string{"/now"})
	if len(warns) != 1 || !strings.Contains(warns[0], "暂不可用") {
		t.Fatalf("配额用尽时保存应立即得到不可用提示，实际 %v", warns)
	}

	// 卡住的 worker 返回（模拟存储恢复），配额归还后应能继续检查。
	release()
	time.Sleep(100 * time.Millisecond)
	warns = waitDirCheck([]string{"/ok"})
	if len(warns) != 1 || warns[0] != "fake-warn" {
		t.Fatalf("存储恢复后应能继续检查，实际 %v", warns)
	}
}

func TestWrapDirWriteErrorPermissionText(t *testing.T) {
	// 标签库/歌词库可能只返回裸的错误文本，没有 *os.PathError。
	err := WrapDirWriteError(errors.New("permission denied"), "/music/a.flac")
	if err == nil || !strings.Contains(err.Error(), "访问权限") {
		t.Fatalf("裸 permission denied 也应补上目录与授权提示，实际：%v", err)
	}
	if !isPermissionText(errors.New("Access is denied")) {
		t.Fatal("大小写不同的 access is denied 也应识别")
	}
	if isPermissionText(errors.New("connection reset")) {
		t.Fatal("非权限错误不应被误判")
	}
	// 目录场景必须提示目录本身，不能像文件路径那样退到父目录。
	dirErr := WrapDirWriteErrorDir(errors.New("permission denied"), "/music/歌手/专辑")
	if dirErr == nil || !strings.Contains(dirErr.Error(), "/music/歌手/专辑") {
		t.Fatalf("目录包装应包含目标目录本身，实际：%v", dirErr)
	}
}

func TestMarkDirProbeStaleClearsChecked(t *testing.T) {
	dirProbeChecked.Store(7)
	MarkDirProbeStale()
	if got := DirProbeChecked(); got != 0 {
		t.Fatalf("配置变更后进度数字应归零，实际 %d", got)
	}
}

func TestSameDirProbeInputs(t *testing.T) {
	a := Obj{"music_dirs": []any{"/b", "/a"}, "exclude_dirs": []any{"/a/x"}}
	reordered := Obj{"music_dirs": []any{"/a", "/b"}, "exclude_dirs": []any{"/a/x"}}
	if !SameDirProbeInputs(a, reordered) {
		t.Fatal("仅重排 music_dirs 不应判定为变化")
	}
	excludeChanged := Obj{"music_dirs": []any{"/a", "/b"}, "exclude_dirs": []any{"/a/y"}}
	if SameDirProbeInputs(a, excludeChanged) {
		t.Fatal("exclude_dirs 变化必须判定为变化")
	}
}

func TestNewMusicDirs(t *testing.T) {
	prev := Obj{"music_dirs": []interface{}{"/a", "/b"}}
	cur := Obj{"music_dirs": []interface{}{"/b", "/c", " /d "}}
	got := NewMusicDirs(prev, cur)
	if len(got) != 2 || got[0] != "/c" || got[1] != "/d" {
		t.Fatalf("新增目录识别错误：%v", got)
	}

	// 同一路径重复配置（含只差首尾空白）只能算一个新增目录，否则保存配置时
	// 会重复做写权限检查、重复报同一条 warning。
	dup := Obj{"music_dirs": []interface{}{"/e", "/e", " /e ", "/f"}}
	got = NewMusicDirs(Obj{"music_dirs": []interface{}{}}, dup)
	if len(got) != 2 || got[0] != "/e" || got[1] != "/f" {
		t.Fatalf("重复目录应去重：%v", got)
	}
}

func TestSameMusicDirs(t *testing.T) {
	a := Obj{"music_dirs": []interface{}{"/a", "/b"}}
	b := Obj{"music_dirs": []interface{}{"/a", "/b"}}
	if !SameMusicDirs(a, b) {
		t.Fatalf("相同目录应返回 true")
	}
	c := Obj{"music_dirs": []interface{}{"/b", "/c"}}
	if SameMusicDirs(a, c) {
		t.Fatalf("不同目录应返回 false")
	}
}

func TestMarkDirProbeStale(t *testing.T) {
	dirProbeMu.Lock()
	dirProbeResults = []DirProbe{{Dir: "/x"}}
	dirProbeAt = time.Now()
	dirProbeMu.Unlock()

	MarkDirProbeStale()

	if !testDirProbeAt().IsZero() {
		dirProbeMu.Lock()
		dirProbeResults = nil
		dirProbeAt = time.Time{}
		dirProbeMu.Unlock()
		t.Fatal("MarkDirProbeStale 应把时间戳置零")
	}
	if len(DirProbeResults()) != 0 {
		t.Fatal("MarkDirProbeStale 应清空体检结果")
	}
}

func TestMarkDirProbeStaleDiscardsRunningResult(t *testing.T) {
	dirProbeRunning.Store(true)
	dirProbeCancel.Store(false)
	t.Cleanup(func() {
		dirProbeRunning.Store(false)
		dirProbeCancel.Store(false)
		dirProbeMu.Lock()
		dirProbeResults = nil
		dirProbeAt = time.Time{}
		dirProbeMu.Unlock()
	})

	MarkDirProbeStale()
	if !dirProbeCancel.Load() {
		t.Fatal("配置变更应取消正在运行的旧体检")
	}
	// 模拟旧 goroutine 在取消后走到提交点：旧结果不得复活。
	runFullDirProbe(Obj{"music_dirs": []interface{}{t.TempDir()}})
	if !testDirProbeAt().IsZero() || len(DirProbeResults()) != 0 {
		t.Fatal("已作废的旧体检不得回写结果")
	}
}
